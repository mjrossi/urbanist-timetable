package hosting

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/accounts"
	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
)

const (
	// idleAfter is how long an account's systems stay open once nobody asks.
	idleAfter = 30 * time.Minute
	// saveWait bounds a save, which goes on when the request ends.
	saveWait = 5 * time.Second
)

// errUnreadable is a document that CheckDocument did not see.
var errUnreadable = errors.New("boards cannot be read")

// members are the accounts that are in use.
type members struct {
	app   *app.App
	store *accounts.Store
	log   *slog.Logger
	// key is the same for an account that is dropped and comes back, so that a
	// page that was asleep can still save.
	key []byte

	mu   sync.Mutex
	open map[int64]*member
}

// member is an account with its API.
type member struct {
	server *httpapi.Server

	// busy is how many requests are under way, and idle ends the wait after the
	// last one. waits counts those waits, so that one that a request ended just
	// in time does nothing. All are guarded by members.mu.
	busy  int
	idle  *time.Timer
	waits int

	// mu guards what is open.
	mu     sync.Mutex
	saved  app.Saved
	closed bool
}

func newMembers(c Config) *members {
	ms := &members{app: c.App, store: c.Store, log: PrivateLog(c.Log), key: make([]byte, 32), open: map[int64]*member{}}
	_, _ = rand.Read(ms.key)
	return ms
}

// acquire gives the account called id, opening it if need be. It stays open
// until done is called, and for a while after.
func (ms *members) acquire(ctx context.Context, id int64) (m *member, done func(), err error) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	m, ok := ms.open[id]
	if !ok {
		if m, err = ms.load(ctx, id); err != nil {
			return nil, nil, err
		}
		ms.open[id] = m
	}
	m.busy++
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
		m.waits++
	}
	return m, func() { ms.release(id, m) }, nil
}

func (ms *members) release(id int64, m *member) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if m.busy--; m.busy > 0 || ms.open[id] != m {
		return
	}
	wait := m.waits
	m.idle = time.AfterFunc(idleAfter, func() { ms.expire(id, m, wait) })
}

// expire drops m after wait, unless a request came just as the wait ended.
func (ms *members) expire(id int64, m *member, wait int) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if m.waits == wait && ms.open[id] == m {
		delete(ms.open, id)
		m.close()
	}
}

// drop forgets an account that was deleted. Requests under way still end.
func (ms *members) drop(id int64) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if m, ok := ms.open[id]; ok {
		delete(ms.open, id)
		m.close()
	}
}

func (ms *members) close() {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	for id, m := range ms.open {
		delete(ms.open, id)
		m.close()
	}
}

func (ms *members) count() int {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return len(ms.open)
}

// load opens an account's boards, which makes no request to an agency.
func (ms *members) load(ctx context.Context, id int64) (*member, error) {
	f, err := ms.read(ctx, id)
	if err != nil {
		return nil, err
	}
	m := &member{}
	m.server = httpapi.New(httpapi.Config{
		App: ms.app, Log: ms.log, VersionKey: ms.key, Guest: true,
		Read: func(ctx context.Context) (app.File, error) {
			f, err := ms.read(ctx, id)
			if errors.Is(err, accounts.ErrNoAccount) {
				err = httpapi.NewError(problemOf(err))
			}
			return f, err
		},
		Save: func(f app.File, text string) error { return ms.save(id, m, f, text) },
	}, m.state(ms.app, f.File))
	return m, nil
}

func (ms *members) read(ctx context.Context, id int64) (app.File, error) {
	text, err := ms.store.Document(ctx, id)
	if err != nil {
		return app.File{}, err
	}
	f := app.File{Text: cmp.Or(text, configedit.Header), Exists: text != ""}
	if f.File, err = config.Decode([]byte(f.Text)); err != nil {
		return f, fmt.Errorf("%w: %w", errUnreadable, err)
	}
	return f, nil
}

func (ms *members) save(id int64, m *member, f app.File, text string) error {
	old := f.Text
	if !f.Exists {
		old = ""
	}
	if err := app.CheckDocument(text, old); err != nil {
		return err
	}
	file, err := config.Decode([]byte(text))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveWait)
	defer cancel()
	if err := ms.store.SaveDocument(ctx, id, old, text); errors.Is(err, accounts.ErrChanged) {
		return configedit.ErrChanged
	} else if err != nil {
		return httpapi.NewError(problemOf(err))
	}
	m.server.Set(m.state(ms.app, file))
	return nil
}

// state opens the boards of file in place of those that were open.
func (m *member) state(a *app.App, file *config.File) httpapi.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return httpapi.State{File: file, OpenErr: app.ErrNoBoards}
	}
	saved, err := a.OpenSaved(file, m.saved)
	if errors.Is(err, app.ErrNoBoards) {
		m.saved.Close()
		m.saved = app.Saved{}
	}
	if err == nil {
		m.saved = saved
	}
	return httpapi.State{File: file, Saved: saved, OpenErr: err}
}

func (m *member) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.saved.Close()
}

// polled are what an open page asks for again and again. They cost little, since
// answers are kept for a while.
var polled = []string{"/api/v1/departures", "/api/v1/status"}

// boards passes a request on to the API of its account.
func (s *Site) boards(w http.ResponseWriter, r *http.Request) {
	id := sessionOf(r).Account.ID
	if !slices.Contains(polled, r.URL.Path) && !s.mayAsk(w, id) {
		return
	}
	m, done, err := s.members.acquire(r.Context(), id)
	if errors.Is(err, errUnreadable) {
		if s.trouble.Changed("boards "+strconv.FormatInt(id, 10), err) {
			s.members.log.ErrorContext(r.Context(), "an account's boards cannot be read", logs.Err(err))
		}
		httpapi.WriteProblem(w, http.StatusConflict, httpapi.Unreadable)
		return
	}
	if err != nil {
		s.failed(w, r, err)
		return
	}
	defer done()
	m.server.ServeHTTP(w, r)
}

func (s *Site) mayAsk(w http.ResponseWriter, account int64) bool {
	return s.asks.allow(w, strconv.FormatInt(account, 10))
}

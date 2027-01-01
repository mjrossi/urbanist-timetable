// Package httpapi is the HTTP API that the web pages use.
package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
)

// Config is what the API needs besides the configuration of the boards.
type Config struct {
	App *app.App
	Log *slog.Logger
	// Clock says how the clock is doing. Nil means there is none.
	Clock func() app.ClockState
	// Save writes text to the file and has the server answer from it, as Set
	// does, before it returns. Nil means that nothing can be changed.
	Save func(f app.File, text string) error
	// Read gives what Save replaces, decoded and valid as ReadForChange has it.
	// Nil reads the App's configuration file.
	Read func(ctx context.Context) (app.File, error)
	// VersionKey makes servers with the same one agree on versions. Nil means
	// one of its own.
	VersionKey []byte
	// Guest is set when those who read the answers do not run the program: they
	// cannot see its log, or set a key.
	Guest bool
}

func (c Config) words() words { return words{guest: c.Guest} }

// Server answers the API. Create it with New.
type Server struct {
	config Config
	mux    *http.ServeMux
	// mu makes calls of Set take turns.
	mu  sync.Mutex
	now atomic.Pointer[api]
	// writing makes changes of the file take turns.
	writing sync.Mutex
	// key keeps versions from telling what is in the file.
	key []byte
}

const (
	// departuresTTL is less than the pages' refresh, so that each gets new
	// data, while several readers share it.
	departuresTTL = 15 * time.Second
	searchTTL     = 10 * time.Minute
	// departuresKeep is as long as the pages keep old times.
	departuresKeep = 10 * time.Minute
	// boardWait keeps one slow agency from holding back the other boards.
	boardWait = 2 * time.Second
	// checkWait is for the stop of a new board, which is checked only once.
	checkWait  = 8 * time.Second
	maxAnswers = 100
	maxQuery   = 100
	maxStops   = 50
)

// New returns the routes under /api/v1/, and /healthz.
func New(c Config, st State) *Server {
	s := &Server{config: c, key: c.VersionKey}
	if len(s.key) == 0 {
		s.key = make([]byte, 32)
		_, _ = rand.Read(s.key)
	}
	s.Set(st)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	for route, h := range map[string]func(*api, *http.Request) (any, error){
		"/departures":              (*api).savedDepartures,
		"/agencies":                (*api).searchAgencies,
		"/status":                  (*api).status,
		"/systems":                 (*api).listSystems,
		"/systems/{id}":            (*api).showSystem,
		"/systems/{id}/stops":      (*api).searchStops,
		"/systems/{id}/departures": (*api).stopDepartures,
	} {
		mux.HandleFunc("GET /api/v1"+route, s.handle(h))
	}
	mux.HandleFunc("GET /api/v1/config", s.showConfig)
	mux.HandleFunc("POST /api/v1/boards", s.write(http.StatusCreated, addBoard))
	mux.HandleFunc("PATCH /api/v1/boards/{name}", s.write(http.StatusOK, changeBoard))
	mux.HandleFunc("DELETE /api/v1/boards/{name}", s.write(http.StatusOK, removeBoard))
	mux.HandleFunc("PATCH /api/v1/settings", s.write(http.StatusOK, changeSettings))
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeProblem(w, newProblem(http.StatusMethodNotAllowed, "Nothing can be changed at this address."))
			return
		}
		writeProblem(w, newProblem(http.StatusNotFound, "There is nothing at this address."))
	})
	s.mux = mux
	return s
}

// read gives what a change starts from.
func (s *Server) read(ctx context.Context) (app.File, error) {
	if s.config.Read != nil {
		return s.config.Read(ctx)
	}
	return s.config.App.ReadForChange()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Server) handle(h func(*api, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := h(s.now.Load(), r)
		if err == nil {
			writeJSON(w, body)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		var p *problem
		if id := r.PathValue("id"); id != "" {
			p = s.config.words().systemProblem(id, err)
		} else if !errors.As(err, &p) {
			p = newProblem(http.StatusBadGateway, s.config.words().explain(err, "This could not be loaded."))
		}
		if p.Status >= http.StatusInternalServerError {
			s.config.Log.WarnContext(r.Context(), "request failed", slog.String("path", r.URL.Path), logs.Err(err))
		}
		writeProblem(w, p)
	}
}

// query is the search in r.
func query(r *http.Request) (string, error) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if n := utf8.RuneCountInString(q); n < 2 || n > maxQuery {
		return "", newProblem(http.StatusBadRequest, "Search for 2 to 100 characters.")
	}
	return q, nil
}

// checkID refuses what cannot be the ID of a what.
func checkID(id, what string) error {
	if id == "" || len(id) > maxQuery {
		return newProblem(http.StatusBadRequest, "Give the ID of a "+what+".")
	}
	return nil
}

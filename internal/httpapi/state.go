package httpapi

import (
	"errors"
	"io/fs"
	"log/slog"
	"reflect"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
)

// State is a configuration as it was opened.
type State struct {
	// File is empty when there is no configuration file.
	File  *config.File
	Saved app.Saved
	// OpenErr is why Saved is empty, when opening it failed. app.ErrNoBoards
	// and fs.ErrNotExist are no mistakes.
	OpenErr error
}

// mistaken reports a configuration that has boards, but cannot be read.
func (s State) mistaken() bool {
	return s.OpenErr != nil && !errors.Is(s.OpenErr, app.ErrNoBoards) && !errors.Is(s.OpenErr, fs.ErrNotExist)
}

// api answers from one configuration. A request uses the same one throughout.
type api struct {
	Config
	State
	loadedAt time.Time
	// newer says what is wrong with a later configuration, which is not used.
	newer      string
	boards     *memo[fetched]
	departures *memo[fetched]
	agencies   *memo[directory.Results]
	stops      *memo[stopsBody]
	systems    *pool
}

// Set changes the configuration that is answered from. One that cannot be read
// leaves the boards of the one before.
func (s *Server) Set(st State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.now.Load()
	if st.mistaken() {
		s.config.Log.Error("the boards cannot be read", slog.Any("err", st.OpenErr))
	}
	if prev != nil && len(prev.Saved.Boards) > 0 && (st.mistaken() || errors.Is(st.OpenErr, fs.ErrNotExist)) {
		kept := *prev
		kept.newer = "The configuration file has a mistake, so these are the boards from before it." + seeLog
		if !st.mistaken() {
			kept.newer = "The configuration file is gone, so these are the boards it had."
		}
		s.now.Store(&kept)
		return
	}
	a := &api{
		Config: s.config, State: st, loadedAt: s.config.App.Now(),
		boards: newMemo[fetched](departuresTTL, max(len(st.Saved.Boards), 1)),
	}
	if prev != nil {
		a.agencies = prev.agencies
	} else {
		a.agencies = newMemo[directory.Results](searchTTL, maxAnswers)
	}
	if prev != nil && sameSources(prev.File, st.File) {
		a.departures, a.stops, a.systems = prev.departures, prev.stops, prev.systems
	} else {
		a.departures = newMemo[fetched](departuresTTL, maxAnswers)
		a.stops = newMemo[stopsBody](searchTTL, maxAnswers)
		a.systems = newPool()
	}
	if prev != nil {
		for _, b := range st.Saved.Boards {
			for _, old := range prev.Saved.Boards {
				if sameBoard(old, b) {
					a.boards.adopt(prev.boards, b.Config.Name)
				}
			}
		}
	}
	s.now.Store(a)
}

// sameSources reports whether a and b have the same [providers] sections, so
// that what was opened with one serves for the other.
func sameSources(a, b *config.File) bool {
	if !reflect.DeepEqual(a.Blocks(), b.Blocks()) {
		return false
	}
	for name := range a.Blocks() {
		if a.Credit(name) != b.Credit(name) {
			return false
		}
	}
	return true
}

// sameBoard reports whether a and b are one board, reading the same providers.
func sameBoard(a, b app.SavedBoard) bool {
	if !reflect.DeepEqual(a.Config, b.Config) || len(a.Fetch.Stops) != len(b.Fetch.Stops) {
		return false
	}
	same := func(x, y *scheduler.Source) bool {
		return x == nil && y == nil || x != nil && y != nil && x.Provider == y.Provider
	}
	for i := range a.Fetch.Stops {
		x, y := &a.Fetch.Stops[i], &b.Fetch.Stops[i]
		if !same(x, y) || !same(x.Fallback, y.Fallback) {
			return false
		}
	}
	return true
}

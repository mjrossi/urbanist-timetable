// Package httpapi is the HTTP API that the web pages use. It only reads.
package httpapi

import (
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
)

// Config is what the API needs besides the configuration of the boards.
type Config struct {
	App *app.App
	Log *slog.Logger
	// Clock says how the clock is doing. Nil means there is none.
	Clock func() app.ClockState
}

// Server answers the API. Create it with New.
type Server struct {
	config Config
	mux    *http.ServeMux
	// mu makes calls of Set take turns.
	mu  sync.Mutex
	now atomic.Pointer[api]
}

const (
	// departuresTTL is less than the pages' refresh, so that each gets new
	// data, while several readers share it.
	departuresTTL = 15 * time.Second
	searchTTL     = 10 * time.Minute
	// boardWait keeps one slow agency from holding back the other boards.
	boardWait  = 8 * time.Second
	maxAnswers = 100
	maxQuery   = 100
	maxStops   = 50
)

// New returns the routes under /api/v1/, and /healthz.
func New(c Config, st State) *Server {
	s := &Server{config: c}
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
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeProblem(w, newProblem(http.StatusMethodNotAllowed, "This API only reads."))
			return
		}
		writeProblem(w, newProblem(http.StatusNotFound, "There is nothing at this address."))
	})
	s.mux = mux
	return s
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
			p = systemProblem(id, err)
		} else if !errors.As(err, &p) {
			p = newProblem(http.StatusBadGateway, explain(err, "This could not be loaded."))
		}
		if p.Status >= http.StatusInternalServerError {
			s.config.Log.WarnContext(r.Context(), "request failed", slog.String("path", r.URL.Path), slog.Any("err", err))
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

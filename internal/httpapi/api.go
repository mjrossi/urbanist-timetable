// Package httpapi is the HTTP API that the web pages use. It only reads.
package httpapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
)

// Config is what the API answers from.
type Config struct {
	App *app.App
	// File is empty when there is no configuration file.
	File  *config.File
	Saved app.Saved
	// OpenErr is why Saved is empty, when opening it failed.
	OpenErr error
	Log     *slog.Logger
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

type api struct {
	Config
	boards     *memo[fetched]
	departures *memo[fetched]
	agencies   *memo[directory.Results]
	stops      *memo[stopsBody]
	systems    *pool
}

// New returns the routes under /api/v1/, and /healthz.
func New(c Config) http.Handler {
	a := &api{
		Config:     c,
		boards:     newMemo[fetched](departuresTTL, max(len(c.Saved.Boards), 1)),
		departures: newMemo[fetched](departuresTTL, maxAnswers),
		agencies:   newMemo[directory.Results](searchTTL, maxAnswers),
		stops:      newMemo[stopsBody](searchTTL, maxAnswers),
	}
	a.systems = newPool(a.openSystem)
	if a.mistaken() {
		c.Log.Error("the boards cannot be read", slog.Any("err", c.OpenErr))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	for route, h := range map[string]func(*http.Request) (any, error){
		"/departures":              a.savedDepartures,
		"/agencies":                a.searchAgencies,
		"/systems":                 a.listSystems,
		"/systems/{id}":            a.showSystem,
		"/systems/{id}/stops":      a.searchStops,
		"/systems/{id}/departures": a.stopDepartures,
	} {
		mux.HandleFunc("GET /api/v1"+route, a.handle(h))
	}
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeProblem(w, newProblem(http.StatusMethodNotAllowed, "This API only reads."))
			return
		}
		writeProblem(w, newProblem(http.StatusNotFound, "There is nothing at this address."))
	})
	return mux
}

// mistaken reports a configuration that has boards, but cannot be read.
func (a *api) mistaken() bool { return a.OpenErr != nil && !errors.Is(a.OpenErr, app.ErrNoBoards) }

func (a *api) handle(h func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := h(r)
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
			a.Log.WarnContext(r.Context(), "request failed", slog.String("path", r.URL.Path), slog.Any("err", err))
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

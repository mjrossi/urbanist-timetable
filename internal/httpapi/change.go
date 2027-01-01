package httpapi

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

const maxBody = 64 << 10

type changedBody struct {
	Version string `json:"version"`
	Board   string `json:"board,omitempty"`
	// Unset is the variables that the file newly needs, which are not set.
	Unset []string `json:"unset,omitempty"`
	// Unused is the [providers] sections left without a board.
	Unused []string `json:"unused,omitempty"`
	Notes  []string `json:"notes,omitempty"`
}

// change is what a request wants done with the file. It runs while no other
// request can change it.
type change func(app.File) (app.Edited, error)

type prepare func(*api, *http.Request) (do change, notes []string, err error)

// write answers a request that changes the file: only if it is still as the
// request's If-Match says, and all of it or nothing.
func (s *Server) write(done int, p prepare) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.config.Save == nil {
			writeProblem(w, newProblem(http.StatusForbidden, onlyShows))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		do, notes, err := p(s.now.Load(), r)
		if err == nil {
			var body changedBody
			if body, err = s.save(r, do); err == nil {
				body.Notes = notes
				w.Header().Set("ETag", body.Version)
				w.Header().Set("Content-Type", "application/json")
				writeBody(w, done, body)
				return
			}
		}
		if r.Context().Err() == nil {
			s.refuse(w, r, err)
		}
	}
}

func (s *Server) save(r *http.Request, do change) (changedBody, error) {
	s.writing.Lock()
	defer s.writing.Unlock()
	given := strings.TrimPrefix(r.Header.Get("If-Match"), "W/")
	if given == "" {
		return changedBody{}, newProblem(http.StatusPreconditionRequired, "Give the version that you change, from /api/v1/config, in If-Match.")
	}
	f, err := s.read(r.Context())
	if err != nil {
		return changedBody{}, err
	}
	if !hmac.Equal([]byte(given), []byte(s.versionOf(f))) {
		return changedBody{}, configedit.ErrChanged
	}
	e, err := do(f)
	if err != nil {
		return changedBody{}, err
	}
	body := changedBody{Version: s.versionOf(f), Board: e.Board, Unused: e.Unused}
	if e.Text == f.Text {
		return body, nil
	}
	if err := s.config.Save(f, e.Text); err != nil {
		return changedBody{}, err
	}
	attrs := []any{slog.String("request", r.Method+" "+r.URL.Path)}
	if e.Board != "" {
		attrs = append(attrs, logs.Board(e.Board))
	}
	if len(e.Settings) > 0 {
		attrs = append(attrs, slog.Any("settings", e.Settings))
	}
	s.config.Log.InfoContext(r.Context(), "the configuration was changed in the browser", attrs...)
	now := app.File{Text: e.Text}
	if file, err := config.Decode([]byte(e.Text)); err == nil {
		body.Unset = s.config.App.NewlyUnset(f.File, file)
	}
	if s.config.Guest {
		body.Unset = nil
	}
	body.Version = s.versionOf(now)
	return body, nil
}

// versionOf tells one text of the file from another, and nothing about it.
func (s *Server) versionOf(f app.File) string {
	m := hmac.New(sha256.New, s.key)
	_, _ = io.WriteString(m, f.Text)
	return `"` + hex.EncodeToString(m.Sum(nil)[:16]) + `"`
}

// refuse says why a change was not made.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, err error) {
	var p *problem
	var locked *app.LockedError
	var bad *app.SettingError
	var unknown *app.UnknownBoardError
	var failed *app.NotSavedError
	switch {
	case errors.As(err, &p):
	case errors.Is(err, configedit.ErrChanged):
		p = newProblem(http.StatusPreconditionFailed, "The configuration changed meanwhile, so nothing was saved.")
		if s.config.Guest {
			p.Detail = "Your boards changed on another device, so nothing was saved."
		}
	case errors.As(err, &locked):
		p = newProblem(http.StatusForbidden, sentence(locked.Reason))
		p.Field = locked.Key
	case errors.As(err, &bad):
		p = newProblem(http.StatusUnprocessableEntity, sentence(bad.Reason))
		p.Field = bad.Key
	case errors.As(err, &unknown):
		p = newProblem(http.StatusNotFound, "There is no board with this name.")
	default:
		s.config.Log.WarnContext(r.Context(), "the configuration was not changed", slog.String("path", r.URL.Path), logs.Err(err))
		p = fileProblem(err)
		if s.config.Read != nil {
			p = newProblem(http.StatusServiceUnavailable, "Your boards cannot be reached now. Try again in a moment.")
		}
		if errors.As(err, &failed) {
			p = newProblem(http.StatusForbidden, notSaved(failed))
		}
	}
	writeProblem(w, p)
}

func sentence(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(first)) + s[size:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// read decodes the JSON that r sends.
func read(r *http.Request, into any) error {
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
		return newProblem(http.StatusUnsupportedMediaType, "Send the change as application/json.")
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	err := d.Decode(into)
	if err == nil {
		if _, more := d.Token(); !errors.Is(more, io.EOF) {
			err = cmp.Or(more, errors.New("more than one value"))
		}
	}
	var long *http.MaxBytesError
	switch {
	case errors.As(err, &long):
		return newProblem(http.StatusRequestEntityTooLarge, "This is too long.")
	case err != nil:
		return newProblem(http.StatusBadRequest, "This is not the JSON that is expected here.")
	}
	return nil
}

func changeSettings(a *api, r *http.Request) (change, []string, error) {
	var in struct {
		Values app.Values `json:"values"`
	}
	if err := read(r, &in); err != nil {
		return nil, nil, err
	}
	if err := a.App.Rules.Allows(in.Values); err != nil {
		return nil, nil, err
	}
	return func(f app.File) (app.Edited, error) { return app.ChangeSettings(f, in.Values) }, nil, nil
}

func changeBoard(a *api, r *http.Request) (change, []string, error) {
	var in struct {
		Name   *string            `json:"name"`
		Values app.Values         `json:"values"`
		Stops  map[int]app.Values `json:"stops"`
	}
	if err := read(r, &in); err != nil {
		return nil, nil, err
	}
	if err := a.App.Rules.Allows(append(slices.Collect(maps.Values(in.Stops)), in.Values)...); err != nil {
		return nil, nil, err
	}
	c := app.BoardChange{Name: r.PathValue("name"), Values: in.Values, Stops: in.Stops}
	if in.Name != nil {
		if c.NewName = *in.Name; c.NewName == "" {
			return nil, nil, &app.SettingError{Key: "name", Reason: "give the board a name"}
		}
	}
	return func(f app.File) (app.Edited, error) { return app.ChangeBoard(f, c) }, nil, nil
}

func removeBoard(_ *api, r *http.Request) (change, []string, error) {
	sections := r.URL.Query().Get("sections") == "true"
	return func(f app.File) (app.Edited, error) {
		e, err := app.RemoveBoard(f, r.PathValue("name"), sections)
		if sections {
			e.Unused = nil
		}
		return e, err
	}, nil, nil
}

func addBoard(a *api, r *http.Request) (change, []string, error) {
	var in struct {
		System       string   `json:"system"`
		Stop         string   `json:"stop"`
		Name         string   `json:"name"`
		Lines        []string `json:"lines"`
		Destinations []string `json:"destinations"`
		Layout       string   `json:"layout"`
		OnClock      *bool    `json:"on_clock"`
	}
	if err := read(r, &in); err != nil {
		return nil, nil, err
	}
	if err := checkID(in.System, "system"); err != nil {
		return nil, nil, err
	}
	if err := checkID(in.Stop, "stop"); err != nil {
		return nil, nil, err
	}
	if err := a.App.Allowed(a.File, in.System); err != nil {
		return nil, nil, a.words().systemProblem(in.System, err)
	}
	values := app.Values{}
	lines := given(values, "lines", in.Lines)
	given(values, "destinations", in.Destinations)
	if in.Layout != "" {
		values["clock.layout"] = in.Layout
	}
	if in.OnClock != nil && !*in.OnClock {
		values["clock.show"] = false
	}
	if err := a.App.Rules.Allows(values); err != nil {
		return nil, nil, err
	}
	b := app.NewBoard{Name: in.Name, Values: values}
	if _, ok := a.File.Blocks()[in.System]; ok {
		b.Section, b.System.ID = in.System, in.System
	} else {
		var err error
		if b.System, b.Block, err = a.resolve(r.Context(), in.System); err != nil {
			return nil, nil, a.words().systemProblem(in.System, err)
		}
	}
	stop, notes, err := a.checkStop(r.Context(), b.System, b.Block, in.Stop, lines)
	if err != nil {
		return nil, nil, err
	}
	b.Stop = stop
	return func(f app.File) (app.Edited, error) { return app.AddBoard(f, b) }, notes, nil
}

// given sets key in values to the words of list that are not blank, if any, and
// returns them.
func given(values app.Values, key string, list []string) []string {
	var words []string
	var set []any
	for _, w := range list {
		if w = strings.TrimSpace(w); w != "" {
			words, set = append(words, w), append(set, w)
		}
	}
	if len(set) > 0 {
		values[key] = set
	}
	return words
}

// checkStop names a stop to add. It refuses one that the system does not know;
// what cannot be checked, such as for want of a key, is only noted.
func (a *api) checkStop(ctx context.Context, sys directory.System, block directory.Block, id string, lines []string) (transit.Stop, []string, error) {
	stop := transit.Stop{ID: id}
	unchecked := []string{"The stop could not be checked."}
	limited, cancel := context.WithTimeout(ctx, checkWait)
	defer cancel()
	open, err := a.system(limited, sys.ID)
	if err != nil {
		if ctx.Err() != nil {
			return stop, nil, ctx.Err()
		}
		if len(a.App.MissingFor(a.File, sys, block)) == 0 {
			a.Log.WarnContext(ctx, "the stop of a new board could not be checked", logs.Err(err))
		}
		return stop, unchecked, nil
	}
	type checked struct {
		fetch.StopCheck
		name string
	}
	now := a.App.Now()
	// The check can start to load a schedule, which everyone waits for. So it goes
	// on when this request has waited long enough.
	check, err := start(ctx, func(ctx context.Context) (checked, error) {
		found, err := fetch.CheckStops(ctx, open.provider, now, config.DefaultWindow, []transit.Stop{stop}, lines)
		out := checked{StopCheck: found}
		if n, ok := open.provider.(transit.StopNamer); ok && err == nil && found.UnknownErr == nil {
			out.name, _ = n.StopName(ctx, id, now)
		}
		return out, err
	}, func(*call[checked]) {}).wait(limited)
	switch {
	case ctx.Err() != nil:
		return stop, nil, ctx.Err()
	case err != nil:
		return stop, unchecked, nil
	case check.UnknownErr != nil:
		return stop, nil, &app.SettingError{Key: "stop", Reason: a.words().explain(check.UnknownErr, "This stop could not be found.")}
	}
	stop.Name = check.name
	if len(check.Unchecked) > 0 {
		return stop, unchecked, nil
	}
	if len(check.AbsentLines) > 0 {
		return stop, []string{fmt.Sprintf("Nothing leaves on %s in the next %d minutes.", strings.Join(check.AbsentLines, " or "), int(config.DefaultWindow.Minutes()))}, nil
	}
	return stop, nil, nil
}

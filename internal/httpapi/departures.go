package httpapi

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/display"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

type departuresBody struct {
	At time.Time `json:"at"`
	// Configured is false when there are no boards to show yet.
	Configured bool   `json:"configured"`
	Error      string `json:"error,omitempty"`
	// NoticeError says why Boards are those of an earlier configuration.
	NoticeError string       `json:"notice_error,omitempty"`
	LongWaits   string       `json:"long_waits"`
	Boards      []boardBody  `json:"boards"`
	Credits     []app.Credit `json:"credits"`
	Notice      string       `json:"notice"`
}

type boardBody struct {
	Sources []sourceBody `json:"sources,omitempty"`
	Name    string       `json:"name,omitempty"`
	Title   string       `json:"title"`
	// Stops tell whether two boards of one name are the same.
	Stops         []string `json:"stops"`
	Clock         string   `json:"clock,omitempty"`
	WindowMinutes int      `json:"window_minutes"`
	// AsOf is when the oldest live time in Rows was known. It is absent
	// without live times.
	AsOf         *time.Time         `json:"as_of,omitempty"`
	Rows         []rowBody          `json:"rows"`
	Next         string             `json:"next,omitempty"`
	Hidden       int                `json:"hidden,omitempty"`
	ScheduleOnly []scheduleOnlyBody `json:"schedule_only,omitempty"`
	Problems     []string           `json:"problems,omitempty"`
	Error        string             `json:"error,omitempty"`
	// Loading is set when the board needs longer than a reader should wait.
	Loading bool `json:"loading,omitempty"`
	// Refreshing is set when it does, but has the times from before.
	Refreshing bool `json:"refreshing,omitempty"`
}

// sourceBody is a system that a board reads, and how.
type sourceBody struct {
	System string  `json:"system"`
	Title  string  `json:"title"`
	Via    app.Via `json:"via"`
	// Credit is absent for made-up departures.
	Credit *app.Credit `json:"credit,omitempty"`
	// Fallback is set for one that is read only when a stop's own fails.
	Fallback bool `json:"fallback,omitempty"`
	// Used is set for one that the board's departures are from now.
	Used bool `json:"used,omitempty"`
}

type rowBody struct {
	Line       lineBody        `json:"line"`
	Headsign   string          `json:"headsign"`
	Direction  string          `json:"direction,omitempty"`
	Departures []departureBody `json:"departures"`
}

type lineBody struct {
	Name string `json:"name"`
	// ID is set where it is not the name, since a board's lines can hold either.
	ID    string `json:"id,omitempty"`
	Color string `json:"color,omitempty"`
	Mode  string `json:"mode,omitempty"`
}

type departureBody struct {
	// At has the offset of the stop's zone, so its clock can be read from it.
	At       time.Time `json:"at"`
	Live     bool      `json:"live"`
	Canceled bool      `json:"canceled,omitempty"`
}

type scheduleOnlyBody struct {
	System string `json:"system"`
	// Vars is left out for guests.
	Vars []string `json:"vars,omitempty"`
}

// fetched is a board to keep for a while. Its clock is added when it is shown.
type fetched struct {
	body boardBody
	loc  *time.Location
	// used names the sources that answered.
	used []string
}

func newBoards(limit int) *memo[fetched] {
	m := newMemo[fetched](departuresTTL, limit)
	m.keep = departuresKeep
	return m
}

func (a *api) savedDepartures(r *http.Request) (any, error) {
	if a.mistaken() {
		body := a.body(nil, nil)
		body.Configured = true
		body.Error = a.words().mistake()
		return body, nil
	}
	saved := a.Saved.Boards
	if name := r.URL.Query().Get("board"); name != "" {
		i := slices.IndexFunc(saved, func(b app.SavedBoard) bool { return b.Config.Name == name })
		if i < 0 {
			return nil, newProblem(http.StatusNotFound, "There is no board with this name.")
		}
		saved = saved[i : i+1]
	}
	boards := make([]fetched, len(saved))
	errs := make([]error, len(saved))
	var wg sync.WaitGroup
	for i, b := range saved {
		wg.Go(func() {
			boards[i], errs[i] = a.wait(r.Context(), a.boards, b.Config.Name, b.Fetch, b.Config.PerRow, a.notesFor(b.Config))
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	var names []string
	for i, b := range saved {
		boards[i].body.Sources = a.sourcesOf(b.Config, boards[i].used)
		names = append(names, b.Config.Systems()...)
	}
	body := a.body(boards, a.App.Credits(a.File, a.Saved.Providers, names))
	body.Configured = len(saved) > 0
	body.NoticeError = a.newer
	return body, nil
}

// stopDepartures is for a stop that no board has.
func (a *api) stopDepartures(r *http.Request) (any, error) {
	id, stop := r.PathValue("id"), strings.TrimSpace(r.URL.Query().Get("stop"))
	if err := checkID(stop, "stop"); err != nil {
		return nil, err
	}
	sys, err := a.system(r.Context(), id)
	if err != nil {
		return nil, err
	}
	board := app.StopsBoard(id, sys.provider, []string{stop}, transit.Filter{}, config.DefaultWindow)
	b, err := a.wait(r.Context(), a.departures, id+"\x00"+stop, board, config.DefaultPerRow, sys.notes)
	if err != nil {
		return nil, err
	}
	b.body.Sources = []sourceBody{{System: sys.id, Title: sys.title, Via: sys.via, Credit: first(sys.credits())}}
	body := a.body([]fetched{b}, sys.credits())
	body.Configured = len(a.Saved.Boards) > 0
	return body, nil
}

func (a *api) body(boards []fetched, credits []app.Credit) departuresBody {
	now := a.App.Now()
	body := departuresBody{
		At: now, LongWaits: string(config.LongWaitsTime), Boards: make([]boardBody, len(boards)),
		Credits: append([]app.Credit{}, credits...), Notice: app.Notice,
	}
	if w, err := a.File.LongWaits(); err == nil && w != "" {
		body.LongWaits = string(w)
	}
	for i, b := range boards {
		body.Boards[i] = b.body
		if b.loc != nil {
			body.Boards[i].Clock = now.In(b.loc).Format("15:04 MST")
		}
	}
	return body
}

// sourcesOf lists the systems of b once each, its stops' own first. used names
// the stops' sources that answered, as the boards to fetch do.
func (a *api) sourcesOf(b config.Board, used []string) []sourceBody {
	var out []sourceBody
	add := func(name, stop string, fallback bool) {
		i := slices.IndexFunc(out, func(s sourceBody) bool { return s.System == name })
		if i < 0 {
			i = len(out)
			out = append(out, sourceBody{
				System: name, Title: titleOf(a.File, name), Via: app.ViaOf(name, a.File.Blocks()[name]),
				Credit: first(a.App.Credits(a.File, a.Saved.Providers, []string{name})), Fallback: fallback,
			})
		}
		out[i].Used = out[i].Used || slices.Contains(used, name+":"+stop)
	}
	for _, s := range b.Stops {
		add(s.System, s.ID, false)
	}
	for _, s := range b.Stops {
		if s.Fallback != nil {
			add(s.Fallback.System, s.Fallback.ID, true)
		}
	}
	return out
}

func first(credits []app.Credit) *app.Credit {
	if len(credits) == 0 {
		return nil
	}
	return &credits[0]
}

// notesFor is the systems of b that lack a key.
func (a *api) notesFor(b config.Board) []app.ScheduleOnly {
	used := b.Systems()
	var out []app.ScheduleOnly
	for _, n := range a.Saved.Notes {
		if slices.Contains(used, n.System) {
			out = append(out, n)
		}
	}
	return out
}

// wait fetches b. After boardWait it gives the times from before, or says that b
// is still loading. The fetch goes on for the next request.
func (a *api) wait(ctx context.Context, m *memo[fetched], key string, b fetch.Board, perRow int, notes []app.ScheduleOnly) (fetched, error) {
	limited, cancel := context.WithTimeout(ctx, boardWait)
	defer cancel()
	f, err := m.get(limited, key, func(ctx context.Context) (fetched, error) { return a.fetch(ctx, b, perRow, notes), nil })
	if err != nil && ctx.Err() == nil {
		if old, ok := m.last(key); ok && old.body.Error == "" {
			old.body.Refreshing = true
			return old, nil
		}
		body := emptyBoard(b)
		body.Loading = true
		return fetched{body: body}, nil
	}
	return f, err
}

// emptyBoard is b before anything is known, titled with its stops' IDs.
func emptyBoard(b fetch.Board) boardBody {
	ids, names := make([]string, len(b.Stops)), make([]string, len(b.Stops))
	for i, s := range b.Stops {
		ids[i], names[i] = s.StopID, s.Name
	}
	return boardBody{Name: b.Name, Title: strings.Join(ids, " / "), Stops: names, WindowMinutes: int(b.Window / time.Minute), Rows: []rowBody{}}
}

func (a *api) fetch(ctx context.Context, b fetch.Board, perRow int, notes []app.ScheduleOnly) fetched {
	now := a.App.Now()
	r := fetch.All(ctx, now, a.Log, []fetch.Board{b})[0]
	a.logProblems(ctx, b, r)
	body := emptyBoard(b)
	for _, n := range notes {
		if a.Guest {
			n.Vars = nil
		}
		body.ScheduleOnly = append(body.ScheduleOnly, scheduleOnlyBody(n))
	}
	if r.Err != nil {
		body.Error = a.words().explain(r.Err, "These departures could not be loaded.")
		return fetched{body: body}
	}
	body.Title = display.Clean(strings.TrimPrefix(r.Board.Title, b.Name+": "))
	loc := r.Board.At.Location()
	for _, row := range transit.Group(r.Board.Departures, 0, perRow) {
		body.Rows = append(body.Rows, rowFor(row, loc))
		for _, d := range row.Departures {
			if d.Realtime() {
				body.AsOf = older(body.AsOf, cmp.Or(d.AsOf, now), now)
			}
		}
	}
	if !r.Board.Next.IsZero() {
		body.Next = display.NextText(r.Board.Next, r.Board.At)
	}
	if r.Hidden != nil {
		body.Hidden = r.Hidden.Count
	}
	body.Problems = a.words().problemsOf(r.Board)
	if body.AsOf != nil {
		*body.AsOf = body.AsOf.In(loc)
	}
	return fetched{body: body, loc: loc, used: r.Used}
}

// older is the earliest of its times. asOf may be nil, and now keeps a source
// whose clock is ahead from seeming to know the future.
func older(asOf *time.Time, t, now time.Time) *time.Time {
	if t.After(now) {
		t = now
	}
	if asOf != nil && asOf.Before(t) {
		return asOf
	}
	return &t
}

// logProblems logs what is wrong with b when that changes: an open page fetches
// it again and again.
func (a *api) logProblems(ctx context.Context, b fetch.Board, r fetch.Result) {
	stops := make([]string, len(b.Stops))
	for i, s := range b.Stops {
		stops[i] = s.Name
	}
	err := errors.Join(append(slices.Clone(r.Warnings), r.Err)...)
	if !a.lasting.Changed(b.Name+"\x00"+strings.Join(stops, "\x00"), err) {
		return
	}
	log := a.Log.With(slog.Any("stops", stops))
	if b.Name != "" {
		log = a.Log.With(logs.Board(b.Name))
	}
	switch {
	case r.Err != nil:
		log.WarnContext(ctx, "board not loaded", logs.Err(err))
	case err != nil:
		log.WarnContext(ctx, "board incomplete", logs.Err(err))
	default:
		log.InfoContext(ctx, "board complete again")
	}
}

// problemsOf says what b lacks, and why where that is safe to show.
func (w words) problemsOf(b display.Board) []string {
	var out []string
	if len(b.Fallbacks) > 0 {
		out = append(out, "A stop's own source did not answer, so these are from its fallback.")
	}
	why := sentences(b.Problems...)
	if b.Partial {
		s := "Some departures may be missing."
		if len(why) == 0 {
			s += w.seeLog()
		}
		out = append(out, s)
	}
	return append(out, why...)
}

func rowFor(r transit.Row, loc *time.Location) rowBody {
	out := rowBody{Line: lineFor(r.Line), Headsign: display.Clean(r.Headsign), Direction: display.Clean(r.Direction)}
	for _, d := range r.Departures {
		out.Departures = append(out.Departures, departureBody{At: d.Time().In(loc), Live: d.Realtime(), Canceled: d.Status == transit.StatusCanceled})
	}
	return out
}

func lineFor(l transit.Line) lineBody {
	out := lineBody{Name: display.Clean(cmp.Or(l.ShortName, l.ID)), Color: transit.NormalizeColor(l.Color), Mode: string(l.Mode)}
	if id := display.Clean(l.ID); id != out.Name {
		out.ID = id
	}
	return out
}

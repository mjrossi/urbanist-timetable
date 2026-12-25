package fetch_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

var now = time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)

// answers gives one departure, on line 1 in a minute, and err; without a
// departure when it is not a partial result.
type answers struct{ err error }

func (a answers) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	var partial *transit.PartialError
	if a.err != nil && !errors.As(a.err, &partial) {
		return nil, a.err
	}
	return []transit.Departure{{Line: transit.Line{ID: "1"}, StopID: q.StopID, Scheduled: q.Now.Add(time.Minute), Status: transit.StatusScheduled}}, a.err
}

func one(t *testing.T, b fetch.Board) fetch.Result {
	t.Helper()
	b.Window = time.Hour
	return fetch.All(t.Context(), now, slog.New(slog.DiscardHandler), []fetch.Board{b})[0]
}

func texts(errs []error) []string {
	var out []string
	for _, err := range errs {
		out = append(out, err.Error())
	}
	return out
}

func TestFallbackBlockJoinsTheSource(t *testing.T) {
	b := fetch.Board{
		Name: "metro", Sources: []string{"metro"}, FallbackBlocks: map[string]string{"sched:BC": "sched"},
		Stops: []scheduler.Source{{
			Name: "metro:BC", Provider: answers{errors.New("down")}, StopID: "BC",
			Fallback: &scheduler.Source{Name: "sched:BC", Provider: answers{&transit.PartialError{Err: errors.New("no alerts")}}, StopID: "BC"},
		}},
	}
	r := one(t, b)
	if r.Err != nil {
		t.Fatal(r.Err)
	}
	if r.Board.Source != "metro, sched" {
		t.Errorf("source %q, want %q", r.Board.Source, "metro, sched")
	}
	if !slices.Equal(b.Sources, []string{"metro"}) {
		t.Errorf("board's own sources became %q", b.Sources)
	}
	want := []string{"stop BC (showing sched:BC): down", "stop BC: partial result: no alerts"}
	if diff := cmp.Diff(want, texts(r.Warnings)); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
}

func TestSomeStopsFail(t *testing.T) {
	good := scheduler.Source{Provider: answers{}, StopID: "A"}
	bad := scheduler.Source{Provider: answers{transit.ErrUnknownStop}, StopID: "B"}

	r := one(t, fetch.Board{Stops: []scheduler.Source{good, bad}})
	if r.Err != nil || r.UnknownStops || !r.Board.Partial {
		t.Errorf("err %v, unknown %v, partial %v", r.Err, r.UnknownStops, r.Board.Partial)
	}
	if diff := cmp.Diff([]string{"A"}, r.Answered); diff != "" {
		t.Errorf("answered (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"stop B: unknown stop"}, texts(r.Warnings)); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"stop B: unknown stop"}, texts(r.Board.Problems)); diff != "" {
		t.Errorf("the board's problems (-want +got):\n%s", diff)
	}

	r = one(t, fetch.Board{Stops: []scheduler.Source{bad}})
	if !errors.Is(r.Err, transit.ErrUnknownStop) || !r.UnknownStops || r.Answered != nil {
		t.Errorf("err %v, unknown %v, answered %v", r.Err, r.UnknownStops, r.Answered)
	}
}

func TestFiltersThatHideEverything(t *testing.T) {
	r := one(t, fetch.Board{Stops: []scheduler.Source{{Provider: answers{}, StopID: "A", Filter: transit.Filter{Lines: []string{"9"}}}}})
	if r.Hidden == nil || r.Hidden.Count != 1 || !slices.Equal(r.Hidden.Lines, []string{"1"}) {
		t.Fatalf("hidden %+v, want 1 on line 1", r.Hidden)
	}
	if r.Hidden.ByDirection {
		t.Error("ByDirection without a direction filter")
	}
	r = one(t, fetch.Board{Stops: []scheduler.Source{{Provider: answers{}, StopID: "A", Filter: transit.Filter{Directions: []string{"up"}}}}})
	if r.Hidden == nil || r.Hidden.Count != 1 || !r.Hidden.ByDirection {
		t.Errorf("hidden %+v, want 1 by direction", r.Hidden)
	}
}

func TestCheckStops(t *testing.T) {
	check := func(ids string, p transit.Provider) fetch.StopCheck {
		var stops []transit.Stop
		for _, id := range ids {
			stops = append(stops, transit.Stop{ID: string(id)})
		}
		c, err := fetch.CheckStops(t.Context(), p, now, time.Hour, stops, []string{"1", "9"})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := check("AB", answers{}); !slices.Equal(c.AbsentLines, []string{"9"}) || c.Unchecked != nil || c.UnknownErr != nil {
		t.Errorf("complete answers: %+v", c)
	}
	if c := check("AB", answers{transit.ErrUnknownStop}); c.Unknown != "A" || !errors.Is(c.UnknownErr, transit.ErrUnknownStop) {
		t.Errorf("unknown stops: %+v", c)
	}
	if c := check("A", answers{errors.New("down")}); !slices.Equal(texts(c.Unchecked), []string{"could not check stop A: down"}) {
		t.Errorf("a failure: %+v", c)
	}
	// Lines may be missing from a partial answer, but its stop exists.
	if c := check("A", answers{&transit.PartialError{Err: errors.New("late")}}); c.AbsentLines != nil || c.Unchecked != nil {
		t.Errorf("a partial answer: %+v", c)
	}
}

// twoWays has line R in both directions and a bus in one.
type twoWays struct{}

func (twoWays) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	dep := func(line, dir, headsign string) transit.Departure {
		return transit.Departure{Line: transit.Line{ID: line}, Direction: dir, Headsign: headsign, StopID: q.StopID, Scheduled: q.Now.Add(time.Minute)}
	}
	return []transit.Departure{dep("R", "0", "Braintree"), dep("R", "0", "Ashmont"), dep("R", "0", "Ashmont"), dep("R", "1", "Alewife"), dep("77", "1", "Arlington")}, nil
}

func TestHiddenAlternatives(t *testing.T) {
	r := one(t, fetch.Board{Stops: []scheduler.Source{{Provider: twoWays{}, StopID: "A", Filter: transit.Filter{Lines: []string{"R"}, Directions: []string{"inbound"}}}}})
	want := []fetch.Direction{{Name: "0", Headsigns: []string{"Ashmont", "Braintree"}}, {Name: "1", Headsigns: []string{"Alewife"}}}
	if diff := cmp.Diff(want, r.Hidden.Directions); diff != "" {
		t.Errorf("directions (-want +got):\n%s", diff)
	}
	r = one(t, fetch.Board{Stops: []scheduler.Source{{Provider: twoWays{}, StopID: "A", Filter: transit.Filter{Headsigns: []string{"Natick"}}}}})
	if diff := cmp.Diff([]string{"Alewife", "Arlington", "Ashmont", "Braintree"}, r.Hidden.Headsigns); diff != "" || r.Hidden.Directions != nil {
		t.Errorf("directions %v, headsigns (-want +got):\n%s", r.Hidden.Directions, diff)
	}
}

// zoned is a source whose stop IDs name their time zones; "" is unknown.
type zoned struct{ answers }

func (zoned) StopTimezone(_ context.Context, id string, _ time.Time) (*time.Location, bool) {
	loc, err := time.LoadLocation(id)
	return loc, err == nil && id != ""
}

func TestBoardsShowTheStopsTime(t *testing.T) {
	stop := func(p transit.Provider, id string) scheduler.Source {
		return scheduler.Source{Provider: p, StopID: id}
	}
	down := stop(zoned{answers{errors.New("down")}}, "Asia/Tokyo")
	tests := map[string]struct {
		stops    []scheduler.Source
		want     string
		wantZone bool
	}{
		"same clock as the reader":  {[]scheduler.Source{stop(zoned{}, "Europe/London")}, "08:00 GMT", false},
		"another clock":             {[]scheduler.Source{stop(zoned{}, "America/New_York")}, "03:00 EST", true},
		"zones with the same clock": {[]scheduler.Source{stop(zoned{}, "America/New_York"), stop(zoned{}, "America/Toronto")}, "03:00 EST", true},
		"zones that differ":         {[]scheduler.Source{stop(zoned{}, "America/New_York"), stop(zoned{}, "America/Chicago")}, "08:00 UTC", true},
		"unknown zone":              {[]scheduler.Source{stop(zoned{}, "")}, "08:00 UTC", true},
		"source without zones":      {[]scheduler.Source{stop(answers{}, "A")}, "08:00 UTC", true},
		"a stop that failed":        {[]scheduler.Source{down, stop(zoned{}, "America/New_York")}, "03:00 EST", true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b := one(t, fetch.Board{Stops: tt.stops}).Board
			if got := b.At.Format("15:04 MST"); got != tt.want || b.ShowZone != tt.wantZone || !b.At.Equal(now) {
				t.Errorf("at %s, zone shown %v; want %s, %v", got, b.ShowZone, tt.want, tt.wantZone)
			}
		})
	}
}

// later is a zoned source with one departure ten hours away.
type later struct{ zoned }

func (later) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	d := transit.Departure{Line: transit.Line{ID: "1"}, StopID: q.StopID, Scheduled: time.Date(2026, 11, 1, 15, 0, 0, 0, time.UTC), Status: transit.StatusScheduled}
	if !q.Contains(d.Scheduled) {
		return nil, nil
	}
	return []transit.Departure{d}, nil
}

// Phoenix and Los Angeles have the same clock until the night of
// 2026-11-01.
func TestClocksThatPartBeforeTheDeparture(t *testing.T) {
	phoenix, err := time.LoadLocation("America/Phoenix")
	if err != nil {
		t.Fatal(err)
	}
	evening := time.Date(2026, 10, 31, 22, 0, 0, 0, phoenix)
	stop := func(id string) scheduler.Source { return scheduler.Source{Provider: later{}, StopID: id} }
	for _, window := range []time.Duration{time.Hour, 12 * time.Hour} {
		both := []scheduler.Source{stop("America/Los_Angeles"), stop("America/Phoenix")}
		for _, stops := range [][]scheduler.Source{both[:1], both} {
			b := fetch.All(t.Context(), evening, slog.New(slog.DiscardHandler), []fetch.Board{{Stops: stops, Window: window}})[0].Board
			want := "America/Los_Angeles"
			if len(stops) == 2 {
				want = "America/Phoenix"
			}
			if got := b.At.Location().String(); got != want || !b.ShowZone {
				t.Errorf("window %s, %d stops: zone %s, shown %v; want %s, shown", window, len(stops), got, b.ShowZone, want)
			}
		}
	}
}

// in is a source whose only departure is that long after now.
type in time.Duration

func (d in) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	at := now.Add(time.Duration(d))
	if !q.Contains(at) {
		return nil, nil
	}
	return []transit.Departure{{Line: transit.Line{ID: "1"}, StopID: q.StopID, Scheduled: at, Status: transit.StatusScheduled}}, nil
}

func TestNextIsTheSoonestOfAllStops(t *testing.T) {
	var stops []scheduler.Source
	for _, wait := range []time.Duration{5 * time.Hour, 3 * time.Hour, 4 * time.Hour} {
		stops = append(stops, scheduler.Source{Provider: in(wait), StopID: "A"})
	}
	if got, want := one(t, fetch.Board{Stops: stops}).Board.Next, now.Add(3*time.Hour); !got.Equal(want) {
		t.Errorf("next %v, want %v", got, want)
	}
}

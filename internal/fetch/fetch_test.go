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

	r = one(t, fetch.Board{Stops: []scheduler.Source{bad}})
	if !errors.Is(r.Err, transit.ErrUnknownStop) || !r.UnknownStops || r.Answered != nil {
		t.Errorf("err %v, unknown %v, answered %v", r.Err, r.UnknownStops, r.Answered)
	}
}

func TestFiltersThatHideEverything(t *testing.T) {
	r := one(t, fetch.Board{Stops: []scheduler.Source{{Provider: answers{}, StopID: "A", Filter: transit.Filter{Lines: []string{"9"}}}}})
	if r.Hidden != 1 || !slices.Equal(r.HiddenLines, []string{"1"}) {
		t.Errorf("hidden %d on %v, want 1 on line 1", r.Hidden, r.HiddenLines)
	}
	if r.ByDirection {
		t.Error("ByDirection without a direction filter")
	}
	r = one(t, fetch.Board{Stops: []scheduler.Source{{Provider: answers{}, StopID: "A", Filter: transit.Filter{Directions: []string{"up"}}}}})
	if r.Hidden != 1 || !r.ByDirection {
		t.Errorf("hidden %d, by direction %v", r.Hidden, r.ByDirection)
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
	if diff := cmp.Diff(want, r.HiddenDirections); diff != "" {
		t.Errorf("directions (-want +got):\n%s", diff)
	}
	r = one(t, fetch.Board{Stops: []scheduler.Source{{Provider: twoWays{}, StopID: "A", Filter: transit.Filter{Headsigns: []string{"Natick"}}}}})
	if diff := cmp.Diff([]string{"Alewife", "Arlington", "Ashmont", "Braintree"}, r.HiddenHeadsigns); diff != "" || r.HiddenDirections != nil {
		t.Errorf("directions %v, headsigns (-want +got):\n%s", r.HiddenDirections, diff)
	}
}

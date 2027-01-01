package scheduler_test

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
)

func TestEmptyBoardLooksAhead(t *testing.T) {
	h := newHarness(nil)
	h.prov.empty, h.prov.later = true, 6*time.Hour
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 1 {
		t.Fatalf("pushes = %d, want 1", len(h.out.pushes))
	}
	next, ok := h.out.pushes[0].Next(start)
	if !ok || !next.Equal(start.Add(6*time.Hour)) {
		t.Errorf("Next = %s, %v; want %s", next, ok, start.Add(6*time.Hour))
	}
}

func TestLookAheadIsKeptWhileAhead(t *testing.T) {
	h := newHarness(nil)
	h.prov.empty, h.prov.later = true, 2*time.Hour
	for m := range 30 {
		h.now = start.Add(time.Duration(m) * time.Minute)
		h.runner.Tick(t.Context())
	}
	if h.prov.lookAheads != 1 {
		t.Errorf("look-aheads = %d, want 1 while the next departure is ahead", h.prov.lookAheads)
	}
	// Once it has left, the next tick looks again.
	h.now = start.Add(2*time.Hour + time.Minute)
	h.runner.Tick(t.Context())
	if h.prov.lookAheads != 2 {
		t.Errorf("look-aheads = %d, want 2 once the next departure has left", h.prov.lookAheads)
	}
}

func TestBoardWithDeparturesDoesNotLookAhead(t *testing.T) {
	h := newHarness(nil)
	h.prov.later = 6 * time.Hour
	h.runner.Tick(t.Context())
	if h.prov.lookAheads != 0 {
		t.Errorf("look-aheads = %d, want 0", h.prov.lookAheads)
	}
	if _, ok := h.out.pushes[0].Next(start); ok {
		t.Error("Next is set on a board with departures")
	}
}

func TestLookAheadFindingNothingWaits(t *testing.T) {
	h := newHarness(nil)
	h.prov.empty = true
	for m := range 15 {
		h.now = start.Add(time.Duration(m) * time.Minute)
		h.runner.Tick(t.Context())
	}
	if h.prov.lookAheads != 1 {
		t.Errorf("look-aheads = %d, want 1 within the retry delay", h.prov.lookAheads)
	}
	h.now = start.Add(15 * time.Minute)
	h.runner.Tick(t.Context())
	if h.prov.lookAheads != 2 {
		t.Errorf("look-aheads = %d, want 2 after the retry delay", h.prov.lookAheads)
	}
}

func TestFailedLookAheadStillPublishes(t *testing.T) {
	h := newHarness(nil)
	h.prov.empty, h.prov.lookAheadErr = true, errors.New("too many requests")
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 1 {
		t.Fatalf("pushes = %d, want 1", len(h.out.pushes))
	}
	if _, ok := h.out.pushes[0].Next(start); ok {
		t.Error("Next is set after a failed look-ahead")
	}
	if count(h.logs.debug, "could not look ahead") != 1 {
		t.Errorf("debug logs = %q, want one look-ahead failure", h.logs.debug)
	}
	if count(h.logs.msgs, "departures not fetched") != 0 {
		t.Errorf("logs = %q; a failed look-ahead is not a failed fetch", h.logs.msgs)
	}
}

func TestFallbackLooksAheadForItself(t *testing.T) {
	h := newFallbackHarness()
	h.prov.err = errors.New("down")
	h.fallback.empty, h.fallback.later = true, 3*time.Hour
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 1 {
		t.Fatalf("pushes = %d, want 1", len(h.out.pushes))
	}
	next, ok := h.out.pushes[0].Next(start)
	if !ok || !next.Equal(start.Add(3*time.Hour)) {
		t.Errorf("Next = %s, %v; want the fallback's %s", next, ok, start.Add(3*time.Hour))
	}
	if h.fallback.lookAheads != 1 {
		t.Errorf("fallback look-aheads = %d, want 1", h.fallback.lookAheads)
	}
}

func TestLookAheadIsForgottenWhenTheWindowFills(t *testing.T) {
	h := newHarness(nil)
	h.prov.empty, h.prov.later = true, 6*time.Hour
	h.runner.Tick(t.Context())
	// Departures return, then leave again: the old look-ahead is not
	// trusted, since its trip may have been canceled meanwhile.
	h.prov.empty = false
	h.now = start.Add(time.Minute)
	h.runner.Tick(t.Context())
	h.prov.empty = true
	h.now = start.Add(2 * time.Minute)
	h.runner.Tick(t.Context())
	if h.prov.lookAheads != 2 {
		t.Errorf("look-aheads = %d, want 2", h.prov.lookAheads)
	}
}

func TestLookAheadIsForgottenWhenItsTripDoesNotCome(t *testing.T) {
	tests := []struct {
		name string
		// later is the look-ahead's answer once the board's own fetch has
		// reached the first one, at start+2h, without returning it.
		later      time.Duration
		wantNext   time.Duration
		wantLooks  int
		wantNoNext bool
	}{
		{name: "a later trip replaces it", later: 10 * time.Hour, wantNext: 10 * time.Hour, wantLooks: 2},
		{name: "the same trip again is not trusted", later: 2 * time.Hour, wantLooks: 2, wantNoNext: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(nil)
			h.prov.empty, h.prov.later = true, 2*time.Hour
			h.runner.Tick(t.Context())
			h.prov.later = tt.later
			h.now = start.Add(90 * time.Minute)
			h.runner.Tick(t.Context())
			if h.prov.lookAheads != tt.wantLooks {
				t.Errorf("look-aheads = %d, want %d", h.prov.lookAheads, tt.wantLooks)
			}
			next, ok := h.out.pushes[len(h.out.pushes)-1].Next(h.now)
			if tt.wantNoNext {
				if ok {
					t.Errorf("Next = %s, want none", next)
				}
				return
			}
			if !ok || !next.Equal(start.Add(tt.wantNext)) {
				t.Errorf("Next = %s, %v; want %s", next, ok, start.Add(tt.wantNext))
			}
		})
	}
}

func TestBoardWithRowsDoesNotLookAheadForAnEmptyStop(t *testing.T) {
	busy, idle := &fakeProvider{}, &fakeProvider{empty: true, later: 6 * time.Hour}
	out := &fakeOutput{}
	b := scheduler.Board{
		Name: "metro",
		Sources: []scheduler.Source{
			{Name: "fake:busy", Provider: busy, StopID: "s1"},
			{Name: "fake:idle", Provider: idle, StopID: "s2"},
		},
		PollInterval: time.Minute,
		Window:       time.Hour,
		MaxStale:     5 * time.Minute,
		Location:     time.UTC,
	}
	r := scheduler.NewRunner(b, out, slog.New(slog.DiscardHandler), func() time.Time { return start })
	r.Tick(t.Context())
	if busy.lookAheads+idle.lookAheads != 0 {
		t.Errorf("look-aheads = %d, want 0 while the board has rows", busy.lookAheads+idle.lookAheads)
	}
}

func TestNextIsInTheBoardsLocation(t *testing.T) {
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Skip(err)
	}
	now := start.In(lisbon)
	snap := scheduler.Snapshot{At: now, Sources: []scheduler.SourceResult{{
		Usable: true,
		Next:   start.Add(6 * time.Hour).In(time.FixedZone("UTC-5", -5*60*60)),
	}}}
	next, ok := snap.Next(now)
	if !ok || next.Location() != lisbon || !next.Equal(start.Add(6*time.Hour)) {
		t.Errorf("Next = %s, %v; want %s", next, ok, start.Add(6*time.Hour).In(lisbon))
	}
}

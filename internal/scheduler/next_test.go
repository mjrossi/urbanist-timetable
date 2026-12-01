package scheduler_test

import (
	"errors"
	"testing"
	"time"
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
	if count(h.logs.debug, "look ahead") != 1 {
		t.Errorf("debug logs = %q, want one look-ahead failure", h.logs.debug)
	}
	if count(h.logs.msgs, "fetch departures") != 0 {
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

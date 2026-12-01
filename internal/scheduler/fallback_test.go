package scheduler_test

import (
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

type fallbackHarness struct {
	*harness
	fallback *fakeProvider
}

// newFallbackHarness is newHarness with a fallback on the board's stop:
// the primary has line "azul" filtered to itself, the fallback line "am"
// and no filter.
func newFallbackHarness() *fallbackHarness {
	h := &fallbackHarness{
		harness:  &harness{now: start, prov: &fakeProvider{}, out: &fakeOutput{}, logs: &logRecorder{}},
		fallback: &fakeProvider{line: "am"},
	}
	b := scheduler.Board{
		Name: "metro",
		Sources: []scheduler.Source{{
			Name: "fake:s1", Provider: h.prov, StopID: "s1",
			Filter:   transit.Filter{Lines: []string{"azul"}},
			Fallback: &scheduler.Source{Name: "sched:s1", Provider: h.fallback, StopID: "s1"},
		}},
		PollInterval: time.Minute,
		Window:       time.Hour,
		MaxStale:     5 * time.Minute,
		PerRow:       3,
		Quiet:        func(time.Time) bool { return h.quiet },
		Location:     time.UTC,
	}
	h.runner = scheduler.NewRunner(b, h.out, slog.New(h.logs), func() time.Time { return h.now })
	return h
}

// lines lists the line IDs shown in a snapshot, once each.
func lines(snap scheduler.Snapshot) []string {
	var out []string
	for _, r := range snap.Rows(snap.At) {
		for _, d := range r.Departures {
			if !slices.Contains(out, d.Line.ID) {
				out = append(out, d.Line.ID)
			}
		}
	}
	return out
}

func count(msgs []string, msg string) int {
	n := 0
	for _, m := range msgs {
		if m == msg {
			n++
		}
	}
	return n
}

func TestFallbackWhenPrimaryNeverSucceeded(t *testing.T) {
	h := newFallbackHarness()
	h.prov.err = errors.New("token: context deadline exceeded")
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 1 {
		t.Fatalf("pushes = %d, want 1 from the fallback", len(h.out.pushes))
	}
	snap := h.out.pushes[0]
	if src := snap.Sources[0]; !src.Fallback || src.Name != "sched:s1" {
		t.Errorf("source = %q fallback %v, want sched:s1 as fallback", src.Name, src.Fallback)
	}
	if diff := cmp.Diff([]string{"am"}, lines(snap)); diff != "" {
		t.Errorf("lines (-want +got):\n%s", diff)
	}
	if h.prov.calls != 1 || h.fallback.calls != 1 {
		t.Errorf("calls = primary %d fallback %d, want 1 and 1", h.prov.calls, h.fallback.calls)
	}
	if count(h.logs.msgs, "using fallback") != 1 {
		t.Errorf("logs = %q, want one \"using fallback\"", h.logs.msgs)
	}
}

func TestFallbackNotUsedWhileCacheIsFresh(t *testing.T) {
	h := newFallbackHarness()
	h.runner.Tick(t.Context())
	h.prov.err = errors.New("upstream down")
	h.now = start.Add(3 * time.Minute)
	h.runner.Tick(t.Context())
	if h.fallback.calls != 0 {
		t.Errorf("fallback calls = %d, want 0 while the cache is fresh", h.fallback.calls)
	}
	if snap := h.out.pushes[1]; snap.Sources[0].Fallback {
		t.Error("source marked as fallback while the cache is fresh")
	}
}

func TestFallbackAfterMaxStale(t *testing.T) {
	h := newFallbackHarness()
	h.runner.Tick(t.Context())
	h.prov.err = errors.New("upstream down")
	h.now = start.Add(6 * time.Minute)
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 2 {
		t.Fatalf("pushes = %d, want 2", len(h.out.pushes))
	}
	if diff := cmp.Diff([]string{"am"}, lines(h.out.pushes[1])); diff != "" {
		t.Errorf("lines (-want +got):\n%s", diff)
	}
}

func TestPrimaryRecoveryEndsFallback(t *testing.T) {
	h := newFallbackHarness()
	h.prov.err = errors.New("upstream down")
	h.runner.Tick(t.Context()) // primary fails, retry in 2m; fallback shown
	h.prov.err = nil
	h.now = start.Add(2 * time.Minute)
	h.runner.Tick(t.Context())
	if diff := cmp.Diff([]string{"azul"}, lines(h.out.pushes[1])); diff != "" {
		t.Errorf("lines after recovery (-want +got):\n%s", diff)
	}
	h.now = start.Add(3 * time.Minute)
	h.runner.Tick(t.Context())
	if n := count(h.logs.msgs, "fallback ended"); n != 1 {
		t.Errorf("\"fallback ended\" logged %d times, want 1: %q", n, h.logs.msgs)
	}
	if h.fallback.calls != 1 {
		t.Errorf("fallback calls = %d, want 1: none once the primary is back", h.fallback.calls)
	}
}

func TestStaleFallbackIsNotLoggedAsEnded(t *testing.T) {
	h := newFallbackHarness()
	h.prov.err = errors.New("upstream down")
	h.runner.Tick(t.Context()) // fallback shown
	h.fallback.err = errors.New("schedule down")
	h.now = start.Add(20 * time.Minute)
	h.runner.Tick(t.Context())
	if n := count(h.logs.msgs, "fallback ended"); n != 0 {
		t.Errorf("\"fallback ended\" logged %d times while the primary is down: %q", n, h.logs.msgs)
	}
	if n := count(h.logs.msgs, "no usable data; board not updated"); n != 1 {
		t.Errorf("logs = %q, want one \"no usable data\"", h.logs.msgs)
	}
}

// An answer with no departures is data: a suspended line or the end of
// service is shown as such, not replaced by the fallback's timetable.
func TestEmptyAnswerDoesNotFallBack(t *testing.T) {
	h := newFallbackHarness()
	h.prov.empty = true
	h.runner.Tick(t.Context())
	if h.fallback.calls != 0 {
		t.Errorf("fallback calls = %d, want 0 for an empty answer", h.fallback.calls)
	}
	if len(h.out.pushes) != 1 || h.out.pushes[0].Sources[0].Fallback {
		t.Errorf("want one push from the stop's own source")
	}
}

func TestBothDownPublishesNothing(t *testing.T) {
	h := newFallbackHarness()
	h.prov.err = errors.New("upstream down")
	h.fallback.err = errors.New("schedule down")
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 0 {
		t.Fatalf("pushes = %d, want 0", len(h.out.pushes))
	}
	if count(h.logs.msgs, "no usable data; board not updated") != 1 {
		t.Errorf("logs = %q, want \"no usable data\"", h.logs.msgs)
	}
}

func TestFallbackBacksOff(t *testing.T) {
	h := newFallbackHarness()
	h.prov.err = errors.New("upstream down")
	h.fallback.err = errors.New("schedule down")
	h.runner.Tick(t.Context()) // both fail, retry in 2m
	h.now = start.Add(time.Minute)
	h.runner.Tick(t.Context()) // both skipped
	if h.fallback.calls != 1 {
		t.Fatalf("fallback calls = %d, want 1 during backoff", h.fallback.calls)
	}
	h.fallback.err = nil
	h.now = start.Add(2 * time.Minute)
	h.runner.Tick(t.Context())
	if h.fallback.calls != 2 || len(h.out.pushes) != 1 {
		t.Fatalf("fallback calls = %d pushes = %d, want 2 and 1", h.fallback.calls, len(h.out.pushes))
	}
}

func TestNoFallbackFetchInQuietHours(t *testing.T) {
	h := newFallbackHarness()
	h.prov.err = errors.New("upstream down")
	h.runner.Tick(t.Context()) // fallback shown
	h.quiet = true
	for i := range 20 {
		h.now = start.Add(time.Duration(i+1) * time.Minute)
		h.runner.Tick(t.Context())
	}
	if h.prov.calls != 1 || h.fallback.calls != 1 {
		t.Errorf("calls = primary %d fallback %d in quiet hours, want 1 and 1", h.prov.calls, h.fallback.calls)
	}
}

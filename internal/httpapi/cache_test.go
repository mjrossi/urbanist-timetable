package httpapi

import (
	"context"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestMemoSharesAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		m := newMemo[int](15*time.Second, 10)
		load := func(context.Context) (int, error) {
			time.Sleep(time.Second)
			return int(calls.Add(1)), nil
		}
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				if v, err := m.get(t.Context(), "a", load); v != 1 || err != nil {
					t.Errorf("got %d, %v", v, err)
				}
			})
		}
		wg.Wait()
		time.Sleep(14 * time.Second)
		if v, _ := m.get(t.Context(), "a", load); v != 1 {
			t.Errorf("within 15s: load %d", v)
		}
		time.Sleep(2 * time.Second)
		if v, _ := m.get(t.Context(), "a", load); v != 2 {
			t.Errorf("after 15s: load %d", v)
		}
		if v, _ := m.get(t.Context(), "b", load); v != 3 {
			t.Errorf("another key: load %d", v)
		}
	})
}

// One reader closing the page must not fail the others, nor stop a download
// that the next request would start again.
func TestMemoOutlivesItsReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemo[int](15*time.Second, 10)
		load := func(ctx context.Context) (int, error) {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(time.Minute):
				return 7, nil
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := m.get(ctx, "a", load); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the reader's own", err)
		}
		if v, err := m.get(t.Context(), "a", load); v != 7 || err != nil {
			t.Errorf("the next reader got %d, %v", v, err)
		}
	})
}

func TestMemoKeepsAFewAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemo[string](time.Hour, 2)
		for _, k := range []string{"a", "b", "c"} {
			_, _ = m.get(t.Context(), k, func(context.Context) (string, error) { return k, nil })
			time.Sleep(time.Second)
		}
		if _, kept := m.entries["a"]; kept || len(m.entries) != 2 {
			t.Errorf("kept %d answers, the oldest %v", len(m.entries), kept)
		}
	})
}

func TestPool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opened := map[string]int{}
		p := newPool()
		open := func(_ context.Context, id string) (*system, error) {
			opened[id]++
			if id == "bad" {
				return nil, errors.New("no")
			}
			return &system{id: id, release: func() {}}, nil
		}
		get := func(id string) {
			t.Helper()
			if s, err := p.get(t.Context(), id, open); err != nil || s.id != id {
				t.Fatalf("%s: %v, %v", id, s, err)
			}
			time.Sleep(time.Second)
		}
		for _, id := range []string{"a", "b", "c", "d", "a", "e", "a", "b"} {
			get(id)
		}
		// b, used least recently, made room for e.
		for id, want := range map[string]int{"a": 1, "b": 2, "c": 1, "d": 1, "e": 1} {
			if opened[id] != want {
				t.Errorf("%s opened %d times, want %d", id, opened[id], want)
			}
		}
		time.Sleep(16 * time.Minute)
		get("a")
		if opened["a"] != 2 || len(p.systems) != 1 {
			t.Errorf("after 16 idle minutes: a opened %d times, %d systems kept", opened["a"], len(p.systems))
		}
		for range 2 {
			if _, err := p.get(t.Context(), "bad", open); err == nil {
				t.Error("no error")
			}
		}
		if opened["bad"] != 2 {
			t.Error("a failure was kept")
		}
	})
}

func TestPoolReleases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		released := map[string]int{}
		p := newPool()
		sofar := func() map[string]int {
			p.mu.Lock()
			defer p.mu.Unlock()
			return maps.Clone(released)
		}
		open := func(_ context.Context, id string) (*system, error) {
			if id == "slow" {
				time.Sleep(20 * time.Minute)
			}
			return &system{id: id, release: func() { released[id]++ }}, nil
		}
		for _, id := range []string{"a", "b", "c", "d", "e"} {
			_, _ = p.get(t.Context(), id, open)
			time.Sleep(time.Second)
		}
		if diff := cmp.Diff(map[string]int{"a": 1}, sofar()); diff != "" {
			t.Errorf("after the fifth (-want +got):\n%s", diff)
		}
		// It is dropped after 15 minutes, and is open after 20.
		gone, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, _ = p.get(gone, "slow", open)
		time.Sleep(16 * time.Minute)
		synctest.Wait()
		if got := sofar(); got["slow"] != 0 || got["e"] != 1 {
			t.Errorf("after 16 minutes: %v", got)
		}
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if diff := cmp.Diff(map[string]int{"a": 1, "b": 1, "c": 1, "d": 1, "e": 1, "slow": 1}, sofar()); diff != "" {
			t.Errorf("at the end (-want +got):\n%s", diff)
		}
	})
}

// Cutting a schedule download short fails it for the clock too, and the
// provider waits before it tries again. It allows itself 10 minutes.
func TestMemoWaitsForTheLongestDownload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemo[int](time.Second, 1)
		v, err := m.get(t.Context(), "a", func(ctx context.Context) (int, error) {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(10 * time.Minute):
				return 7, nil
			}
		})
		if v != 7 || err != nil {
			t.Errorf("got %d, %v", v, err)
		}
	})
}

// The monotonic clock stops while a laptop sleeps, so an answer's age must be
// told by the wall clock.
func TestMemoTellsAgeByTheWallClock(t *testing.T) {
	m := newMemo[int](time.Hour, 1)
	calls := 0
	load := func(context.Context) (int, error) { calls++; return calls, nil }
	_, _ = m.get(t.Context(), "a", load)
	if when := m.entries["a"].when; when != when.Round(0) {
		t.Errorf("%v holds a monotonic reading", when)
	}
	m.entries["a"].when = time.Now().Round(0).Add(time.Minute)
	if v, _ := m.get(t.Context(), "a", load); v != 2 {
		t.Error("an answer from the future, after the clock was set back, was kept")
	}
}

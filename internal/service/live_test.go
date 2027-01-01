package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// fakeClock records what reaches the clock at one address.
type fakeClock struct {
	host string

	mu        sync.Mutex
	pushes    map[string]int
	shown     map[string]bool
	expired   []string
	forgotten []string
	hang      bool
	// pushLag and forgetLag are how long requests take, even once canceled.
	pushLag, forgetLag time.Duration
	forgetting         int
	overlapped         bool
}

func (c *fakeClock) Host() string { return c.host }
func (c *fakeClock) ID() string   { return c.host }

func (c *fakeClock) PushApp(_ context.Context, name string, _ awtrix.App) error {
	time.Sleep(c.pushLag)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pushes[name]++
	c.shown[name] = true
	return nil
}

func (c *fakeClock) ExpireApp(ctx context.Context, name string) error {
	if c.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expired = append(c.expired, name)
	delete(c.shown, name)
	return nil
}

func (c *fakeClock) ForgetApps(ctx context.Context, names []string) ([]string, error) {
	c.mu.Lock()
	c.forgetting++
	c.overlapped = c.overlapped || c.forgetting > 1
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.forgetting--; c.mu.Unlock() }()
	time.Sleep(c.forgetLag)
	if c.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forgotten = append(c.forgotten, names...)
	return names, nil
}

func (c *fakeClock) pushed(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pushes[name]
}

func (c *fakeClock) boards() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	names := []string{}
	for n := range c.shown {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// bench is a Live with fake clocks by address.
type bench struct {
	t      *testing.T
	live   *Live
	clocks map[string]*fakeClock
	provs  map[string]transit.Provider
	state  string
	cancel context.CancelFunc
}

func newBench(t *testing.T) *bench {
	ctx, cancel := context.WithCancel(t.Context())
	b := &bench{
		t: t, clocks: map[string]*fakeClock{}, cancel: cancel, state: filepath.Join(t.TempDir(), "state.json"),
		provs: map[string]transit.Provider{"demo": &counting{}, "other": &counting{}},
	}
	b.live = NewLive(ctx, Options{State: b.state, Log: slog.New(slog.DiscardHandler)})
	b.live.connect = func(cfg *config.Config) (clock, error) {
		if _, err := NewClient(cfg); err != nil {
			return nil, err
		}
		return b.clock(cfg.Clock.URL), nil
	}
	t.Cleanup(func() { cancel(); b.live.Wait() })
	return b
}

func (b *bench) clock(host string) *fakeClock {
	if b.clocks[host] == nil {
		b.clocks[host] = &fakeClock{host: host, pushes: map[string]int{}, shown: map[string]bool{}}
	}
	return b.clocks[host]
}

func (b *bench) apply(src string) error {
	b.t.Helper()
	file, err := config.Decode([]byte(src))
	if err != nil {
		b.t.Fatal(err)
	}
	err = b.live.Apply(file, app.Saved{Providers: b.provs})
	synctest.Wait()
	return err
}

func (b *bench) must(src string) {
	b.t.Helper()
	if err := b.apply(src); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) shows(host string, want ...string) {
	b.t.Helper()
	if diff := cmp.Diff(append([]string{}, want...), b.clock(host).boards()); diff != "" {
		b.t.Errorf("boards on %s (-want +got):\n%s", host, diff)
	}
}

func clockAt(host string) string { return "[clock]\nurl = \"" + host + "\"\n" }

func boardOf(name, system, more string) string {
	return "[[boards]]\nname = \"" + name + "\"\nsystem = \"" + system + "\"\nstop = \"s1\"\n" + more
}

const demoSystems = "[providers.demo]\n[providers.other]\ntype = \"demo\"\n"

func TestLiveBoards(t *testing.T) {
	a, o := boardOf("a", "demo", ""), boardOf("b", "other", "")
	head := clockAt("one") + demoSystems
	tests := map[string]struct {
		after string
		// newProvider has the system of b opened again.
		newProvider bool
		want        []string
		expired     []string
		// a and b are the pushes right after the change, one for each start.
		a, b int
	}{
		"nothing changed":       {after: head + a + o, want: []string{"a", "b"}, a: 1, b: 1},
		"order changed":         {after: head + o + a, want: []string{"a", "b"}, a: 1, b: 1},
		"board added":           {after: head + a + o + boardOf("c", "demo", ""), want: []string{"a", "b", "c"}, a: 1, b: 1},
		"board changed":         {after: head + a + boardOf("b", "other", "per_row = 1\n"), want: []string{"a", "b"}, a: 1, b: 2},
		"its provider changed":  {after: head + a + o, newProvider: true, want: []string{"a", "b"}, expired: []string{"b"}, a: 1, b: 2},
		"board removed":         {after: head + a, want: []string{"a"}, expired: []string{"b"}, a: 1, b: 1},
		"board renamed":         {after: head + a + boardOf("c", "other", ""), want: []string{"a", "c"}, expired: []string{"b"}, a: 1, b: 1},
		"board taken off":       {after: head + a + boardOf("b", "other", "clock.show = false\n"), want: []string{"a"}, expired: []string{"b"}, a: 1, b: 1},
		"every board taken off": {after: head + boardOf("a", "demo", "clock.show = false\n") + boardOf("b", "other", "clock.show = false\n"), want: nil, expired: []string{"a", "b"}, a: 1, b: 1},
		"every board removed":   {after: head, want: nil, expired: []string{"a", "b"}, a: 1, b: 1},
		"clock settings change": {after: clockAt("one") + "username = \"me\"\n" + demoSystems + a + o, want: []string{"a", "b"}, a: 2, b: 2},
		"clock removed":         {after: demoSystems + a + o, want: nil, expired: []string{"a", "b"}, a: 1, b: 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newBench(t)
				b.must(head + a + o)
				b.shows("one", "a", "b")
				if tt.newProvider {
					b.provs = map[string]transit.Provider{"demo": b.provs["demo"], "other": &counting{}}
				}
				b.must(tt.after)
				b.shows("one", tt.want...)
				c := b.clock("one")
				slices.Sort(c.expired)
				if diff := cmp.Diff(tt.expired, c.expired); diff != "" {
					t.Errorf("expired (-want +got):\n%s", diff)
				}
				if c.pushed("a") != tt.a || c.pushed("b") != tt.b {
					t.Errorf("pushes = %v, want a %d and b %d", c.pushes, tt.a, tt.b)
				}
			})
		})
	}
}

// A board that did not change keeps its poll times and its data.
func TestLiveLeavesOtherBoardsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		head := clockAt("one") + demoSystems + boardOf("a", "demo", "")
		b.must(head + boardOf("b", "other", ""))
		time.Sleep(30 * time.Second)
		b.must(head + boardOf("b", "other", "per_row = 1\n"))
		if n := b.provs["demo"].(*counting).calls.Load(); n > 2 {
			t.Errorf("the unchanged board fetched %d times, want its fetch and look-ahead only", n)
		}
		time.Sleep(31 * time.Second)
		synctest.Wait()
		if n := b.clock("one").pushed("a"); n != 2 {
			t.Errorf("the unchanged board was pushed %d times in a minute, want 2", n)
		}
	})
}

func TestLiveMovesToAnotherClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		boards := demoSystems + boardOf("a", "demo", "")
		b.must(clockAt("one") + boards)
		b.must(clockAt("two") + boards)
		b.shows("one")
		b.shows("two", "a")
		if s, err := os.ReadFile(b.state); err != nil || !strings.Contains(string(s), `"two"`) {
			t.Errorf("state = %s, %v", s, err)
		}
	})
}

func TestLiveStartsLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		b.must(demoSystems + boardOf("a", "demo", ""))
		if b.live.State().Running {
			t.Error("running without a clock")
		}
		b.must(clockAt("one") + demoSystems + boardOf("a", "demo", ""))
		b.shows("one", "a")
		if !b.live.State().Running {
			t.Error("not running")
		}
	})
}

func TestLiveKeepsGoingAfterAMistake(t *testing.T) {
	good := clockAt("one") + demoSystems + boardOf("a", "demo", "")
	tests := map[string]struct {
		src  string
		want app.ClockState
	}{
		"a variable is not set": {clockAt("one") + "password = \"${TT_UNSET}\"\n" + demoSystems + boardOf("c", "demo", ""), app.ClockState{Running: true, Sent: true, Unset: []string{"TT_UNSET"}}},
		"a bad address":         {clockAt("ftp://one") + demoSystems + boardOf("c", "demo", ""), app.ClockState{Running: true, Sent: true, Failed: true}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newBench(t)
				b.must(good)
				if err := b.apply(tt.src); err == nil {
					t.Fatal("no error")
				}
				if diff := cmp.Diff(tt.want, b.live.State()); diff != "" {
					t.Errorf("state (-want +got):\n%s", diff)
				}
				time.Sleep(61 * time.Second)
				synctest.Wait()
				b.shows("one", "a")
				if n := b.clock("one").pushed("a"); n != 2 {
					t.Errorf("%d pushes, want 2: the board goes on", n)
				}
				b.must(good)
				if diff := cmp.Diff(app.ClockState{Running: true, Sent: true}, b.live.State()); diff != "" {
					t.Errorf("state once fixed (-want +got):\n%s", diff)
				}
			})
		})
	}
}

func TestLiveForgetsRenamedBoards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		b.must(clockAt("one") + demoSystems + boardOf("a", "demo", ""))
		b.must(clockAt("one") + demoSystems + boardOf("z", "demo", ""))
		if diff := cmp.Diff([]string{"a"}, b.clock("one").forgotten); diff != "" {
			t.Errorf("forgotten (-want +got):\n%s", diff)
		}
		s, err := os.ReadFile(b.state)
		if err != nil || strings.Contains(string(s), `"a"`) || !strings.Contains(string(s), `"z"`) {
			t.Errorf("state = %s, %v", s, err)
		}
	})
}

func TestLiveDoesNotWaitForAClockThatIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		head := clockAt("one") + demoSystems + boardOf("a", "demo", "")
		b.must(head + boardOf("b", "demo", "") + boardOf("c", "demo", ""))
		b.clock("one").hang = true
		began := time.Now()
		b.must(head)
		if took := time.Since(began); took > 5*time.Second {
			t.Errorf("took %v, want at most 5s", took)
		}
		b.must(head + boardOf("d", "demo", ""))
		if b.clock("one").overlapped {
			t.Error("two cleanups ran at once")
		}
		s, err := os.ReadFile(b.state)
		for _, name := range []string{`"b"`, `"c"`} {
			if err != nil || !strings.Contains(string(s), name) {
				t.Errorf("state = %s, %v; want %s still owed", s, err, name)
			}
		}
	})
}

func TestLiveManyChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		for i := range 10 {
			per := "per_row = " + string(rune('1'+i%9)) + "\n"
			file, err := config.Decode([]byte(clockAt("one") + demoSystems + boardOf("a", "demo", per)))
			if err != nil {
				t.Fatal(err)
			}
			if err := b.live.Apply(file, app.Saved{Providers: b.provs}); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		c := b.clock("one")
		before := c.pushed("a")
		time.Sleep(61 * time.Second)
		synctest.Wait()
		if got := c.pushed("a") - before; got != 1 {
			t.Errorf("%d pushes in a minute, want 1: one runner", got)
		}
		if len(c.expired) != 0 {
			t.Errorf("the board left the clock: %v", c.expired)
		}
	})
}

// A stop in the middle of a change must not hang or damage the state file.
func TestLiveStopsDuringAChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		b.must(clockAt("one") + demoSystems + boardOf("a", "demo", "") + boardOf("b", "demo", ""))
		b.clock("one").hang = true
		go func() { time.Sleep(time.Second); b.cancel() }()
		began := time.Now()
		_ = b.apply(clockAt("one") + demoSystems + boardOf("a", "demo", ""))
		b.live.Wait()
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("took %v to stop", took)
		}
		if s, err := os.ReadFile(b.state); err != nil || !strings.Contains(string(s), `"b"`) {
			t.Errorf("state = %s, %v; want the removed board still owed", s, err)
		}
		if err := b.apply(clockAt("one") + demoSystems + boardOf("a", "demo", "")); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v after the end, want canceled", err)
		}
	})
}

// gated answers once it is let go, as a long schedule download does.
type gated struct {
	open     chan struct{}
	calls    atomic.Int32
	canceled atomic.Int32
}

func (g *gated) Departures(ctx context.Context, _ transit.Query) ([]transit.Departure, error) {
	g.calls.Add(1)
	select {
	case <-g.open:
		return nil, nil
	case <-ctx.Done():
		g.canceled.Add(1)
		return nil, ctx.Err()
	}
}

func TestLiveChangesDoNotCancelALoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		g := &gated{open: make(chan struct{})}
		b.provs["demo"] = g
		b.must(clockAt("one") + demoSystems + boardOf("a", "demo", ""))
		b.must(clockAt("one") + demoSystems + boardOf("a", "demo", "per_row = 1\n"))
		if g.calls.Load() != 2 || g.canceled.Load() != 0 {
			t.Errorf("%d calls and %d canceled, want 2 and 0", g.calls.Load(), g.canceled.Load())
		}
		// The end of serve does cancel them, and waits until they are gone.
		b.cancel()
		b.live.Wait()
		if g.canceled.Load() != 2 {
			t.Errorf("%d canceled at the end, want 2", g.canceled.Load())
		}
	})
}

// One stop's times must not stand in for another's.
func TestLiveHidesABoardWhoseStopChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		head := clockAt("one") + demoSystems
		b.provs["other"] = &gated{open: make(chan struct{})}
		b.must(head + boardOf("a", "demo", ""))
		b.shows("one", "a")
		b.must(head + boardOf("a", "other", ""))
		b.shows("one")
	})
}

func TestLiveKeepsBoardsWhenASectionBreaks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		src := clockAt("one") + demoSystems + boardOf("a", "demo", "") + boardOf("b", "other", "")
		file, err := config.Decode([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		good := b.provs
		apply := func(provs map[string]transit.Provider, broken map[string]error) error {
			err := b.live.Apply(file, app.Saved{Providers: provs, Broken: broken})
			synctest.Wait()
			return err
		}
		if err := apply(good, nil); err != nil {
			t.Fatal(err)
		}
		bad, mistake := &counting{}, map[string]error{"other": errors.New("providers.other: bad address")}
		if err := apply(map[string]transit.Provider{"demo": good["demo"], "other": bad}, mistake); err == nil || !b.live.State().Failed {
			t.Errorf("err = %v, state %+v", err, b.live.State())
		}
		if err := apply(good, nil); err != nil {
			t.Fatal(err)
		}
		if n := b.clock("one").pushed("b"); n != 1 || bad.calls.Load() != 0 {
			t.Errorf("%d pushes, want 1: the board went on", n)
		}
	})
}

// A section that was broken from the start does not stop later changes.
func TestLiveStartsBesideABrokenSection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		broken := map[string]error{"other": errors.New("bad address")}
		for i, more := range []string{"", boardOf("c", "demo", "")} {
			file, err := config.Decode([]byte(clockAt("one") + demoSystems + boardOf("a", "demo", "") + boardOf("b", "other", "") + more))
			if err != nil {
				t.Fatal(err)
			}
			if err := b.live.Apply(file, app.Saved{Providers: b.provs, Broken: broken}); err != nil {
				t.Errorf("change %d: %v", i, err)
			}
		}
		synctest.Wait()
		if b.clock("one").pushed("c") != 1 {
			t.Error("the new board is not on the clock")
		}
		// Another mistake in it is a new stand-in for the same broken section.
		b.provs = map[string]transit.Provider{"demo": b.provs["demo"], "other": &counting{}}
		file, err := config.Decode([]byte(clockAt("one") + demoSystems + boardOf("a", "demo", "") + boardOf("b", "other", "") + boardOf("d", "demo", "")))
		if err != nil {
			t.Fatal(err)
		}
		if err := b.live.Apply(file, app.Saved{Providers: b.provs, Broken: broken}); err != nil {
			t.Errorf("after another mistake: %v", err)
		}
		synctest.Wait()
		if b.clock("one").pushed("d") != 1 {
			t.Error("the board added after another mistake is not on the clock")
		}
	})
}

// What a change replaces has to end first, even if it is slow to: it could
// push a removed board again, or write the same state file.
func TestLiveWaitsForWhatItReplaces(t *testing.T) {
	for name, slow := range map[string]func(*fakeClock){
		"a push":    func(c *fakeClock) { c.pushLag = time.Second },
		"a cleanup": func(c *fakeClock) { c.forgetLag = time.Second },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newBench(t)
				c := b.clock("one")
				head := clockAt("one") + demoSystems + boardOf("a", "demo", "")
				b.must(head + boardOf("b", "demo", ""))
				slow(c)
				b.must(head + boardOf("c", "demo", ""))
				b.must(head)
				time.Sleep(10 * time.Second)
				synctest.Wait()
				b.shows("one", "a")
				if c.overlapped {
					t.Error("two cleanups ran at once")
				}
			})
		})
	}
}

func TestLiveHidesABoardNowOutsideItsHours(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		head := clockAt("one") + "timezone = \"UTC\"\n" + demoSystems
		b.must(head + boardOf("a", "demo", ""))
		// The test's time starts at midnight.
		b.must(head + boardOf("a", "demo", "clock.active_hours = \"07:00-09:00\"\n"))
		if diff := cmp.Diff([]string{"a"}, b.clock("one").expired); diff != "" {
			t.Errorf("expired (-want +got):\n%s", diff)
		}
	})
}

func TestLiveFollowsAChangedFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		withFallback := func(stop string) string {
			return clockAt("one") + demoSystems + boardOf("a", "demo", "fallback = { system = \"other\", stop = \""+stop+"\" }\n")
		}
		check := func(change string, starts int) {
			t.Helper()
			c := b.clock("one")
			if c.pushed("a") != starts || len(c.expired) != starts-1 {
				t.Errorf("%s: %d starts, hidden %d times; want %d and %d", change, c.pushed("a"), len(c.expired), starts, starts-1)
			}
		}
		b.must(withFallback("f1"))
		b.must(withFallback("f2"))
		check("another stop", 2)
		b.provs = map[string]transit.Provider{"demo": b.provs["demo"], "other": &counting{}}
		b.must(withFallback("f2"))
		check("another provider", 3)
	})
}

// A system whose key is not set stops neither the clock nor other changes.
func TestLiveWithoutAKey(t *testing.T) {
	t.Setenv("CTA_API_KEY", "")
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		b.provs["cta"] = source.Failing(errors.New("no key"))
		var log bytes.Buffer
		b.live.opts.Log = slog.New(slog.NewTextHandler(&log, nil))
		b.must(clockAt("one") + demoSystems + boardOf("a", "demo", "") + boardOf("keyed", "cta", ""))
		b.shows("one", "a")
		if diff := cmp.Diff(app.ClockState{Running: true, Sent: true}, b.live.State()); diff != "" {
			t.Errorf("state (-want +got):\n%s", diff)
		}
		b.must(clockAt("one") + demoSystems + boardOf("b", "demo", "") + boardOf("keyed", "cta", ""))
		b.shows("one", "b")
		b.cancel()
		b.live.Wait()
		if n := strings.Count(log.String(), "CTA_API_KEY"); n != 1 {
			t.Errorf("the variable is logged %d times, want once:\n%s", n, log.String())
		}
	})
}

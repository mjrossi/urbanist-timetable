package service

import (
	"context"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/clockout"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// withdrawWait is how long a change waits for a clock that does not answer.
// Boards it does not hide leave when their lifetime ends.
const withdrawWait = 5 * time.Second

// clock is what Live needs of an *awtrix.Client.
type clock interface {
	clockout.Pusher
	clockout.Forgetter
	Host() string
	ID() string
}

// Live runs the clock of a configuration that can change. Create it with
// NewLive.
type Live struct {
	ctx     context.Context
	opts    Options
	connect func(*config.Config) (clock, error)
	state   atomic.Pointer[app.ClockState]
	// pushes is out, for State.
	pushes atomic.Pointer[clockout.Output]

	// loads are the requests of boards, which can outlast a change.
	loads sync.WaitGroup

	mu sync.Mutex
	// cfg is what runs, or nil when nothing does.
	cfg     *config.Config
	provs   map[string]transit.Provider
	clock   clock
	out     *clockout.Output
	boards  map[string]*liveBoard
	cleanup *task
}

// liveBoard is a board that is being pushed.
type liveBoard struct {
	cfg    config.Board
	runner *scheduler.Runner
	*task
}

// task is a goroutine that can be stopped.
type task struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func start(ctx context.Context, run func(context.Context)) *task {
	ctx, cancel := context.WithCancel(ctx)
	t := &task{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(t.done)
		defer cancel()
		run(ctx)
	}()
	return t
}

// NewLive returns a Live that shows nothing until Apply, and stops when ctx is
// done.
func NewLive(ctx context.Context, opts Options) *Live {
	l := &Live{ctx: ctx, opts: opts, boards: map[string]*liveBoard{}}
	l.connect = func(cfg *config.Config) (clock, error) { return NewClient(cfg) }
	l.state.Store(&app.ClockState{})
	return l
}

// State returns how the clock is doing. It does not wait for Apply.
func (l *Live) State() app.ClockState {
	s := *l.state.Load()
	if out := l.pushes.Load(); out != nil && s.Running {
		s.Sent, s.Failing = out.Delivery()
	}
	return s
}

// Wait returns once everything has stopped, after the end of NewLive's context.
func (l *Live) Wait() {
	<-l.ctx.Done()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range l.boards {
		<-b.done
	}
	if l.cleanup != nil {
		<-l.cleanup.done
	}
	l.loads.Wait()
	if l.cfg != nil {
		l.opts.Log.InfoContext(l.ctx, "stopped")
	}
}

// Apply makes the clock show the boards of file, which read saved's providers.
// Only boards that changed start again. On an error the clock goes on as it
// was.
func (l *Live) Apply(file *config.File, saved app.Saved) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ctx.Err(); err != nil {
		return err
	}
	err := l.apply(file, saved)
	s := app.ClockState{Running: l.cfg != nil, Unset: app.MissingVars(err)}
	s.Failed = err != nil && len(s.Unset) == 0
	if s.Running {
		s.Quota = l.cfg.QuotaUses(l.provs)
	}
	l.pushes.Store(l.out)
	l.state.Store(&s)
	return err
}

func (l *Live) apply(file *config.File, saved app.Saved) error {
	provs := saved.Providers
	if !file.HasClock() || len(file.BoardNames()) == 0 {
		l.stop()
		return nil
	}
	cfg, err := file.Config(os.LookupEnv)
	if err != nil {
		return err
	}
	if cfg = cfg.OnClock(); len(cfg.Boards) == 0 {
		l.stop()
		return nil
	}
	if err := cfg.RequireClock(); err != nil {
		return err
	}
	next, err := l.connect(cfg)
	if err != nil {
		return err
	}
	first := l.cfg == nil
	sameClock := !first && l.clock.ID() == next.ID()
	sameSettings := !first && l.cfg.Clock == cfg.Clock
	if !first {
		// A section that broke with this change is a mistake in it. One that
		// already was fails only its own boards.
		for name, err := range saved.Broken {
			if l.provs[name] != provs[name] {
				return err
			}
		}
	}
	lasting := make(map[string]transit.Provider, len(provs))
	for name, p := range provs {
		lasting[name] = &lastingLoads{p, l}
	}

	var changed []config.Board
	var toRun []scheduler.Board
	kept := map[string]bool{}
	for _, b := range cfg.Boards {
		if old := l.boards[b.Name]; old != nil && sameSettings && reflect.DeepEqual(old.cfg, b) && l.sameProviders(b, provs) {
			kept[b.Name] = true
			continue
		}
		sb, err := app.SchedulerBoard(cfg, b, lasting)
		if err != nil {
			return err
		}
		changed, toRun = append(changed, b), append(toRun, sb)
	}
	if len(changed) == 0 && len(kept) == len(l.boards) {
		l.cfg, l.provs = cfg, provs
		return nil
	}

	old := l.end(kept)
	gone := map[string]*liveBoard{}
	for name, b := range old {
		i := slices.IndexFunc(cfg.Boards, func(n config.Board) bool { return n.Name == name })
		// Until the first times of another stop are there, the old ones would
		// stand in for them.
		if !sameClock || i < 0 || !sameStops(b.cfg, cfg.Boards[i]) || !l.sameProviders(cfg.Boards[i], provs) {
			gone[name] = b
		}
	}
	if sameClock {
		l.out.Set(next, outputBoards(cfg))
		l.withdraw(gone)
	} else {
		l.withdraw(gone)
		l.out = NewOutput(cfg, next)
	}
	l.cfg, l.provs, l.clock = cfg, provs, next

	log := l.opts.Log
	if first {
		logStartup(l.ctx, log, l.opts.Version, cfg, next.Host())
	} else {
		log.InfoContext(l.ctx, "the configuration changed", slog.Int("boards", len(cfg.Boards)), slog.String("clock", next.Host()))
		logBoards(l.ctx, log, changed)
	}
	logQuotaUses(l.ctx, log, cfg.QuotaUses(provs))
	for i, sb := range toRun {
		r := scheduler.NewRunner(sb, l.out, log, nil)
		if b := old[sb.Name]; b != nil && sameClock {
			r.TakeOver(b.runner)
		}
		l.boards[sb.Name] = &liveBoard{changed[i], r, start(l.ctx, func(ctx context.Context) { _ = r.Run(ctx) })}
	}
	if l.opts.State != "" {
		l.cleanup = start(l.ctx, newCleanup(cfg, l.opts.State, next, log).Run)
	} else if first {
		log.InfoContext(l.ctx, "no state file; boards removed while this is not running keep their place on the clock")
	}
	return nil
}

// sameProviders reports whether b would read the providers it reads now.
func (l *Live) sameProviders(b config.Board, provs map[string]transit.Provider) bool {
	for _, s := range b.Stops {
		if l.provs[s.System] != provs[s.System] {
			return false
		}
		if fb := s.Fallback; fb != nil && l.provs[fb.System] != provs[fb.System] {
			return false
		}
	}
	return true
}

func sameStops(a, b config.Board) bool {
	return slices.EqualFunc(a.Stops, b.Stops, func(x, y config.Stop) bool {
		fx, fy := x.Fallback, y.Fallback
		return x.System == y.System && x.ID == y.ID && (fx == nil) == (fy == nil) &&
			(fx == nil || fx.System == fy.System && fx.ID == fy.ID)
	})
}

// lastingLoads is a provider whose requests go on when a board stops waiting,
// so that a change does not start a long download again. The end of l does
// cancel them.
type lastingLoads struct {
	transit.Provider
	l *Live
}

func (p *lastingLoads) Departures(ctx context.Context, q transit.Query) ([]transit.Departure, error) {
	type answer struct {
		deps []transit.Departure
		err  error
	}
	got := make(chan answer, 1)
	p.l.loads.Go(func() {
		deps, err := p.Provider.Departures(p.l.ctx, q)
		got <- answer{deps, err}
	})
	select {
	case a := <-got:
		return a.deps, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// stop takes every board off the clock.
func (l *Live) stop() {
	if l.cfg == nil {
		return
	}
	l.withdraw(l.end(nil))
	l.cfg, l.provs, l.clock, l.out = nil, nil, nil, nil
	l.opts.Log.InfoContext(l.ctx, "the clock is no longer updated: the configuration has no clock, or no boards for it")
}

// end stops the cleanup and every board not in kept, and returns those boards.
func (l *Live) end(kept map[string]bool) map[string]*liveBoard {
	ended := map[string]*liveBoard{}
	for name, b := range l.boards {
		if !kept[name] {
			ended[name] = b
			delete(l.boards, name)
			b.cancel()
		}
	}
	// Two cleanups would write the same file.
	if l.cleanup != nil {
		l.cleanup.cancel()
		<-l.cleanup.done
		l.cleanup = nil
	}
	for _, b := range ended {
		<-b.done
	}
	return ended
}

// withdraw hides boards that the clock may be showing.
func (l *Live) withdraw(boards map[string]*liveBoard) {
	ctx, cancel := context.WithTimeout(l.ctx, withdrawWait)
	defer cancel()
	var wg sync.WaitGroup
	for name, b := range boards {
		if !b.runner.Shown() {
			continue
		}
		wg.Go(func() {
			if err := l.out.Withdraw(ctx, name); err != nil && l.ctx.Err() == nil {
				l.opts.Log.InfoContext(l.ctx, "could not take a board off the clock; it leaves when its lifetime ends", slog.String("board", name), slog.Any("err", err))
			}
		})
	}
	wg.Wait()
}

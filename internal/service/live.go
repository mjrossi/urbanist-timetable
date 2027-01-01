package service

import (
	"context"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/clockout"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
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
	cfg   *config.Config
	provs map[string]transit.Provider
	// broken is the sections that could not be opened, and why.
	broken map[string]error
	// missing is the variables that sections lack, as logged last.
	missing map[string][]string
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
	if !file.HasClock() || len(file.BoardNames()) == 0 {
		l.stop()
		return nil
	}
	// A system whose keys are not set concerns only its own boards, and saved
	// has what works of it.
	cfg, missing, err := file.ConfigForClock(os.LookupEnv)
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
	if l.cfg != nil {
		// A section that broke with this change is a mistake in it. One that
		// already was fails only its own boards.
		for name, err := range saved.Broken {
			if l.broken[name] == nil && l.provs[name] != saved.Providers[name] {
				return err
			}
		}
	}
	if err := l.show(cfg, saved.Providers, next); err != nil {
		return err
	}
	l.broken = saved.Broken
	missing = read(cfg, missing)
	if !reflect.DeepEqual(l.missing, missing) {
		logMissing(l.ctx, l.opts.Log, missing)
	}
	l.missing = missing
	return nil
}

// show makes next the clock, and has it show cfg's boards, read from provs.
func (l *Live) show(cfg *config.Config, provs map[string]transit.Provider, next clock) error {
	changed, kept, err := l.compare(cfg, provs)
	if err != nil {
		return err
	}
	if len(changed) == 0 && len(kept) == len(l.boards) {
		l.cfg, l.provs = cfg, provs
		return nil
	}

	first := l.cfg == nil
	sameClock := !first && l.clock.ID() == next.ID()
	old := l.end(kept)
	if sameClock {
		l.out.Set(next, outputBoards(cfg))
		l.withdraw(l.misleading(old, cfg, provs))
	} else {
		l.withdraw(old)
		l.out = NewOutput(cfg, next)
	}
	l.cfg, l.provs, l.clock = cfg, provs, next

	l.logChange(first, changed)
	for _, c := range changed {
		r := scheduler.NewRunner(c.run, l.out, l.opts.Log, nil)
		if b := old[c.cfg.Name]; b != nil && sameClock {
			r.TakeOver(b.runner)
		}
		l.boards[c.cfg.Name] = &liveBoard{c.cfg, r, start(l.ctx, func(ctx context.Context) { _ = r.Run(ctx) })}
	}
	if l.opts.State != "" {
		l.cleanup = start(l.ctx, newCleanup(cfg, l.opts.State, next, l.opts.Log).Run)
	}
	return nil
}

// changedBoard is a board to start, and what its runner needs.
type changedBoard struct {
	cfg config.Board
	run scheduler.Board
}

// compare returns the boards of cfg to start, and the names of those that go on
// as they are.
func (l *Live) compare(cfg *config.Config, provs map[string]transit.Provider) (changed []changedBoard, kept map[string]bool, err error) {
	lasting := make(map[string]transit.Provider, len(provs))
	for name, p := range provs {
		lasting[name] = &lastingLoads{p, l}
	}
	kept = map[string]bool{}
	for _, b := range cfg.Boards {
		if old := l.boards[b.Name]; old != nil && l.cfg.Clock == cfg.Clock && reflect.DeepEqual(old.cfg, b) && app.SameProviders(b, l.provs, provs) {
			kept[b.Name] = true
			continue
		}
		run, err := app.SchedulerBoard(cfg, b, lasting)
		if err != nil {
			return nil, nil, err
		}
		changed = append(changed, changedBoard{b, run})
	}
	return changed, kept, nil
}

// misleading returns the boards of old to hide at once: those that left cfg,
// and those that read another stop now, since until its first times are there,
// the old ones would stand in for them.
func (l *Live) misleading(old map[string]*liveBoard, cfg *config.Config, provs map[string]transit.Provider) map[string]*liveBoard {
	hide := maps.Clone(old)
	for _, b := range cfg.Boards {
		if was := old[b.Name]; was != nil && sameStops(was.cfg, b) && app.SameProviders(b, l.provs, provs) {
			delete(hide, b.Name)
		}
	}
	return hide
}

func (l *Live) logChange(first bool, changed []changedBoard) {
	log, host := l.opts.Log, l.clock.Host()
	if first {
		logStartup(l.ctx, log, l.opts.Version, l.cfg, host)
		if l.opts.State == "" {
			log.InfoContext(l.ctx, "no state file; boards removed while this is not running keep their place on the clock")
		}
	} else {
		log.InfoContext(l.ctx, "the configuration changed", slog.Int("boards", len(l.cfg.Boards)), slog.String("clock", host))
		for _, c := range changed {
			logBoard(l.ctx, log, c.cfg)
		}
	}
	logQuotaUses(l.ctx, log, l.cfg.QuotaUses(l.provs))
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
				l.opts.Log.InfoContext(l.ctx, "could not take a board off the clock; it leaves when its lifetime ends", logs.Board(name), logs.Err(err))
			}
		})
	}
	wg.Wait()
}

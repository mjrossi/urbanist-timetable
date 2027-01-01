// Package service runs a configuration's boards on its clock.
package service

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/clockout"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// Options are what a Clock needs besides its configuration.
type Options struct {
	// State is the file that remembers the configured boards, so that ones
	// removed later also leave the clock. Empty keeps no record.
	State string
	// Version is for the startup log.
	Version string
	Log     *slog.Logger
}

// Clock polls the providers and pushes every board to the clock. Create it
// with New.
type Clock struct {
	cfg     *config.Config
	opts    Options
	missing map[string][]string
	client  *awtrix.Client
	provs   map[string]transit.Provider
	runners []*scheduler.Runner
}

// New builds the clock's client and the providers, which a opens. missing lists
// the variables that sections of the configuration lack.
func New(cfg *config.Config, missing map[string][]string, a *app.App, opts Options) (*Clock, error) {
	// A mistake in the clock's address is reported before one in a provider.
	client, err := NewClient(cfg)
	if err != nil {
		return nil, err
	}
	cfg = cfg.OnClock()
	provs, err := a.OpenBoards(cfg, missing)
	if err != nil {
		return nil, err
	}
	runners, err := NewRunners(cfg, provs, NewOutput(cfg, client), opts.Log)
	if err != nil {
		return nil, err
	}
	return &Clock{cfg: cfg, opts: opts, missing: read(cfg, missing), client: client, provs: provs, runners: runners}, nil
}

// Run keeps the boards on the clock until ctx is done, and returns ctx's error.
func (c *Clock) Run(ctx context.Context) error {
	log := c.opts.Log
	logStartup(ctx, log, c.opts.Version, c.cfg, c.client.Host())
	logMissing(ctx, log, c.missing)
	logQuotaUses(ctx, log, c.cfg.QuotaUses(c.provs))
	var wg sync.WaitGroup
	if c.opts.State != "" {
		wg.Go(func() { newCleanup(c.cfg, c.opts.State, c.client, log).Run(ctx) })
	} else {
		log.InfoContext(ctx, "no state file; boards removed while this is not running keep their place on the clock")
	}
	err := scheduler.RunAll(ctx, c.runners)
	wg.Wait()
	log.InfoContext(ctx, "stopped")
	return err
}

// NewClient returns a client for the clock in cfg.
func NewClient(cfg *config.Config) (*awtrix.Client, error) {
	var opts []awtrix.Option
	if cfg.Clock.Username != "" {
		opts = append(opts, awtrix.WithBasicAuth(cfg.Clock.Username, cfg.Clock.Password))
	}
	return awtrix.NewClient(cfg.Clock.URL, opts...)
}

// NewRunners returns a runner for each of cfg's boards, in their order.
func NewRunners(cfg *config.Config, provs map[string]transit.Provider, out scheduler.Output, log *slog.Logger) ([]*scheduler.Runner, error) {
	runners := make([]*scheduler.Runner, 0, len(cfg.Boards))
	for _, b := range cfg.Boards {
		sb, err := app.SchedulerBoard(cfg, b, provs)
		if err != nil {
			return nil, err
		}
		runners = append(runners, scheduler.NewRunner(sb, out, log, nil))
	}
	return runners, nil
}

// NewOutput returns the clock output for every board. pusher may be nil
// when apps are only built, not pushed.
func NewOutput(cfg *config.Config, pusher clockout.Pusher) *clockout.Output {
	return clockout.New(pusher, outputBoards(cfg))
}

func outputBoards(cfg *config.Config) map[string]clockout.Board {
	boards := make(map[string]clockout.Board, len(cfg.Boards))
	for _, b := range cfg.Boards {
		boards[b.Name] = clockout.Board{
			Render:   b.Clock.Render(),
			Lifetime: b.Clock.RemoveAfter.D(),
			Duration: b.Clock.ShowFor.D(),
		}
	}
	return boards
}

// Waits for a clock that is off or unreachable. Cleanup is not urgent, so
// the cap is long.
const (
	cleanupRetry    = time.Minute
	cleanupMaxRetry = time.Hour
)

func newCleanup(cfg *config.Config, path string, clock clock, log *slog.Logger) clockout.Cleanup {
	boards := make([]string, len(cfg.Boards))
	for i, b := range cfg.Boards {
		boards[i] = b.Name
	}
	return clockout.Cleanup{
		Path:      path,
		Clock:     clock.ID(),
		Boards:    boards,
		Forgetter: clock,
		Log:       log,
		Retry:     cleanupRetry,
		MaxRetry:  cleanupMaxRetry,
		Quiet:     cfg.Quiet,
	}
}

func logStartup(ctx context.Context, log *slog.Logger, version string, cfg *config.Config, clockHost string) {
	log.InfoContext(ctx, "starting",
		slog.String("version", version),
		slog.Int("boards", len(cfg.Boards)),
		slog.String("clock", clockHost),
		slog.Any("quiet_hours", cfg.Clock.QuietHours))
	for _, b := range cfg.Boards {
		logBoard(ctx, log, b)
	}
}

func logBoard(ctx context.Context, log *slog.Logger, b config.Board) {
	stops := make([]string, len(b.Stops))
	var fallbacks []string
	for i, s := range b.Stops {
		stops[i] = s.System + ":" + s.ID
		if fb := s.Fallback; fb != nil {
			fallbacks = append(fallbacks, fb.System+":"+fb.ID)
		}
	}
	attrs := []any{logs.Board(b.Name), slog.Any("stops", stops)}
	if len(fallbacks) > 0 {
		attrs = append(attrs, slog.Any("fallbacks", fallbacks))
	}
	attrs = append(attrs,
		slog.Any("active_hours", b.Clock.ActiveHours),
		slog.Duration("poll_interval", b.Clock.PollInterval.D()),
		slog.Duration("remove_after", b.Clock.RemoveAfter.D()))
	log.InfoContext(ctx, "board configured", attrs...)
}

// read is missing for only the systems that cfg's boards read.
func read(cfg *config.Config, missing map[string][]string) map[string][]string {
	out := map[string][]string{}
	for _, b := range cfg.Boards {
		for _, name := range b.Systems() {
			if vars := missing[name]; len(vars) > 0 {
				out[name] = vars
			}
		}
	}
	return out
}

// logMissing says which systems lack variables. They give their timetable, or
// nothing when that needs a key too.
func logMissing(ctx context.Context, log *slog.Logger, missing map[string][]string) {
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		log.WarnContext(ctx, "no live times from a system: its variables are not set", logs.System(name), slog.Any("variables", missing[name]))
	}
}

func logQuotaUses(ctx context.Context, log *slog.Logger, uses []config.QuotaUse) {
	for _, u := range uses {
		attrs := []any{slog.Any("systems", u.Providers), slog.Int("requests_per_month", u.Requests), slog.Int("monthly_quota", u.Quota)}
		if u.Over() {
			log.WarnContext(ctx, "estimated requests exceed the provider's monthly quota; raise refresh_interval or narrow active_hours", attrs...)
		} else {
			log.InfoContext(ctx, "estimated provider requests", attrs...)
		}
	}
}

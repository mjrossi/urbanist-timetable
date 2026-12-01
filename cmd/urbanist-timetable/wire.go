package main

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/clockout"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/providers"
)

// buildProviders constructs each configured provider once, so boards that
// share a provider share its caches and connections.
func buildProviders(blocks map[string]map[string]any, opts ...providers.Option) (map[string]transit.Provider, error) {
	reg := providers.Registry(opts...)
	out := make(map[string]transit.Provider, len(blocks))
	for name, raw := range blocks {
		typ, opts, err := catalog.Resolve(name, raw)
		if err != nil {
			return nil, fmt.Errorf("providers.%s: %w", name, err)
		}
		p, err := reg.Build(typ, opts)
		if err != nil {
			return nil, fmt.Errorf("providers.%s: %w", name, err)
		}
		out[name] = p
	}
	return out, nil
}

func newClock(cfg *config.Config) (*awtrix.Client, error) {
	var opts []awtrix.Option
	if cfg.Clock.Username != "" {
		opts = append(opts, awtrix.WithBasicAuth(cfg.Clock.Username, cfg.Clock.Password))
	}
	return awtrix.NewClient(cfg.Clock.URL, opts...)
}

func boardFor(cfg *config.Config, b config.Board, provs map[string]transit.Provider) (scheduler.Board, error) {
	sb := scheduler.Board{
		Name:         b.Name,
		PollInterval: b.PollInterval.D(),
		Window:       b.Window.D(),
		MaxStale:     b.MaxStale.D(),
		PerRow:       b.PerRow,
		Active:       b.Active,
		Quiet:        cfg.Quiet,
		Location:     b.Location(),
	}
	source := func(provider, stop string, f transit.Filter) (scheduler.Source, error) {
		p, ok := provs[provider]
		if !ok {
			return scheduler.Source{}, fmt.Errorf("board %s: provider %q not built", b.Name, provider)
		}
		return scheduler.Source{Name: provider + ":" + stop, Provider: p, StopID: stop, Filter: f}, nil
	}
	for _, s := range b.Stops {
		src, err := source(s.Provider, s.Stop, s.Filter())
		if err != nil {
			return scheduler.Board{}, err
		}
		if fb := s.Fallback; fb != nil {
			fsrc, err := source(fb.Provider, fb.Stop, s.FallbackFilter())
			if err != nil {
				return scheduler.Board{}, err
			}
			src.Fallback = &fsrc
		}
		sb.Sources = append(sb.Sources, src)
	}
	return sb, nil
}

func newRunners(cfg *config.Config, provs map[string]transit.Provider, out scheduler.Output, log *slog.Logger, now func() time.Time) ([]*scheduler.Runner, error) {
	runners := make([]*scheduler.Runner, 0, len(cfg.Boards))
	for _, b := range cfg.Boards {
		sb, err := boardFor(cfg, b, provs)
		if err != nil {
			return nil, err
		}
		runners = append(runners, scheduler.NewRunner(sb, out, log, now))
	}
	return runners, nil
}

// newClockOutput returns the clock output for every board. pusher may be nil
// when apps are only built, not pushed.
func newClockOutput(cfg *config.Config, pusher clockout.Pusher) *clockout.Output {
	boards := make(map[string]clockout.Board, len(cfg.Boards))
	for _, b := range cfg.Boards {
		boards[b.Name] = clockout.Board{
			Render:   b.Clock.Render(),
			Lifetime: b.Clock.Lifetime.D(),
			Duration: b.Clock.Duration.D(),
		}
	}
	return clockout.New(pusher, boards)
}

// Waits for a clock that is off or unreachable. Cleanup is not urgent, so
// the cap is long.
const (
	cleanupRetry    = time.Minute
	cleanupMaxRetry = time.Hour
)

func newCleanup(cfg *config.Config, path string, clock *awtrix.Client, log *slog.Logger) clockout.Cleanup {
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

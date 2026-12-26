package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/clockout"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/recent"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func clockCommand() *cli.Command {
	return &cli.Command{
		Name:     "clock",
		Usage:    "show boards on an AWTRIX NG clock",
		Commands: []*cli.Command{runCommand(), previewCommand()},
	}
}

func runCommand() *cli.Command {
	return &cli.Command{
		Name:  "run",
		Usage: "poll providers and push every board to the clock until stopped",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "state",
				Usage:   "file that remembers the configured boards, so ones removed from the config also leave the clock",
				Sources: cli.EnvVars("TIMETABLE_STATE"),
			},
		},
		Action: runBoards,
	}
}

// clockConfig loads the configuration for the commands that need a clock.
func clockConfig(c *cli.Command, note func(msg string)) (*config.Config, error) {
	cfg, err := loadConfig(c, note)
	if err != nil {
		return nil, err
	}
	if err := cfg.RequireClock(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return cfg, nil
}

func runBoards(ctx context.Context, c *cli.Command) error {
	log := newLogger(c)
	cfg, err := clockConfig(c, func(msg string) { log.WarnContext(ctx, msg) })
	if err != nil {
		return err
	}
	clock, err := newClock(cfg)
	if err != nil {
		return err
	}
	provs, err := newOpener(c, nil).OpenBlocks(cfg.Providers)
	if err != nil {
		return err
	}
	runners, err := newRunners(cfg, provs, newClockOutput(cfg, clock), log)
	if err != nil {
		return err
	}
	logStartup(ctx, log, cfg, clock.Host())
	logQuotaUses(ctx, log, cfg.QuotaUses(provs))
	var wg sync.WaitGroup
	if path := c.String("state"); path != "" {
		wg.Go(func() { newCleanup(cfg, path, clock, log).Run(ctx) })
	} else {
		log.InfoContext(ctx, "no state file; boards removed from the config keep their place on the clock")
	}
	err = scheduler.RunAll(ctx, runners)
	wg.Wait()
	log.InfoContext(ctx, "stopped")
	return err
}

func logStartup(ctx context.Context, log *slog.Logger, cfg *config.Config, clockHost string) {
	log.InfoContext(ctx, "starting",
		slog.String("version", version),
		slog.Int("boards", len(cfg.Boards)),
		slog.String("clock", clockHost),
		slog.Any("quiet_hours", cfg.Clock.QuietHours))
	for _, b := range cfg.Boards {
		stops := make([]string, len(b.Stops))
		var fallbacks []string
		for i, s := range b.Stops {
			stops[i] = s.System + ":" + s.ID
			if fb := s.Fallback; fb != nil {
				fallbacks = append(fallbacks, fb.System+":"+fb.ID)
			}
		}
		attrs := []any{slog.String("board", b.Name), slog.Any("stops", stops)}
		if len(fallbacks) > 0 {
			attrs = append(attrs, slog.Any("fallbacks", fallbacks))
		}
		attrs = append(attrs,
			slog.Any("active_hours", b.Clock.ActiveHours),
			slog.Duration("poll_interval", b.Clock.PollInterval.D()),
			slog.Duration("lifetime", b.Clock.Lifetime.D()))
		log.InfoContext(ctx, "board configured", attrs...)
	}
}

func logQuotaUses(ctx context.Context, log *slog.Logger, uses []config.QuotaUse) {
	for _, u := range uses {
		attrs := []any{slog.Any("providers", u.Providers), slog.Int("requests_per_month", u.Requests), slog.Int("monthly_quota", u.Quota)}
		if u.Over() {
			log.WarnContext(ctx, "estimated requests exceed the provider's monthly quota; raise refresh_interval or narrow active_hours", attrs...)
		} else {
			log.InfoContext(ctx, "estimated provider requests", attrs...)
		}
	}
}

func previewCommand() *cli.Command {
	return &cli.Command{
		Name:          "preview",
		Usage:         "fetch once and print each board's rows and payload, optionally pushing it",
		ShellComplete: completeFlagValues(map[string]func(*cli.Command) []recent.Entry{"board": completeBoards}),
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "board", Usage: "only this board"},
			&cli.BoolFlag{Name: "push", Usage: "also push the payload to the clock"},
			&cli.BoolFlag{Name: "json", Usage: "print only the JSON payload"},
		},
		Action: preview,
	}
}

func preview(ctx context.Context, c *cli.Command) error {
	cfg, err := clockConfig(c, warnOn(c))
	if err != nil {
		return err
	}
	log := newLogger(c)
	if name := c.String("board"); name != "" {
		cfg.Boards = filterBoards(cfg.Boards, name)
		if len(cfg.Boards) == 0 {
			return fmt.Errorf("no board named %q", name)
		}
	}
	push := c.Bool("push")
	var pusher clockout.Pusher
	if push {
		if pusher, err = newClock(cfg); err != nil {
			return err
		}
	}
	out := newClockOutput(cfg, pusher)
	provs, err := newOpener(c, nil).OpenBlocks(cfg.Providers)
	if err != nil {
		return err
	}
	runners, err := newRunners(cfg, provs, out, log)
	if err != nil {
		return err
	}
	instant := time.Now()
	var failed []error
	for i, r := range runners {
		b := cfg.Boards[i]
		snap, ok := r.Snapshot(ctx, instant.In(b.Location()))
		if err := ctx.Err(); err != nil {
			return err
		}
		if !ok {
			failed = append(failed, fmt.Errorf("board %s: every source failed", b.Name))
			continue
		}
		if err := writePreview(c.Root().Writer, b, out, snap, c.Bool("json")); err != nil {
			return err
		}
		if push {
			if err := out.Publish(ctx, snap); err != nil {
				return err
			}
		}
	}
	return errors.Join(failed...)
}

// writePreview prints a board's rows, unless jsonOnly, then the payload the
// clock would receive.
func writePreview(w io.Writer, b config.Board, out *clockout.Output, snap scheduler.Snapshot, jsonOnly bool) error {
	app, err := out.App(snap)
	if err != nil {
		return err
	}
	if !jsonOnly {
		next, _ := snap.Next(snap.At)
		printRows(w, b, snap.Rows(snap.At), snap.At, next)
	}
	return termout.WriteJSON(w, app)
}

// printRows prints the rows a preview shows; next is the departure the
// clock shows when there are none, or zero.
func printRows(w io.Writer, b config.Board, rows []transit.Row, now, next time.Time) {
	opts := b.Clock.Render()
	fmt.Fprintf(w, "# %s (%s layout) at %s\n", b.Name, opts.Layout, now.Format("15:04:05 MST"))
	switch {
	case len(rows) > 0:
	case next.IsZero():
		fmt.Fprintln(w, "#   (no departures)")
	default:
		fmt.Fprintf(w, "#   (no departures; next at %s)\n", next.Format("15:04"))
	}
	scrolls := false
	for _, v := range render.Views(rows, now, opts) {
		mins := make([]string, len(v.Row.Departures))
		for i, d := range v.Row.Departures {
			mins[i] = strconv.Itoa(d.MinutesUntil(now))
			if !d.Realtime() {
				mins[i] += "*"
			}
		}
		mark := ""
		switch {
		case !v.Shown:
			mark = " (not shown)"
		case v.Overflows:
			mark, scrolls = " ~", true
		}
		fmt.Fprintf(w, "#   %s %s %s%s\n", termout.Pad(v.Row.Line.ShortName, 8), termout.Pad(v.Name, 24), strings.Join(mins, " "), mark)
	}
	fmt.Fprintln(w, "#   (* = schedule only)")
	if scrolls {
		fmt.Fprintln(w, "#   (~ = too wide for its space; set a shorter name under [boards.clock.labels])")
	}
}

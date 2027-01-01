package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/clockout"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/recent"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/internal/service"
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
		Name:   "run",
		Usage:  "poll providers and push every board to the clock until stopped",
		Flags:  []cli.Flag{stateFlag()},
		Action: runBoards,
	}
}

func stateFlag() cli.Flag {
	return &cli.StringFlag{
		Name:    "state",
		Usage:   "file that remembers the configured boards, so ones removed from the config also leave the clock",
		Sources: cli.EnvVars("TIMETABLE_STATE"),
	}
}

// clockConfig loads the configuration for the commands that need a clock.
// missing are the variables that [providers] sections lack.
func clockConfig(c *cli.Command) (cfg *config.Config, missing map[string][]string, err error) {
	file, err := readConfig(c)
	if err != nil {
		return nil, nil, err
	}
	cfg, missing, err = file.ConfigForClock(os.LookupEnv)
	if err != nil {
		return nil, nil, err
	}
	if err := cfg.RequireClock(); err != nil {
		return nil, nil, fmt.Errorf("config: %w", err)
	}
	return cfg, missing, nil
}

func runBoards(ctx context.Context, c *cli.Command) error {
	log := newLogger(c)
	cfg, missing, err := clockConfig(c)
	if err != nil {
		return err
	}
	clock, err := service.New(cfg, newApp(c).Opener(), service.Options{State: c.String("state"), Version: version, Missing: missing, Log: log})
	if err != nil {
		return err
	}
	return clock.Run(ctx)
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
	cfg, missing, err := clockConfig(c)
	if err != nil {
		return err
	}
	log := newLogger(c)
	push := c.Bool("push")
	if name := c.String("board"); name == "" {
		cfg = cfg.OnClock()
	} else {
		cfg.Boards = filterBoards(cfg.Boards, name)
		if len(cfg.Boards) == 0 {
			return fmt.Errorf("no board named %q", name)
		}
		if push && !cfg.Boards[0].Clock.Shown() {
			return fmt.Errorf("board %s has clock.show = false, which keeps it off the clock", name)
		}
	}
	var pusher clockout.Pusher
	if push {
		if pusher, err = service.NewClient(cfg); err != nil {
			return err
		}
	}
	out := service.NewOutput(cfg, pusher)
	provs, err := newApp(c).Opener().OpenAvailable(cfg.Providers, missing)
	if err != nil {
		return err
	}
	runners, err := service.NewRunners(cfg, provs, out, log)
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

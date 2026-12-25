package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/recent"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func addCommand() *cli.Command {
	return &cli.Command{
		Name:  "add",
		Usage: "add a board to the configuration file, creating it when there is none",
		Description: "At a terminal without flags, asks for an agency or city, searches\n" +
			"for your stop, and saves it as a board that `departures` shows without\n" +
			"arguments; --lines, --name and --layout answer their questions. With\n" +
			"--system or --stop, or when input is not a terminal, --system and\n" +
			"--stop are required.\n\n" +
			"The board goes at the end of the --config file, after a [providers]\n" +
			"block when the file has none for the system. Comments and everything\n" +
			"else in the file are kept. When the file sets a [clock], also asks for\n" +
			"the board's layout there.\n\n" +
			"   urbanist-timetable config add\n" +
			"   urbanist-timetable config add --system bart --stop MONT --name work\n" +
			"   urbanist-timetable config add --system tfl --stop 940GZZLUKSX --layout rows",
		ShellComplete: completeFlagValues(boardFlagValues),
		Flags: append(boardFlags(),
			&cli.BoolFlag{Name: "stdout", Usage: "print the file with the board added instead of writing it"},
		),
		Action: addConfig,
	}
}

// boardFlags are the flags that describe the board.
func boardFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "system", Usage: "a system ID from `systems` or `agencies`"},
		&cli.StringSliceFlag{Name: "stop", Usage: "a stop ID for the board"},
		&cli.StringSliceFlag{Name: "lines", Usage: "only these lines (IDs or short names)"},
		&cli.StringFlag{Name: "name", Usage: "the board's name (default: from the stop)"},
		&cli.StringFlag{Name: "layout", Usage: "the board's layout on the clock: departure, rows or grid"},
	}
}

func addConfig(ctx context.Context, c *cli.Command) error {
	path := c.String("config")
	old, exists, err := readForAdding(c, path)
	if err != nil {
		return err
	}
	if !exists {
		old = configedit.Header
	}
	existing, err := config.Decode([]byte(old))
	if err != nil {
		return err
	}
	a, err := askAnswers(ctx, c, existing)
	if err != nil {
		return err
	}
	src, added, err := configedit.Append(old, a)
	if err != nil {
		return fmt.Errorf("config add: %w", err)
	}

	// A block already in the file is taken to be set up.
	var missing []string
	if added != "" {
		missing = missingVars(a.System)
	}
	w := c.Root().Writer
	if c.Bool("stdout") {
		if _, err := io.WriteString(w, src); err != nil {
			return err
		}
		if len(missing) > 0 {
			printKeyHint(c.Root().ErrWriter, a.System, missing, "")
		}
		return nil
	}

	saved, try := "Saved "+path, "urbanist-timetable departures"
	if exists {
		err = configedit.Replace(path, old, src)
		saved, try = "Added board "+a.Name+" to "+path, try+" "+a.Name
		if added != "" {
			saved += ", with [providers." + added + "]"
		}
	} else {
		err = configedit.Create(path, src)
	}
	if errors.Is(err, configedit.ErrChanged) || errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s changed while the board was being added, so nothing was saved; run `config add` again", path)
	}
	if err != nil {
		return fmt.Errorf("config add: %w", err)
	}
	fmt.Fprintln(w, saved+".")
	printTry(w, a.System, missing, try)
	return nil
}

// readForAdding reads the file a board is added to, which must be valid if
// it exists.
func readForAdding(c *cli.Command, path string) (src string, exists bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(path); err == nil {
			return "", false, newUsageError(c, "%s is a link to a file that does not exist", path)
		}
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("config add: %w", err)
	}
	if err := configedit.Check(string(b)); err != nil {
		return "", false, fmt.Errorf("fix %s first: %w", path, err)
	}
	return string(b), true, nil
}

// printTry says what to run next, once the missing variables are set.
func printTry(w io.Writer, sys directory.System, missing []string, try string) {
	if len(missing) > 0 {
		printKeyHint(w, sys, missing, ", then try: "+try)
		return
	}
	fmt.Fprintln(w, "Try: "+try)
}

// printKeyHint says which variables to set and where to get a key.
func printKeyHint(w io.Writer, sys directory.System, missing []string, then string) {
	fmt.Fprintf(w, "Set %s in the environment%s\n", strings.Join(missing, " and "), then)
	if sys.KeyInfo != "" {
		fmt.Fprintf(w, "Get a key at %s\n", termout.Clean(sys.KeyInfo))
	}
}

// askAnswers asks at a terminal, or reads the flags. existing is the file a
// board is added to, if any: its board names are taken, its blocks are
// where stops are searched, and the layout is asked for only when it sets a
// clock.
func askAnswers(ctx context.Context, c *cli.Command, existing *config.File) (configedit.Board, error) {
	dir := newDirectory(c)
	if c.IsSet("system") || c.IsSet("stop") || !isTerminal(c.Root().Reader) || !isTerminal(c.Root().ErrWriter) {
		return answersFromFlags(ctx, c, dir, existing)
	}
	given, err := givenAnswers(c, existing.BoardNames())
	if err != nil {
		return configedit.Board{}, err
	}
	p := prompter{
		in:  bufio.NewReader(c.Root().Reader),
		out: c.Root().ErrWriter,
		open: func(sys directory.System, b directory.Block) (transit.Provider, error) {
			return newOpener(c, dir).OpenSystem(ctx, existing, sys.ID, b)
		},
		find: func(ctx context.Context, words string) (directory.Results, error) {
			res, err := dir.Search(ctx, words)
			remember(c, recent.AddSystems(cacheDir(c), systemEntries(res.Systems)))
			return res, err
		},
		resolve: func(ctx context.Context, id string) (directory.System, directory.Block, error) {
			return chooseSystem(ctx, c.Root().ErrWriter, dir, id)
		},
		taken:      existing.BoardNames(),
		given:      given,
		askLayouts: existing.HasClock() && !c.IsSet("layout"),
	}
	a, err := p.ask(ctx)
	if err == nil {
		rememberStops(c, a.System.ID, stopEntries(a.Stops))
	}
	return a, err
}

// givenAnswers reads the board flags other than --system and --stop. They
// are checked before any question, so a bad flag does not waste answers.
func givenAnswers(c *cli.Command, taken []string) (configedit.Board, error) {
	layout, err := parseLayout(c, c.String("layout"))
	if err != nil {
		return configedit.Board{}, err
	}
	a := configedit.Board{Name: c.String("name"), Layout: layout}
	// An unset --lines reads as empty, not nil, and nil is what asks.
	if c.IsSet("lines") {
		a.Lines = c.StringSlice("lines")
	}
	switch {
	case a.Name == "":
	case !awtrix.ValidAppName(a.Name):
		return configedit.Board{}, newUsageError(c, "board name %q must be 1-32 letters, digits, - or _", a.Name)
	case slices.Contains(taken, a.Name):
		return configedit.Board{}, newUsageError(c, "a board named %q already exists; choose another --name", a.Name)
	}
	return a, nil
}

func answersFromFlags(ctx context.Context, c *cli.Command, dir *directory.Directory, existing *config.File) (configedit.Board, error) {
	taken := existing.BoardNames()
	id, stops := c.String("system"), c.StringSlice("stop")
	if id == "" || len(stops) == 0 {
		return configedit.Board{}, newUsageError(c, "give --system and --stop, such as `config add --system mta-subway --stop 127N`; find stop IDs with `stops`")
	}
	a, err := givenAnswers(c, taken)
	if err != nil {
		return configedit.Board{}, err
	}
	if a.System, a.Block, err = chooseSystem(ctx, c.Root().ErrWriter, dir, id); err != nil {
		return configedit.Board{}, err
	}
	for _, s := range dedupe(stops) {
		a.Stops = append(a.Stops, transit.Stop{ID: s})
	}
	if a.Name == "" {
		a.Name = configedit.BoardName(a.System.BlockName()+"-"+stops[0], taken)
	}
	return a, checkStops(ctx, c, dir, existing, a)
}

// checkStops fails when the system does not know one of a's stops, and
// warns about lines that do not leave from them. What cannot be checked,
// such as without keys or offline, is no reason to refuse the board.
func checkStops(ctx context.Context, c *cli.Command, dir *directory.Directory, existing *config.File, a configedit.Board) error {
	// A block in the file brings its own keys.
	if _, ok := existing.BlockFor(a.Block.Settings()); !ok && len(missingVars(a.System)) > 0 {
		return nil
	}
	w := c.Root().ErrWriter
	p, err := newOpener(c, dir).OpenSystem(ctx, existing, a.System.ID, a.Block)
	if err != nil {
		warn(w, inContext("could not check the stops", err))
		return ctx.Err()
	}
	// Asked for together, stops share one read of a schedule.
	deps, errs := make([][]transit.Departure, len(a.Stops)), make([]error, len(a.Stops))
	var wg sync.WaitGroup
	for i, s := range a.Stops {
		wg.Go(func() {
			deps[i], errs[i] = p.Departures(ctx, transit.Query{StopID: s.ID, Now: clock(), Window: config.DefaultWindow})
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for i, err := range errs {
		if errors.Is(err, transit.ErrUnknownStop) {
			e := &unknownStopsError{source: a.System.ID, stops: []string{a.Stops[i].ID}, err: inContext("nothing was saved", err)}
			e.lookUp(ctx, p)
			return e
		}
	}
	complete := true
	for i, err := range errs {
		if err != nil {
			complete = false
			// Departures show that the stop exists, even beside a problem.
			if len(deps[i]) == 0 {
				warn(w, inContext("could not check stop "+a.Stops[i].ID, err))
			}
		}
	}
	if seen := slices.Concat(deps...); complete {
		if absent := absentLines(a.Lines, seen); len(absent) > 0 {
			noteAbsentLines(w, absent, seen)
		}
	}
	return nil
}

// absentLines lists the lines that none of deps is on, or nothing when
// there are no departures to tell by.
func absentLines(lines []string, deps []transit.Departure) []string {
	if len(deps) == 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(lines), func(l string) bool {
		return len(transit.Filter{Lines: []string{l}, KeepCanceled: true}.Apply(time.Time{}, deps)) > 0
	})
}

// noteAbsentLines says that no departure is on the lines in absent, which is
// no mistake if they do not run at this hour.
func noteAbsentLines(w io.Writer, absent []string, deps []transit.Departure) {
	fmt.Fprintf(w, "note: nothing on %s in the next %d minutes; lines here then: %s\n", strings.Join(absent, ", "), int(config.DefaultWindow.Minutes()), strings.Join(termout.LineNames(deps), ", "))
}

func parseLayout(c *cli.Command, s string) (render.Layout, error) {
	if l, ok := layoutNamed(s); ok {
		return l, nil
	}
	return "", newUsageError(c, "layout %q must be departure, rows or grid", s)
}

// layoutNamed reads a layout. The default, departure or empty, is empty, so
// that no [boards.clock] is written for it.
func layoutNamed(s string) (render.Layout, bool) {
	switch l := render.Layout(strings.ToLower(strings.TrimSpace(s))); l {
	case "", render.LayoutDeparture:
		return "", true
	case render.LayoutRows, render.LayoutGrid:
		return l, true
	}
	return "", false
}

// chooseSystem finds a system for a new board by its ID, and warns when its
// schedule is large.
func chooseSystem(ctx context.Context, w io.Writer, dir *directory.Directory, id string) (directory.System, directory.Block, error) {
	sys, b, err := resolveSystem(ctx, dir, id)
	if err != nil {
		return sys, b, err
	}
	if mb := dir.LargeSchedule(ctx, sys); mb > 0 {
		fmt.Fprintf(w, "warning: %s's schedule is %d MB, which a small machine such as a NAS may struggle to load\n", id, mb)
	}
	return sys, b, nil
}

// missingVars lists the environment variables sys needs that are not set.
func missingVars(sys directory.System) []string {
	var out []string
	for _, v := range sys.Needs {
		if os.Getenv(v) == "" {
			out = append(out, v)
		}
	}
	return out
}

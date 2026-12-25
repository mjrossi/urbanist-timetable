package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/recent"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/source"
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
			"The board goes at the end of the --config file. A system that is not\n" +
			"verified also gets a [providers] section, before the boards. Comments and\n" +
			"everything else in the file are kept. When the file has a clock's address,\n" +
			"also asks for the board's layout there.\n\n" +
			"For an agency that no search finds, give its feeds with --static, --realtime\n" +
			"or both. The file names the environment variable that holds a key, which\n" +
			"--key-var gives, with --key-param or --key-header. An address with a key\n" +
			"that is recognized in it is not saved.\n\n" +
			"   urbanist-timetable config add\n" +
			"   urbanist-timetable config add --system bart --stop MONT --name work\n" +
			"   urbanist-timetable config add --system tfl --stop 940GZZLUKSX --layout rows\n" +
			"   urbanist-timetable config add --static https://example.org/gtfs.zip --stop 12",
		ShellComplete: completeFlagValues(boardFlagValues),
		Flags: append(append(boardFlags(), feedFlags()...),
			&cli.BoolFlag{Name: "stdout", Usage: "print the file with the board added instead of writing it"},
		),
		Action: savesLast(addConfig),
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
	if c.Args().Present() {
		return newUsageError(c, "add takes no words: run `config add` alone to search, or give --system and --stop")
	}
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
	if name, ok := existing.BlockFor(a.Block.Settings(), true); ok && a.System.Source == directory.SourceGiven {
		fmt.Fprintf(c.Root().ErrWriter, "note: [providers.%s] in the file already reads this feed, and stays as it is\n", termout.Clean(name))
	}
	src, added, err := configedit.Append(old, a)
	if err != nil {
		return fmt.Errorf("config add: %w", err)
	}

	missing := missingFor(existing, a.System, a.Block)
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
		return &notSavedError{path, err}
	}
	fmt.Fprintln(w, saved+".")
	if vars := unsetOptional(a.Block); len(vars) > 0 && added == "" {
		fmt.Fprintf(w, "Optional: %s in the environment.\n", strings.Join(vars, " and "))
	}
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
	return string(b), true, checkForChange(path, string(b))
}

// checkForChange fails unless src, the file at path, is valid and in the
// format that the commands write.
func checkForChange(path, src string) error {
	if file, err := config.Decode([]byte(src)); err == nil && file.Old() {
		return fmt.Errorf("%s: %w", path, configedit.ErrOldFormat)
	}
	if err := configedit.Check(src); err != nil {
		return fmt.Errorf("fix %s first: %w", path, err)
	}
	return nil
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
	printKeySource(w, sys)
}

// printKeySource says where to get a system's key. A verified system's page
// about its data does.
func printKeySource(w io.Writer, sys directory.System) {
	if u := cmp.Or(sys.KeyInfo, sys.InfoURL); u != "" {
		fmt.Fprintf(w, "Get a key at %s\n", termout.Clean(u))
	}
}

// askAnswers asks at a terminal, or reads the flags. existing is the file a
// board is added to, if any: its board names are taken, its blocks are
// where stops are searched, and the layout is asked for only when it sets a
// clock.
func askAnswers(ctx context.Context, c *cli.Command, existing *config.File) (configedit.Board, error) {
	dir := newDirectory(c)
	if c.IsSet("system") || c.IsSet("stop") || givesFeeds(c) || !canAsk(c) {
		return answersFromFlags(ctx, c, dir, existing)
	}
	given, err := givenAnswers(c, existing.BoardNames())
	if err != nil {
		return configedit.Board{}, err
	}
	p := prompter{
		in:  bufio.NewReader(c.Root().Reader),
		out: c.Root().ErrWriter,
		open: func(sys directory.System, b directory.Block) (transit.Provider, []string, error) {
			return openNew(ctx, newOpener(c, dir), existing, sys, b)
		},
		find: func(ctx context.Context, words string) (directory.Results, error) {
			res, err := dir.Search(ctx, words)
			remember(c, recent.AddSystems(cacheDir(c), systemEntries(res.Systems)))
			return res, err
		},
		resolve: func(ctx context.Context, id string) (directory.System, directory.Block, error) {
			return chooseSystem(ctx, c.Root().ErrWriter, dir, id)
		},
		feeds: func(f directory.Feeds) (directory.System, directory.Block, error) {
			return chooseFeeds(ctx, c.Root().ErrWriter, dir, f)
		},
		taken:      existing.BoardNames(),
		given:      given,
		askLayouts: existing.HasClock() && !c.IsSet("layout"),
	}
	a, err := p.ask(ctx)
	if err == nil && a.System.Source != directory.SourceGiven {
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
		a.Lines = given(c, "lines")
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
	id, stops := c.String("system"), given(c, "stop")
	switch {
	case givesFeeds(c) && len(stops) == 0:
		return configedit.Board{}, newUsageError(c, "give --stop with the ID of a stop in the feed; without flags, `config add` asks for the addresses and searches")
	case givesFeeds(c):
	case c.IsSet("key-param") || c.IsSet("key-header") || c.IsSet("key-var"):
		return configedit.Board{}, newUsageError(c, "--key-param, --key-header and --key-var are for feeds given with --static or --realtime")
	case id == "" || len(stops) == 0:
		return configedit.Board{}, newUsageError(c, "give --system and --stop, such as `config add --system mta-subway --stop 127N`; find stop IDs with `stops`")
	}
	a, err := givenAnswers(c, taken)
	if err != nil {
		return configedit.Board{}, err
	}
	if givesFeeds(c) {
		a.System, a.Block, err = chooseFeeds(ctx, c.Root().ErrWriter, dir, feedsFromFlags(c))
	} else {
		a.System, a.Block, err = chooseSystem(ctx, c.Root().ErrWriter, dir, id)
	}
	if err != nil {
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
	w := c.Root().ErrWriter
	p, missing, err := openNew(ctx, newOpener(c, dir), existing, a.System, a.Block)
	if err != nil {
		warn(w, inContext("could not check the stops", err))
		return ctx.Err()
	}
	if p == nil {
		warn(w, fmt.Errorf("could not check the stops: %s not set", strings.Join(missing, " and ")))
		return nil
	}
	check, err := fetch.CheckStops(ctx, p, clock(), config.DefaultWindow, a.Stops, a.Lines)
	if err != nil {
		return err
	}
	if check.UnknownErr != nil {
		e := &unknownStopsError{source: a.System.ID, stops: []string{check.Unknown}, err: inContext("nothing was saved", check.UnknownErr)}
		if a.System.Source == directory.SourceGiven {
			e.source = ""
		}
		e.lookUp(ctx, p)
		return e
	}
	for _, err := range check.Unchecked {
		warn(w, err)
	}
	if len(missing) > 0 && len(check.Unchecked) == 0 {
		verb := "is"
		if len(missing) > 1 {
			verb = "are"
		}
		fmt.Fprintf(w, "note: checked against the schedule only, as %s %s not set\n", strings.Join(missing, " and "), verb)
	}
	if len(check.AbsentLines) > 0 {
		noteAbsentLines(w, check.AbsentLines, check.Departures)
	}
	return nil
}

// openNew opens the system of a board to add. When its keys are missing, p is
// its schedule alone, or nil if that needs a key too.
func openNew(ctx context.Context, o source.Opener, existing *config.File, sys directory.System, b directory.Block) (p transit.Provider, missing []string, err error) {
	if missing = missingFor(existing, sys, b); len(missing) > 0 {
		p, err = o.OpenSchedule(b)
		return p, missing, err
	}
	p, err = o.OpenSystem(ctx, existing, sys, b)
	return p, nil, err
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
// that no setting is written for it.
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
	warnLarge(ctx, w, dir, sys)
	return sys, b, nil
}

// chooseFeeds is chooseSystem for a system given by its feeds.
func chooseFeeds(ctx context.Context, w io.Writer, dir *directory.Directory, f directory.Feeds) (directory.System, directory.Block, error) {
	sys, b, err := directory.FromFeeds(f)
	if err != nil {
		return sys, b, err
	}
	for _, a := range append([]string{f.Static}, f.Realtime...) {
		if params := directory.LiteralParams(a); len(params) > 0 {
			fmt.Fprintf(w, "note: the file keeps what the address gives for %s; if that is a key, write ${NAME} there and set the variable NAME\n", termout.Clean(strings.Join(params, ", ")))
		}
	}
	warnLarge(ctx, w, dir, sys)
	return sys, b, nil
}

func warnLarge(ctx context.Context, w io.Writer, dir *directory.Directory, sys directory.System) {
	if mb := dir.LargeSchedule(ctx, sys); mb > 0 {
		fmt.Fprintf(w, "warning: %s's schedule is %d MB, which a small machine such as a NAS may struggle to load\n", sys.ID, mb)
	}
}

// missingFor lists the environment variables a board of sys needs that are
// not set. A section in the file is taken to bring its own keys.
func missingFor(file *config.File, sys directory.System, b directory.Block) []string {
	if _, ok := file.BlockFor(b.Settings(), sys.Source == directory.SourceGiven); ok {
		return nil
	}
	return unset(sys.Needs)
}

// unsetOptional lists the variables b works without that are not set.
func unsetOptional(b directory.Block) []string {
	vars := make([]string, len(b.Optional))
	for i, o := range b.Optional {
		vars[i] = o.Var
	}
	return unset(vars)
}

func unset(vars []string) []string {
	return slices.DeleteFunc(slices.Clone(vars), func(v string) bool { return os.Getenv(v) != "" })
}

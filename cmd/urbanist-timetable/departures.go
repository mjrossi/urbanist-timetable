package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/providers"
)

// clock is the command's time source; tests replace it.
var clock = time.Now

// clearScreen moves the cursor home and clears the terminal.
const clearScreen = "\x1b[H\x1b[2J"

const departuresUsage = "give a system and one or more stop IDs, such as `departures mta-subway 127N`"

func departuresCommand() *cli.Command {
	return &cli.Command{
		Name:      "departures",
		Usage:     "print the next departures at one or more stops",
		ArgsUsage: "[<board> | <system> <stop>...]",
		Description: "Without arguments, prints every [[boards]] entry in the config; with one, that\n" +
			"board. Otherwise <system> is an ID from `agencies` or a\n" +
			"[providers.NAME] block in the config.\n" +
			"With --static or --realtime there is no source. Flags replace a board's\n" +
			"settings, including those of stops' fallbacks. Times marked * are\n" +
			"timetabled, without a live prediction. Times are the stop's own, with\n" +
			"the zone named where it differs from yours. A board whose stops are in\n" +
			"different zones shows your time, with your zone named. The --json shape may change\n" +
			"before 1.0.\n\n" +
			"   urbanist-timetable departures\n" +
			"   urbanist-timetable departures mta-subway 127N\n" +
			"   urbanist-timetable departures mta-subway 127N --lines 1,2,3 --watch\n" +
			"   urbanist-timetable departures --static URL.zip --realtime URL.pb STOP_ID\n" +
			"   urbanist-timetable departures --static URL.zip STOP_ID",
		ShellComplete: completeDepartures,
		Flags: []cli.Flag{
			&cli.StringSliceFlag{Name: "lines", Usage: "only these lines (IDs or short names)"},
			&cli.StringSliceFlag{Name: "headsigns", Usage: "only trips whose final stop contains one of these"},
			&cli.StringSliceFlag{Name: "directions", Usage: "only these directions, as --json names them, such as Westbound; where there are none, use a platform's stop ID"},
			&cli.DurationFlag{Name: "min-lead", Usage: "leave out departures sooner than this, such as the walk to the stop"},
			&cli.BoolFlag{Name: "canceled", Usage: "include canceled departures, marked x"},
			&cli.DurationFlag{Name: "window", Value: config.DefaultWindow, Usage: "how far ahead to look"},
			&cli.IntFlag{Name: "per-row", Value: config.DefaultPerRow, Usage: "departures per row; 0 for all"},
			&cli.IntFlag{Name: "limit", Usage: "rows to show; 0 for all"},
			&cli.StringFlag{
				Name:      "long-waits",
				Usage:     "how to write waits of an hour or more: time, such as 13:04, or minutes; replaces long_waits in the config",
				Value:     string(config.LongWaitsTime),
				Sources:   cli.EnvVars("TIMETABLE_LONG_WAITS"),
				Validator: func(s string) error { return config.LongWaits(s).Validate() },
			},
			&cli.BoolFlag{
				Name:    "show-timezone",
				Usage:   "always name the time zone beside the time, even when it is yours; replaces show_timezone in the config",
				Sources: cli.NewValueSourceChain(newNonEmptyEnv("TIMETABLE_SHOW_TIMEZONE")),
			},
			&cli.BoolFlag{Name: "json", Usage: "print JSON instead of text"},
			&cli.BoolFlag{Name: "watch", Usage: "redraw every --interval until stopped"},
			&cli.DurationFlag{Name: "interval", Value: 30 * time.Second, Usage: "time between redraws with --watch"},
			&cli.StringSliceFlag{Name: "realtime", Usage: "a GTFS-Realtime TripUpdates URL, instead of a system"},
			&cli.StringFlag{Name: "static", Usage: "a GTFS schedule zip, alone or with --realtime, instead of a system"},
		},
		Action: departures,
	}
}

func departures(ctx context.Context, c *cli.Command) error {
	w := c.Root().Writer
	watching := c.Bool("watch")
	switch {
	case watching && c.Bool("json"):
		return newUsageError(c, "--watch and --json cannot be used together")
	case watching && c.Duration("interval") < config.MinPollInterval:
		return newUsageError(c, "--interval must be at least %s", config.MinPollInterval)
	case watching && !isTerminal(w):
		return errors.New("--watch needs a terminal")
	}

	var (
		q      query
		source string
		err    error
	)
	args := c.Args().Slice()
	switch {
	case len(c.StringSlice("realtime")) > 0 || c.String("static") != "":
		q, err = feedQuery(c, args)
	case len(args) >= 2:
		q, err = sourceQuery(ctx, c, args[0], args[1:])
		source = args[0]
	default:
		q, err = boardsQuery(c, args)
	}
	if err != nil {
		return err
	}
	// Queries that need the file have reported any error reading it.
	file, _ := config.Read(c.String("config"))
	waits, err := longWaits(c, file)
	if err != nil {
		return err
	}
	q.json = c.Bool("json")
	q.opts = termout.Options{
		Color:       isTerminal(w) && os.Getenv("NO_COLOR") == "",
		Limit:       c.Int("limit"),
		MinutesOnly: waits == config.LongWaitsMinutes,
		ShowZone:    showTimezone(c, file),
	}
	q.warnings = c.Root().ErrWriter
	q.log = newLogger(c)

	// Stops that answered rise to the top of their source's completions,
	// once a run, so a mistyped stop is not offered again; their names
	// stay those a search found.
	if source != "" {
		var once sync.Once
		q.answered = func(ids []string) {
			once.Do(func() {
				rememberStops(c, source, bare(ids))
			})
		}
	}
	if watching {
		t := time.NewTicker(c.Duration("interval"))
		defer t.Stop()
		return watch(ctx, w, clock(), t.C, q.show)
	}
	out, err := q.show(ctx, clock())
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, out)
	return err
}

// longWaits is the flag or its variable, else the configuration's setting.
func longWaits(c *cli.Command, file *config.File) (config.LongWaits, error) {
	// An empty variable, as Compose passes for an unset one, counts as set.
	if v := c.String("long-waits"); c.IsSet("long-waits") && v != "" {
		return config.LongWaits(v), nil
	}
	return file.LongWaits()
}

// showTimezone is the flag or its variable, else the configuration's setting.
func showTimezone(c *cli.Command, file *config.File) bool {
	if c.IsSet("show-timezone") {
		return c.Bool("show-timezone")
	}
	return file.ShowTimezone()
}

// nonEmptyEnv is an environment variable that counts as unset when empty, as
// Compose passes an unset one. urfave/cli would read it as false, which
// would replace the configuration's setting.
type nonEmptyEnv struct {
	cli.ValueSource
	cli.EnvValueSource // names the variable in the help
}

func newNonEmptyEnv(key string) nonEmptyEnv {
	src := cli.EnvVar(key)
	named, _ := src.(cli.EnvValueSource)
	return nonEmptyEnv{src, named}
}

func (e nonEmptyEnv) Lookup() (string, bool) {
	v, _ := e.ValueSource.Lookup()
	return v, v != ""
}

// feedQuery queries stops in the feeds named by --static and --realtime,
// either of which may be left out.
func feedQuery(c *cli.Command, stops []string) (query, error) {
	if len(stops) == 0 {
		return query{}, newUsageError(c, "give one or more stop IDs after --static or --realtime")
	}
	settings := map[string]any{}
	if rt := c.StringSlice("realtime"); len(rt) > 0 {
		settings["realtime_urls"] = toAny(rt)
	}
	if s := c.String("static"); s != "" {
		settings["static_url"] = s
	}
	p, err := providers.Open("gtfsrt", settings, providerOptions(c)...)
	if err != nil {
		return query{}, err
	}
	return adHocQuery(c, "gtfsrt", p, stops), nil
}

// sourceQuery queries stops of a source named on the command line.
func sourceQuery(ctx context.Context, c *cli.Command, source string, stops []string) (query, error) {
	p, err := openSource(ctx, c, source)
	if err != nil {
		return query{}, err
	}
	return adHocQuery(c, source, p, stops), nil
}

func adHocQuery(c *cli.Command, source string, p transit.Provider, stops []string) query {
	f := flagFilter(c, transit.Filter{})
	b := fetch.Board{Sources: []string{source}, Window: c.Duration("window")}
	for _, stop := range dedupe(stops) {
		b.Stops = append(b.Stops, scheduler.Source{Name: source + ":" + stop, Provider: p, StopID: stop, Filter: f})
	}
	return query{boards: []fetch.Board{b}, perRow: []int{c.Int("per-row")}}
}

// boardsQuery queries the boards in the configuration: all of them, or the
// one named.
func boardsQuery(c *cli.Command, args []string) (query, error) {
	path := c.String("config")
	cfg, missing, err := loadWithoutKeys(c)
	var noConfig *noConfigError
	switch {
	case errors.As(err, &noConfig):
		if len(args) == 1 {
			return query{}, oneArgumentError(c, path, args[0])
		}
		return query{}, newUsageError(c, "no saved boards (%s does not exist); %s, or save boards with `urbanist-timetable config add`", path, departuresUsage)
	case err != nil:
		return query{}, err
	}
	boards := cfg.Boards
	if len(args) == 1 {
		boards = filterBoards(boards, args[0])
		if len(boards) == 0 {
			return query{}, oneArgumentError(c, path, args[0])
		}
	}
	if len(boards) == 0 {
		return query{}, newUsageError(c, "no saved boards in %s; %s, or save boards with `urbanist-timetable config add`", path, departuresUsage)
	}

	provs, err := openWithoutKeys(c, blocksFor(cfg, boards), missing)
	if err != nil {
		return query{}, err
	}
	q := query{list: true}
	for _, b := range boards {
		sb, err := app.SchedulerBoard(cfg, b, provs)
		if err != nil {
			return query{}, err
		}
		perRow := sb.PerRow
		if c.IsSet("per-row") {
			perRow = c.Int("per-row")
		}
		q.boards, q.perRow = append(q.boards, savedBoard(c, b, sb)), append(q.perRow, perRow)
	}
	return q, nil
}

// openWithoutKeys opens blocks. One whose keys are missing gives its schedule,
// or fails only the boards that read it.
func openWithoutKeys(c *cli.Command, blocks map[string]map[string]any, missing map[string][]string) (map[string]transit.Provider, error) {
	o := newOpener(c, nil)
	keyless := map[string]transit.Provider{}
	for _, name := range slices.Sorted(maps.Keys(blocks)) {
		vars := missing[name]
		if len(vars) == 0 {
			continue
		}
		p, hasSchedule, err := o.OpenWithoutKeys(name, blocks[name], vars)
		if err != nil {
			return nil, err
		}
		if hasSchedule {
			noteScheduleOnly(c.Root().ErrWriter, name, vars)
		}
		keyless[name] = p
		delete(blocks, name)
	}
	provs, err := o.OpenBlocks(blocks)
	if err != nil {
		return nil, err
	}
	maps.Copy(provs, keyless)
	return provs, nil
}

func noteScheduleOnly(w io.Writer, system string, vars []string) {
	fmt.Fprintf(w, "note: %s is from the schedule only, without live times: set %s in the environment\n", termout.Clean(system), strings.Join(vars, " and "))
}

// blocksFor is the provider blocks that boards read, so a query does not
// build the others.
func blocksFor(cfg *config.Config, boards []config.Board) map[string]map[string]any {
	used := map[string]map[string]any{}
	for _, b := range boards {
		for _, s := range b.Stops {
			used[s.System] = cfg.Providers[s.System]
			if fb := s.Fallback; fb != nil {
				used[fb.System] = cfg.Providers[fb.System]
			}
		}
	}
	return used
}

// savedBoard is what to fetch for b, built as sb, with the flags that were
// given in place of its settings.
func savedBoard(c *cli.Command, b config.Board, sb scheduler.Board) fetch.Board {
	fb := fetch.Board{Name: sb.Name, Stops: sb.Sources, Window: sb.Window, FallbackBlocks: map[string]string{}}
	if c.IsSet("window") {
		fb.Window = c.Duration("window")
	}
	for i, s := range b.Stops {
		fb.Sources = append(fb.Sources, s.System)
		src := &fb.Stops[i]
		src.Filter = flagFilter(c, src.Filter)
		if src.Fallback != nil {
			src.Fallback.Filter = flagFilter(c, src.Fallback.Filter)
			fb.FallbackBlocks[src.Fallback.Name] = s.Fallback.System
		}
	}
	return fb
}

// oneArgumentError explains a single argument that names no board.
func oneArgumentError(c *cli.Command, path, arg string) error {
	if slices.Contains(sourceNames(path), arg) {
		return newUsageError(c, "give one or more stop IDs after %s; find them with `urbanist-timetable stops %s <words>`", arg, arg)
	}
	file, _ := config.Read(path)
	return newUsageError(c, "no board named %q in %s%s; %s", arg, path, didYouMean(arg, file.BoardNames()), departuresUsage)
}

// flagFilter is f with the filter flags that were given in place of its
// settings.
func flagFilter(c *cli.Command, f transit.Filter) transit.Filter {
	if c.IsSet("lines") {
		f.Lines = given(c, "lines")
	}
	if c.IsSet("headsigns") {
		f.Headsigns = given(c, "headsigns")
	}
	if c.IsSet("directions") {
		f.Directions = given(c, "directions")
	}
	if c.IsSet("min-lead") {
		f.MinLead = c.Duration("min-lead")
	}
	if c.IsSet("canceled") {
		f.KeepCanceled = c.Bool("canceled")
	}
	return f
}

// given is a list flag's items without empty ones, which match nothing: an
// unset shell variable gives one.
func given(c *cli.Command, flag string) []string {
	return slices.DeleteFunc(slices.Clone(c.StringSlice(flag)), func(s string) bool { return strings.TrimSpace(s) == "" })
}

// query is what one run of `departures` shows: stops from the command line,
// or boards from the configuration.
type query struct {
	boards []fetch.Board
	// perRow caps departures per row, for each board.
	perRow []int
	// list is set for boards from the configuration, which print as a JSON
	// array even when there is one.
	list     bool
	json     bool
	opts     termout.Options
	warnings io.Writer
	log      *slog.Logger
	// answered, when set, is called with the IDs of a board's stops that
	// answered.
	answered func(stopIDs []string)
}

// show fetches every board and renders the result. It fails only when
// everything fails; otherwise problems are warnings.
func (q query) show(ctx context.Context, now time.Time) (string, error) {
	var (
		out    bytes.Buffer
		boards []termout.Board
		failed []error
	)
	results := fetch.All(ctx, now, q.log, q.boards)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for i, r := range results {
		name := q.boards[i].Name
		for _, err := range r.Warnings {
			if len(q.boards) > 1 {
				err = inContext("board "+name, err)
			}
			warn(q.warnings, err)
		}
		if r.Hidden != nil && !q.json {
			noteHidden(q.warnings, name, r.Hidden)
		}
		if q.answered != nil && len(r.Answered) > 0 {
			q.answered(r.Answered)
		}
		switch {
		case r.Err != nil && len(q.boards) > 1:
			failed = append(failed, inContext("board "+name, r.Err))
			continue
		case r.UnknownStops && name == "":
			return "", unknownStops(ctx, q.boards[i], r.Err)
		case r.Err != nil:
			return "", r.Err
		}
		boards = append(boards, r.Board)
		if !q.json {
			if len(boards) > 1 {
				out.WriteByte('\n')
			}
			opts := q.opts
			opts.PerRow = q.perRow[i]
			if err := termout.Text(&out, r.Board, opts); err != nil {
				return "", err
			}
		}
	}
	if len(boards) == 0 {
		return "", errors.Join(failed...)
	}
	for _, err := range failed {
		warn(q.warnings, err)
	}
	var err error
	switch {
	case q.json && q.list:
		err = termout.JSONList(&out, boards)
	case q.json:
		err = termout.JSON(&out, boards[0])
	}
	return out.String(), err
}

// unknownStops is the error for stops on the command line that the source
// does not know.
func unknownStops(ctx context.Context, b fetch.Board, err error) error {
	stops := make([]string, len(b.Stops))
	for i, s := range b.Stops {
		stops[i] = s.StopID
	}
	e := &unknownStopsError{source: strings.Join(b.Sources, ", "), stops: stops, err: err}
	if len(stops) == 1 {
		e.lookUp(ctx, b.Stops[0].Provider)
	}
	return e
}

// noteHidden says that the filters hid every departure, and which lines and
// directions the stops serve, so the filters can be fixed.
func noteHidden(w io.Writer, board string, h *fetch.Hidden) {
	prefix := "note: "
	if board != "" {
		prefix += "board " + board + ": "
	}
	fmt.Fprintf(w, "%sthe filters hid %d departures; lines here: %s", prefix, h.Count, strings.Join(h.Lines, ", "))
	switch {
	case h.ByDirection && len(h.Directions) > 0:
		ways := make([]string, len(h.Directions))
		for i, d := range h.Directions {
			ways[i] = termout.Clean(d.Name)
			if len(d.Headsigns) > 0 {
				ways[i] += " = " + someOf(d.Headsigns)
			}
		}
		fmt.Fprintf(w, "; directions here: %s", strings.Join(ways, "; "))
	case h.ByDirection:
		fmt.Fprint(w, "; this source names no directions, so use the stop ID of one platform: `stops` lists them for a station's ID")
	}
	if len(h.Headsigns) > 0 {
		fmt.Fprintf(w, "; final stops here: %s", someOf(h.Headsigns))
	}
	fmt.Fprintln(w)
}

// maxNamed caps the destinations a note lists.
const maxNamed = 6

func someOf(names []string) string {
	s := termout.Clean(strings.Join(names[:min(len(names), maxNamed)], ", "))
	if more := len(names) - maxNamed; more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

// warn prints err as one warning line.
func warn(w io.Writer, err error) {
	fmt.Fprintf(w, "warning: %s\n", oneLine(err))
}

// watch draws show's output at start and on every tick until ctx is done.
// After a failed refresh it keeps the last good output and says how old it
// is.
func watch(ctx context.Context, w io.Writer, start time.Time, tick <-chan time.Time, show func(context.Context, time.Time) (string, error)) error {
	var last string
	var lastAt time.Time
	draw := func(now time.Time) {
		out, err := show(ctx, now)
		switch {
		case err == nil:
			last, lastAt = out, now
			fmt.Fprint(w, clearScreen+out)
		case ctx.Err() != nil:
		case last != "":
			fmt.Fprintf(w, "%s%slast updated %s ago: %s\n", clearScreen, last, now.Sub(lastAt).Round(time.Second), oneLine(err))
		default:
			fmt.Fprintf(w, "%serror: %s\n", clearScreen, oneLine(err))
		}
	}
	draw(start)
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-tick:
			draw(now)
		}
	}
}

// isTerminal reports whether f, a reader or writer, is a terminal, so
// color, redrawing and prompts make sense there.
func isTerminal(f any) bool {
	file, ok := f.(*os.File)
	if !ok {
		return false
	}
	fi, err := file.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func dedupe(stops []string) []string {
	var out []string
	for _, s := range stops {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

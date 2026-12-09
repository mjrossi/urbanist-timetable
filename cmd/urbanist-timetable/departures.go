package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/providers"
)

// clock is the command's time source; tests replace it.
var clock = time.Now

// clearScreen moves the cursor home and clears the terminal.
const clearScreen = "\x1b[H\x1b[2J"

const departuresUsage = "give a source and one or more stop IDs, such as `departures mta-subway 127N`"

func departuresCommand() *cli.Command {
	return &cli.Command{
		Name:      "departures",
		Usage:     "print the next departures at one or more stops",
		ArgsUsage: "[<board> | <source> <stop>...]",
		Description: "Without arguments, prints every [[boards]] entry in the config; with one, that\n" +
			"board. Otherwise <source> is a system ID from `agencies search` or a\n" +
			"[providers.NAME] block in the config.\n" +
			"With --static or --realtime there is no source. Flags replace a board's\n" +
			"settings, including those of stops' fallbacks. Times marked * are\n" +
			"timetabled, without a live prediction. The --json shape may change\n" +
			"before 1.0.\n\n" +
			"   urbanist-timetable departures\n" +
			"   urbanist-timetable departures mta-subway 127N\n" +
			"   urbanist-timetable departures mta-subway 127N --lines 1,2,3 --watch\n" +
			"   urbanist-timetable departures --static URL.zip --realtime URL.pb STOP_ID\n" +
			"   urbanist-timetable departures --static URL.zip STOP_ID",
		ShellComplete: completeDepartures,
		Flags: []cli.Flag{
			&cli.StringSliceFlag{Name: "lines", Usage: "only these lines (IDs or short names)"},
			&cli.StringSliceFlag{Name: "headsigns", Usage: "only destinations containing one of these"},
			&cli.StringSliceFlag{Name: "directions", Usage: "only these directions, as the provider names them, such as Westbound"},
			&cli.DurationFlag{Name: "min-lead", Usage: "leave out departures sooner than this, such as the walk to the stop"},
			&cli.BoolFlag{Name: "canceled", Usage: "include canceled departures, marked x"},
			&cli.DurationFlag{Name: "window", Value: config.DefaultWindow, Usage: "how far ahead to look"},
			&cli.IntFlag{Name: "per-row", Value: config.DefaultPerRow, Usage: "departures per row; 0 for all"},
			&cli.IntFlag{Name: "limit", Usage: "rows to show; 0 for all"},
			&cli.BoolFlag{Name: "json", Usage: "print JSON instead of text"},
			&cli.BoolFlag{Name: "watch", Usage: "redraw every --interval until stopped"},
			&cli.DurationFlag{Name: "interval", Value: 30 * time.Second, Usage: "time between redraws with --watch"},
			&cli.StringSliceFlag{Name: "realtime", Usage: "a GTFS-Realtime TripUpdates URL, instead of a source"},
			&cli.StringFlag{Name: "static", Usage: "a GTFS schedule zip, alone or with --realtime, instead of a source"},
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
	q.json = c.Bool("json")
	q.opts = termout.Options{Color: isTerminal(w) && os.Getenv("NO_COLOR") == "", Limit: c.Int("limit")}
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
	path, err := queryConfig(c)
	if err != nil {
		return query{}, err
	}
	p, err := openSource(ctx, path, source, newDirectory(c), providerOptions(c)...)
	if err != nil {
		return query{}, err
	}
	return adHocQuery(c, source, p, stops), nil
}

func adHocQuery(c *cli.Command, source string, p transit.Provider, stops []string) query {
	f := flagFilter(c, transit.Filter{})
	bq := boardQuery{sources: []string{source}, window: c.Duration("window"), perRow: c.Int("per-row")}
	for _, stop := range dedupe(stops) {
		bq.stops = append(bq.stops, scheduler.Source{Name: source + ":" + stop, Provider: p, StopID: stop, Filter: f})
	}
	return query{boards: []boardQuery{bq}}
}

// boardsQuery queries the boards in the configuration: all of them, or the
// one named.
func boardsQuery(c *cli.Command, args []string) (query, error) {
	path := c.String("config")
	cfg, err := loadConfig(c)
	var noConfig *noConfigError
	switch {
	case errors.As(err, &noConfig):
		if len(args) == 1 {
			return query{}, oneArgumentError(c, path, args[0])
		}
		return query{}, newUsageError(c, "no saved boards (%s does not exist); %s, or save boards with `urbanist-timetable config init`", path, departuresUsage)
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
		return query{}, newUsageError(c, "no saved boards in %s; %s, or save boards with `urbanist-timetable config init`", path, departuresUsage)
	}

	used := map[string]map[string]any{}
	for _, b := range boards {
		for _, s := range b.Stops {
			used[s.Provider] = cfg.Providers[s.Provider]
			if fb := s.Fallback; fb != nil {
				used[fb.Provider] = cfg.Providers[fb.Provider]
			}
		}
	}
	provs, err := buildProviders(used, providerOptions(c)...)
	if err != nil {
		return query{}, err
	}

	var q query
	for _, b := range boards {
		sb, err := boardFor(cfg, b, provs)
		if err != nil {
			return query{}, err
		}
		bq := boardQuery{name: sb.Name, stops: sb.Sources, window: sb.Window, perRow: sb.PerRow}
		if c.IsSet("window") {
			bq.window = c.Duration("window")
		}
		if c.IsSet("per-row") {
			bq.perRow = c.Int("per-row")
		}
		var blocks []string
		for i, s := range b.Stops {
			bq.stops[i].Filter = flagFilter(c, bq.stops[i].Filter)
			if fb := bq.stops[i].Fallback; fb != nil {
				fb.Filter = flagFilter(c, fb.Filter)
				if bq.fallbackBlocks == nil {
					bq.fallbackBlocks = map[string]string{}
				}
				bq.fallbackBlocks[fb.Name] = s.Fallback.Provider
			}
			blocks = append(blocks, s.Provider)
		}
		bq.sources = dedupe(blocks)
		q.boards = append(q.boards, bq)
	}
	q.list = true
	return q, nil
}

// oneArgumentError explains a single argument that names no board.
func oneArgumentError(c *cli.Command, path, arg string) error {
	if slices.Contains(sourceNames(path, false), arg) {
		return newUsageError(c, "give one or more stop IDs after %s; find them with `urbanist-timetable stops search %s <words>`", arg, arg)
	}
	boards, _ := config.Names(path)
	return newUsageError(c, "no board named %q in %s%s; %s", arg, path, didYouMean(arg, boards), departuresUsage)
}

// flagFilter is f with the filter flags that were given in place of its
// settings.
func flagFilter(c *cli.Command, f transit.Filter) transit.Filter {
	if c.IsSet("lines") {
		f.Lines = c.StringSlice("lines")
	}
	if c.IsSet("headsigns") {
		f.Headsigns = c.StringSlice("headsigns")
	}
	if c.IsSet("directions") {
		f.Directions = c.StringSlice("directions")
	}
	if c.IsSet("min-lead") {
		f.MinLead = c.Duration("min-lead")
	}
	if c.IsSet("canceled") {
		f.KeepCanceled = c.Bool("canceled")
	}
	return f
}

// query is what one run of `departures` shows: stops from the command line,
// or boards from the configuration.
type query struct {
	boards []boardQuery
	// list is set for boards from the configuration, which print as a JSON
	// array even when there is one.
	list     bool
	json     bool
	opts     termout.Options
	warnings io.Writer
	log      *slog.Logger
	// answered, when set, is called with the IDs of a board's stops that
	// answered, from the goroutine fetching that board.
	answered func(stopIDs []string)
}

// boardQuery is one block of output.
type boardQuery struct {
	// name is the configured board, or empty for stops on the command line.
	name string
	// sources names the provider blocks, systems or types queried.
	sources []string
	// fallbackBlocks names the provider block of each fallback, by the
	// fallback's Name.
	fallbackBlocks map[string]string
	stops          []scheduler.Source
	window         time.Duration
	perRow         int
}

// show fetches every board and renders the result. It fails only when
// everything fails; otherwise problems are warnings.
func (q query) show(ctx context.Context, now time.Time) (string, error) {
	var (
		out    bytes.Buffer
		boards []termout.Board
		failed []error
	)
	results := q.fetchAll(ctx, now)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for i, bq := range q.boards {
		b, err := results[i].board, results[i].err
		_, _ = results[i].warnings.WriteTo(q.warnings)
		switch {
		case err != nil && len(q.boards) == 1:
			return "", err
		case err != nil:
			err = fmt.Errorf("board %s: %w", bq.name, err)
			failed = append(failed, err)
			continue
		}
		boards = append(boards, b)
		if !q.json {
			if len(boards) > 1 {
				out.WriteByte('\n')
			}
			opts := q.opts
			opts.PerRow = bq.perRow
			if err := termout.Text(&out, b, opts); err != nil {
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

// fetchedBoard is one board's result, with the warnings it printed.
type fetchedBoard struct {
	board    termout.Board
	err      error
	warnings bytes.Buffer
}

// fetchAll fetches every board at the same time. Each board warns into its
// own buffer, so warnings print in board order.
func (q query) fetchAll(ctx context.Context, now time.Time) []fetchedBoard {
	results := make([]fetchedBoard, len(q.boards))
	var wg sync.WaitGroup
	for i := range q.boards {
		wg.Go(func() {
			r := &results[i]
			one := q
			one.warnings = &r.warnings
			r.board, r.err = one.fetch(ctx, now, q.boards[i])
		})
	}
	wg.Wait()
	return results
}

// fetch fetches one board's stops. It fails only when every stop fails.
func (q query) fetch(ctx context.Context, now time.Time, bq boardQuery) (termout.Board, error) {
	b := termout.Board{Name: bq.name, At: now, Window: bq.window}
	sources := slices.Clone(bq.sources)
	var (
		failed   []error
		unknown  int
		hidden   int
		narrowed bool
		seen     []transit.Departure
		answered []string
	)
	results := make([]stopResult, len(bq.stops))
	// shown is the source that answered for each stop, for the title; a
	// stop that failed keeps only its ID.
	shown := make([]scheduler.Source, len(bq.stops))
	var wg sync.WaitGroup
	for i, s := range bq.stops {
		wg.Go(func() { results[i] = q.fetchStop(ctx, now, bq, s) })
	}
	wg.Wait()
	for i, s := range bq.stops {
		deps, err := results[i].deps, results[i].err
		shown[i] = scheduler.Source{StopID: s.StopID}
		if perr := results[i].primaryErr; perr != nil {
			warn(q.warnings, fmt.Errorf("stop %s: %w; showing %s", s.StopID, perr, results[i].used.Name))
			b.Fallbacks = append(b.Fallbacks, results[i].used.Name)
			b.Problems = append(b.Problems, perr)
			if block, ok := bq.fallbackBlocks[results[i].used.Name]; ok {
				sources = append(sources, block)
			}
			s = results[i].used
		}
		var partial *transit.PartialError
		switch {
		case errors.As(err, &partial):
			b.Partial = true
			b.Problems = append(b.Problems, err)
			warn(q.warnings, fmt.Errorf("stop %s: %w", s.StopID, err))
		case err != nil:
			if errors.Is(err, transit.ErrUnknownStop) {
				unknown++
			}
			failed = append(failed, fmt.Errorf("stop %s: %w", s.StopID, err))
			continue
		}
		shown[i] = s
		answered = append(answered, bq.stops[i].StopID)
		kept := s.Filter.Apply(now, deps)
		hidden += len(deps) - len(kept)
		narrowed = narrowed || s.Filter.Narrows()
		seen = append(seen, deps...)
		b.Departures = append(b.Departures, kept...)
	}
	b.Source = strings.Join(dedupe(sources), ", ")
	if len(failed) == len(bq.stops) {
		err := errors.Join(failed...)
		if unknown == len(bq.stops) && bq.name == "" {
			return b, bq.unknownStops(err)
		}
		return b, err
	}
	if q.answered != nil {
		q.answered(answered)
	}
	for _, err := range failed {
		b.Partial = true
		b.Problems = append(b.Problems, err)
		warn(q.warnings, err)
	}
	b.Title = title(ctx, now, bq.name, shown)
	if len(b.Departures) == 0 {
		b.Next = q.next(ctx, now, bq, shown)
	}
	if len(b.Departures) == 0 && hidden > 0 && narrowed && !q.json {
		bq.noteHidden(q.warnings, hidden, seen)
	}
	return b, nil
}

// unknownStops is the error for stops on the command line that the source
// does not know.
func (bq boardQuery) unknownStops(err error) error {
	stops := make([]string, len(bq.stops))
	for i, s := range bq.stops {
		stops[i] = s.StopID
	}
	return &unknownStopsError{source: strings.Join(bq.sources, ", "), stops: stops, err: err}
}

// noteHidden says that the filters hid every departure, and which lines
// the stops serve, so the filters can be fixed.
func (bq boardQuery) noteHidden(w io.Writer, hidden int, seen []transit.Departure) {
	prefix := "note: "
	if bq.name != "" {
		prefix += "board " + bq.name + ": "
	}
	fmt.Fprintf(w, "%sthe filters hid %d departures; lines here: %s\n", prefix, hidden, strings.Join(lineNames(seen), ", "))
}

// next returns the soonest departure past the window at the stops that
// answered, or zero if none is known. A failed look-ahead only loses the
// hint, so it is logged, not shown.
func (q query) next(ctx context.Context, now time.Time, bq boardQuery, stops []scheduler.Source) time.Time {
	found := make([]time.Time, len(stops))
	var wg sync.WaitGroup
	for i, s := range stops {
		if s.Provider == nil {
			continue
		}
		wg.Go(func() {
			d, ok, err := transit.Next(ctx, s.Provider, s.StopID, now, s.Filter)
			q.log.DebugContext(ctx, "looked ahead", slog.String("board", bq.name), slog.String("stop", s.Name), slog.Bool("found", ok), slog.Any("err", err))
			if ok {
				found[i] = d.Time()
			}
		})
	}
	wg.Wait()
	var next time.Time
	for _, t := range found {
		if !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	return next
}

// stopResult is what one stop answered.
type stopResult struct {
	deps []transit.Departure
	err  error
	// used is the fallback when it stood in for the stop, otherwise the
	// stop itself.
	used scheduler.Source
	// primaryErr is the stop's own failure when its fallback stood in.
	primaryErr error
}

// fetchStop fetches s, and its fallback when s fails outright. A partial
// result from s is kept: it is still the stop's own data.
func (q query) fetchStop(ctx context.Context, now time.Time, bq boardQuery, s scheduler.Source) stopResult {
	deps, err := q.fetchSource(ctx, now, bq, s, "fetched stop")
	var partial *transit.PartialError
	if err == nil || errors.As(err, &partial) || s.Fallback == nil || ctx.Err() != nil {
		return stopResult{deps: deps, err: err, used: s}
	}
	fb := *s.Fallback
	fdeps, ferr := q.fetchSource(ctx, now, bq, fb, "fetched fallback")
	if ferr != nil && !errors.As(ferr, &partial) {
		return stopResult{deps: deps, err: errors.Join(err, fmt.Errorf("fallback %s: %w", fb.Name, ferr)), used: s}
	}
	return stopResult{deps: fdeps, err: ferr, used: fb, primaryErr: err}
}

func (q query) fetchSource(ctx context.Context, now time.Time, bq boardQuery, s scheduler.Source, msg string) ([]transit.Departure, error) {
	start := time.Now()
	deps, err := s.Provider.Departures(ctx, transit.Query{StopID: s.StopID, Now: now, Window: bq.window})
	q.log.DebugContext(ctx, msg, slog.String("board", bq.name), slog.String("stop", s.Name),
		slog.Int("departures", len(deps)), slog.Duration("took", time.Since(start).Round(time.Millisecond)), slog.Any("err", err))
	return deps, err
}

// warn prints err as one warning line.
func warn(w io.Writer, err error) {
	fmt.Fprintf(w, "warning: %s\n", oneLine(err))
}

// title names a board's stops where the provider already holds names, and
// gives IDs otherwise; a name is not worth a search or a metered request.
// A configured board's name comes first.
func title(ctx context.Context, now time.Time, board string, stops []scheduler.Source) string {
	names := make([]string, len(stops))
	for i, s := range stops {
		names[i] = s.StopID
		if namer, ok := s.Provider.(transit.StopNamer); ok {
			if n, ok := namer.StopName(ctx, s.StopID, now); ok {
				names[i] = n
			}
		}
	}
	t := strings.Join(slices.Compact(names), " / ")
	if board != "" {
		t = board + ": " + t
	}
	return t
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
			fmt.Fprintf(w, "%s%slast updated %s ago: %s\n", clearScreen, last, now.Sub(lastAt).Round(time.Second), termout.Clean(err.Error()))
		default:
			fmt.Fprintf(w, "%serror: %s\n", clearScreen, termout.Clean(err.Error()))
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

// lineNames lists the distinct lines of deps, cleaned for a terminal and
// sorted.
func lineNames(deps []transit.Departure) []string {
	var names []string
	for _, d := range deps {
		if n := termout.Clean(cmp.Or(d.Line.ShortName, d.Line.ID)); n != "" {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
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

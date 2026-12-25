package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// maxListed caps the stops a search lists, so a short search does not fill
// the screen.
const maxListed = 20

// errInputEnded is returned when the person stops answering, such as with
// Ctrl-D.
var errInputEnded = errors.New("config: input ended before the answers were complete")

// prompter asks for the answers at a terminal. open builds the chosen
// system's source, find searches for systems and resolve looks one up by
// ID, so tests can give fakes.
type prompter struct {
	in      *bufio.Reader
	out     io.Writer
	open    func(sys directory.System, b directory.Block) (transit.Provider, error)
	find    func(ctx context.Context, words string) (directory.Results, error)
	resolve func(ctx context.Context, id string) (directory.System, directory.Block, error)
	// taken lists the board names already in use.
	taken []string
	// given holds the answers from flags. Its lines when not nil and its
	// board when not empty are not asked; its layout stands unless
	// askLayouts.
	given configedit.Board
	// askLayouts asks for the board's clock layout, which only the clock
	// uses.
	askLayouts bool
}

func (p prompter) ask(ctx context.Context) (configedit.Board, error) {
	sys, block, err := p.askSystem(ctx)
	if err != nil {
		return configedit.Board{}, err
	}
	a := p.given
	a.System, a.Block = sys, block

	var prov transit.Provider
	if missing := missingVars(sys); len(missing) > 0 {
		fmt.Fprintf(p.out, "\n%s needs %s. The file will read them from the environment; set them to search for stops.\n", sys.ID, strings.Join(missing, " and "))
		if sys.KeyInfo != "" {
			fmt.Fprintf(p.out, "Get a key at %s\n", termout.Clean(sys.KeyInfo))
		}
	} else if prov, err = p.open(sys, block); err != nil {
		fmt.Fprintf(p.out, "\nCould not open %s: %s\n", sys.ID, oneLine(err))
	}

	stop, err := p.askStop(ctx, prov)
	if err != nil {
		return configedit.Board{}, err
	}
	a.Stops = []transit.Stop{stop}

	if a.Lines == nil {
		if a.Lines, err = p.askLines(ctx, prov, stop.ID); err != nil {
			return configedit.Board{}, err
		}
	}
	if a.Name == "" {
		if a.Name, err = p.askBoard(ctx, configedit.BoardName(cmp.Or(stop.Name, stop.ID), p.taken)); err != nil {
			return configedit.Board{}, err
		}
	}
	if p.askLayouts {
		if a.Layout, err = p.askLayout(ctx); err != nil {
			return configedit.Board{}, err
		}
	}
	return a, nil
}

func (p prompter) askSystem(ctx context.Context) (directory.System, directory.Block, error) {
	fmt.Fprintln(p.out, "Find your transit system by agency or city, such as \"lisbon\" or \"mta\", or give a system ID.")
	words := ""
	for {
		if words == "" {
			var err error
			if words, err = p.required(ctx, "Agency or city: "); err != nil {
				return directory.System{}, directory.Block{}, err
			}
		}
		sys, block, err := p.resolve(ctx, words)
		switch {
		case err == nil:
			return sys, block, nil
		case ctx.Err() != nil:
			return directory.System{}, directory.Block{}, ctx.Err()
		case directory.IsID(words) && !errors.Is(err, directory.ErrUnknownID):
			// An ID that exists but could not be looked up, such as
			// offline: searching for it as words would hide why.
			fmt.Fprintf(p.out, "Could not use %s: %s\n", words, oneLine(err))
			words = ""
			continue
		}
		fmt.Fprintln(p.out, "Searching…")
		res, err := p.find(ctx, words)
		if ctx.Err() != nil {
			return directory.System{}, directory.Block{}, ctx.Err()
		}
		for _, problem := range res.Problems {
			fmt.Fprintf(p.out, "warning: %s\n", oneLine(problem))
		}
		if err != nil || len(res.Systems) == 0 {
			fmt.Fprintln(p.out, "No systems found; try the city or region, or the country for national railways.")
			if res.NoTransitland {
				fmt.Fprintf(p.out, "Set %s to also search Transitland.\n", directory.TransitlandKeyVar)
			}
			words = ""
			continue
		}
		termout.Table(p.out, systemRows(res.Systems, true))
		if res.More > 0 {
			fmt.Fprintf(p.out, "  … and %d more; search with more words to narrow them.\n", res.More)
		}
		if res.NoTransitland {
			fmt.Fprintf(p.out, "  Set %s to also search Transitland.\n", directory.TransitlandKeyVar)
		}
		if hasUnsure(res.Systems) {
			fmt.Fprintln(p.out, "  "+unsureNote)
		}
		sys, block, words, err = p.pickSystem(ctx, res.Systems)
		if err != nil || sys.ID != "" {
			return sys, block, err
		}
	}
}

// pickSystem asks for a number from systems. It returns the chosen system,
// or else, with no ID, the words to search for next: an answer that is not a
// number, or empty to ask for an agency again.
func (p prompter) pickSystem(ctx context.Context, systems []directory.System) (sys directory.System, block directory.Block, words string, err error) {
	for {
		answer, err := p.line(ctx, fmt.Sprintf("System [1-%d], other words to search, or Enter to start over: ", len(systems)))
		if err != nil {
			return sys, block, "", err
		}
		n, isNumber := number(answer)
		switch {
		case !isNumber:
			return sys, block, answer, nil
		case n < 1 || n > len(systems):
			fmt.Fprintf(p.out, "Give a number from 1 to %d.\n", len(systems))
			continue
		}
		row := systems[n-1]
		found, block, err := p.resolve(ctx, row.ID)
		if ctx.Err() != nil {
			return sys, block, "", ctx.Err()
		}
		if err != nil {
			fmt.Fprintf(p.out, "Could not use %s: %s\n", row.ID, oneLine(err))
			continue
		}
		return found.As(row), block, "", nil
	}
}

// number parses an answer that is a whole number.
func number(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// askStop searches for a stop where prov can search, and otherwise asks for
// its ID.
func (p prompter) askStop(ctx context.Context, prov transit.Provider) (transit.Stop, error) {
	searcher, ok := prov.(transit.StopSearcher)
	if !ok {
		id, err := p.required(ctx, "\nStop ID (from the agency's site or app): ")
		return transit.Stop{ID: id}, err
	}
	for {
		words, err := p.required(ctx, "\nSearch for your stop (name or ID): ")
		if err != nil {
			return transit.Stop{}, err
		}
		stops, err := searcher.SearchStops(ctx, words)
		if ctx.Err() != nil {
			return transit.Stop{}, ctx.Err()
		}
		if err != nil {
			fmt.Fprintf(p.out, "Search failed: %s\n", oneLine(err))
			continue
		}
		if len(stops) == 0 {
			fmt.Fprintln(p.out, "No stops found; try fewer or other words.")
			continue
		}
		shown := stops[:min(len(stops), maxListed)]
		termout.Stops(p.out, shown, true, sharedNameLines(ctx, prov, shown))
		if len(stops) > len(shown) {
			fmt.Fprintf(p.out, "  … and %d more; search with more words to narrow them.\n", len(stops)-len(shown))
		}
		stop, err := p.pickStop(ctx, "Stop [1-%d], or Enter to search again: ", stops, len(shown))
		if err != nil {
			return transit.Stop{}, err
		}
		switch {
		case stop.ID == "":
			continue
		case stop.Station && !strings.EqualFold(stop.ID, words):
			return p.askPlatform(ctx, searcher, prov, stop)
		}
		return stop, nil
	}
}

// askPlatform offers one of station's platforms, which is how many systems
// tell directions apart.
func (p prompter) askPlatform(ctx context.Context, searcher transit.StopSearcher, prov transit.Provider, station transit.Stop) (transit.Stop, error) {
	// A failed search only loses the offer, so its error is ignored.
	stops, _ := searcher.SearchStops(ctx, station.ID)
	if ctx.Err() != nil {
		return transit.Stop{}, ctx.Err()
	}
	if len(stops) < 2 {
		return station, nil
	}
	platforms := stops[1:min(len(stops), maxListed+1)]
	fmt.Fprintln(p.out, "\nIts platforms, for one direction only:")
	termout.Stops(p.out, platforms, true, sharedNameLines(ctx, prov, platforms))
	stop, err := p.pickStop(ctx, "Platform [1-%d], or Enter for the whole station: ", platforms, len(platforms))
	if err != nil || stop.ID == "" {
		return station, err
	}
	return stop, nil
}

// pickStop asks for one of the first shown stops by number, or any of stops
// by ID. Another answer that is no number gives no stop.
func (p prompter) pickStop(ctx context.Context, prompt string, stops []transit.Stop, shown int) (transit.Stop, error) {
	for {
		answer, err := p.line(ctx, fmt.Sprintf(prompt, shown))
		if err != nil {
			return transit.Stop{}, err
		}
		n, isNumber := number(answer)
		if isNumber && n >= 1 && n <= shown {
			return stops[n-1], nil
		}
		if i := slices.IndexFunc(stops, func(s transit.Stop) bool { return s.ID == answer }); i >= 0 {
			return stops[i], nil
		}
		if !isNumber {
			return transit.Stop{}, nil
		}
		fmt.Fprintf(p.out, "Give a number from 1 to %d.\n", shown)
	}
}

// askLines offers to keep some lines, naming the ones the stop has now if
// a fetch finds them.
func (p prompter) askLines(ctx context.Context, prov transit.Provider, stop string) ([]string, error) {
	fmt.Fprintln(p.out)
	var deps []transit.Departure
	if prov != nil {
		// A failed fetch only loses the hint, so its error is ignored.
		deps, _ = prov.Departures(ctx, transit.Query{StopID: stop, Now: clock(), Window: config.DefaultWindow})
		if names := termout.LineNames(deps); len(names) > 0 {
			fmt.Fprintf(p.out, "Lines in the next %d minutes: %s.\n", int(config.DefaultWindow.Minutes()), strings.Join(names, ", "))
		}
	}
	answer, err := p.line(ctx, "Only some lines? Comma-separated, or Enter for all: ")
	if err != nil {
		return nil, err
	}
	var lines []string
	for l := range strings.SplitSeq(answer, ",") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	noteAbsentLines(p.out, lines, deps)
	return lines, nil
}

func (p prompter) askBoard(ctx context.Context, suggested string) (string, error) {
	for {
		answer, err := p.line(ctx, fmt.Sprintf("\nBoard name [%s]: ", suggested))
		if err != nil {
			return "", err
		}
		if answer == "" {
			answer = suggested
		}
		switch {
		case !awtrix.ValidAppName(answer):
			fmt.Fprintln(p.out, "Use 1-32 letters, digits, - or _.")
		case slices.Contains(p.taken, answer):
			fmt.Fprintf(p.out, "A board named %s already exists.\n", answer)
		default:
			return answer, nil
		}
	}
}

func (p prompter) askLayout(ctx context.Context) (render.Layout, error) {
	fmt.Fprintln(p.out, "\nOn the clock, departure shows one line and direction like a platform sign;")
	fmt.Fprintln(p.out, "rows, a line and direction per row, two rows; grid, up to four lines, next time only.")
	for {
		answer, err := p.line(ctx, "Clock layout [departure]: ")
		if err != nil {
			return "", err
		}
		if l, ok := layoutNamed(answer); ok {
			return l, nil
		}
		fmt.Fprintln(p.out, "Give departure, rows or grid.")
	}
}

// line prints prompt and returns the trimmed answer, or ctx's error when it
// is canceled first.
//
// main catches Ctrl-C to cancel ctx, and a blocked read cannot see that, so
// the read runs in a goroutine. On cancel that goroutine is left blocked
// until input arrives or the process exits; no later call starts another,
// because a canceled ctx stays canceled, so it never shares p.in.
func (p prompter) line(ctx context.Context, prompt string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	fmt.Fprint(p.out, prompt)
	type result struct {
		s   string
		err error
	}
	read := make(chan result, 1)
	go func() {
		s, err := p.in.ReadString('\n')
		read <- result{s, err}
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(p.out)
		return "", ctx.Err()
	case r := <-read:
		if r.err != nil && (r.s == "" || !errors.Is(r.err, io.EOF)) {
			fmt.Fprintln(p.out)
			return "", errInputEnded
		}
		return strings.TrimSpace(r.s), nil
	}
}

// required asks until the answer is not empty.
func (p prompter) required(ctx context.Context, prompt string) (string, error) {
	for {
		s, err := p.line(ctx, prompt)
		if err != nil || s != "" {
			return s, err
		}
	}
}

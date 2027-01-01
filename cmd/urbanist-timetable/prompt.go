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

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/display"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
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

// prompter asks for the answers at a terminal. open is App.OpenNew, find
// searches for systems and resolve looks one up by ID, so tests can give fakes.
type prompter struct {
	in      *bufio.Reader
	out     io.Writer
	open    func(sys directory.System, b directory.Block) (p transit.Provider, missing []string, err error)
	find    func(ctx context.Context, words string) (directory.Results, error)
	resolve func(ctx context.Context, id string) (directory.System, directory.Block, error)
	// feeds turns feed addresses into a system.
	feeds func(directory.Feeds) (directory.System, directory.Block, error)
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

	prov, missing, err := p.open(sys, block)
	if err != nil {
		fmt.Fprintf(p.out, "\nCould not open %s: %s\n", display.Clean(sys.ID), oneLine(err))
	}
	if len(missing) > 0 {
		p.noteMissing(sys.ID, missing, prov != nil)
		printKeySource(p.out, sys)
	}

	stop, err := p.askStop(ctx, prov, "")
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
		if isAddress(words) {
			return p.askFeeds(ctx, words)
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
			fmt.Fprintln(p.out, noMatches("No systems found", res.Suggestion, "try the city or region, or the country for national railways."))
			res.Systems = nil
		} else {
			termout.Table(p.out, systemRows(res.Systems, true))
		}
		// Like a system in the list above.
		fmt.Fprintf(p.out, "%3d  I have the feed addresses\n", len(res.Systems)+1)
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

// pickSystem asks for a number from systems, or the one after them to give
// feed addresses. It returns the chosen system,
// or else, with no ID, the words to search for next: an answer that is not a
// number, or empty to ask for an agency again.
func (p prompter) pickSystem(ctx context.Context, systems []directory.System) (sys directory.System, block directory.Block, words string, err error) {
	for {
		answer, err := p.line(ctx, fmt.Sprintf("System [1-%d], other words to search, or Enter to start over: ", len(systems)+1))
		if err != nil {
			return sys, block, "", err
		}
		n, isNumber := number(answer)
		switch {
		case !isNumber:
			return sys, block, answer, nil
		case n < 1 || n > len(systems)+1:
			fmt.Fprintf(p.out, "Give a number from 1 to %d.\n", len(systems)+1)
			continue
		case n == len(systems)+1:
			sys, block, err = p.askFeeds(ctx, "")
			return sys, block, "", err
		}
		row := systems[n-1]
		found, block, err := p.resolve(ctx, row.ID)
		if ctx.Err() != nil {
			return sys, block, "", ctx.Err()
		}
		if err != nil {
			fmt.Fprintf(p.out, "Could not use %s: %s\n", display.Clean(row.ID), oneLine(err))
			continue
		}
		return found.As(row), block, "", nil
	}
}

// noteMissing says which variables a system needs, when only its schedule can
// be used without them or, unless hasSchedule, nothing.
func (p prompter) noteMissing(system string, missing []string, hasSchedule bool) {
	id, vars := display.Clean(system), strings.Join(missing, " and ")
	if hasSchedule {
		fmt.Fprintf(p.out, "\n%s needs %s for live times, read from the environment. Until then, this uses its schedule.\n", id, vars)
	} else {
		fmt.Fprintf(p.out, "\n%s needs %s, read from the environment; set them to search for stops.\n", id, vars)
	}
}

// number parses an answer that is a whole number.
func number(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// askStop searches for a stop where prov can search, and otherwise asks for
// its ID. With orKeep, which ends the question, Enter returns no stop.
func (p prompter) askStop(ctx context.Context, prov transit.Provider, orKeep string) (transit.Stop, error) {
	ask := p.required
	if orKeep != "" {
		ask = p.line
	}
	searcher, ok := prov.(transit.StopSearcher)
	if !ok {
		id, err := ask(ctx, "\nStop ID (from the agency's site or app)"+orKeep+": ")
		return transit.Stop{ID: id}, err
	}
	words := ""
	for {
		if words == "" {
			var err error
			if words, err = ask(ctx, "\nSearch for your stop (name or ID)"+orKeep+": "); err != nil || words == "" {
				return transit.Stop{}, err
			}
		}
		search := words
		words = ""
		stops, err := searcher.SearchStops(ctx, search)
		if ctx.Err() != nil {
			return transit.Stop{}, ctx.Err()
		}
		if err != nil {
			fmt.Fprintf(p.out, "Search failed: %s\n", oneLine(err))
			continue
		}
		if len(stops) == 0 {
			fmt.Fprintln(p.out, noMatches("No stops found", app.SuggestStops(ctx, prov, search), "check the spelling, or try fewer words."))
			continue
		}
		app.RankStops(stops, search)
		shown := stops[:min(len(stops), maxListed)]
		termout.Stops(p.out, shown, true, app.SharedNameLines(ctx, prov, shown, clock()))
		if len(stops) > len(shown) {
			fmt.Fprintf(p.out, "  … and %d more; search with more words to narrow them.\n", len(stops)-len(shown))
		}
		stop, other, err := p.pickStop(ctx, "Stop [1-%d], other words to search, or Enter to start over: ", stops, len(shown))
		switch {
		case err != nil:
			return transit.Stop{}, err
		case stop.ID == "":
			words = other
		case stop.Station && !strings.EqualFold(stop.ID, search):
			return p.askPlatform(ctx, searcher, prov, stop)
		default:
			return stop, nil
		}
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
	platforms := stops[1:]
	shown := platforms[:min(len(platforms), maxListed)]
	fmt.Fprintln(p.out, "\nIts platforms, often one per direction:")
	termout.Stops(p.out, shown, true, app.SharedNameLines(ctx, prov, shown, clock()))
	if len(platforms) > len(shown) {
		fmt.Fprintf(p.out, "  … and %d more, which you can give by ID.\n", len(platforms)-len(shown))
	}
	for {
		stop, other, err := p.pickStop(ctx, "Platform [1-%d], or Enter for the whole station: ", platforms, len(shown))
		switch {
		case err != nil:
			return transit.Stop{}, err
		case stop.ID != "":
			return stop, nil
		case other == "":
			return station, nil
		}
		fmt.Fprintf(p.out, "Give a number from 1 to %d, or a platform's ID.\n", len(shown))
	}
}

// pickStop asks for one of the first shown stops by number, or any of stops
// by ID. An answer that is neither comes back as other, empty for Enter.
func (p prompter) pickStop(ctx context.Context, prompt string, stops []transit.Stop, shown int) (stop transit.Stop, other string, err error) {
	for {
		answer, err := p.line(ctx, fmt.Sprintf(prompt, shown))
		if err != nil {
			return transit.Stop{}, "", err
		}
		n, isNumber := number(answer)
		if isNumber && n >= 1 && n <= shown {
			return stops[n-1], "", nil
		}
		if i := slices.IndexFunc(stops, func(s transit.Stop) bool { return strings.EqualFold(s.ID, answer) }); i >= 0 {
			return stops[i], "", nil
		}
		if !isNumber {
			return transit.Stop{}, answer, nil
		}
		fmt.Fprintf(p.out, "Give a number from 1 to %d.\n", shown)
	}
}

// askLines offers to keep some lines, naming the ones the stop has now if
// a fetch finds them.
func (p prompter) askLines(ctx context.Context, prov transit.Provider, stop string) ([]string, error) {
	fmt.Fprintln(p.out)
	deps := p.nameLines(ctx, prov, stop)
	prompt := "Only some lines? Comma-separated, or Enter for all: "
	var kept []string
	for {
		answer, err := p.line(ctx, prompt)
		if err != nil || answer == "" {
			return nil, err
		}
		if strings.EqualFold(answer, "keep") && len(kept) > 0 {
			return kept, nil
		}
		var lines []string
		for l := range strings.SplitSeq(answer, ",") {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		absent := fetch.AbsentLines(lines, deps)
		if len(absent) == 0 {
			return lines, nil
		}
		noteAbsentLines(p.out, absent, deps)
		kept = lines
		prompt = "Lines again, \"keep\" for " + strings.Join(lines, ", ") + " anyway, or Enter for all: "
	}
}

// nameLines names the lines that a stop has now, if prov is not nil and can
// tell, and returns their departures.
func (p prompter) nameLines(ctx context.Context, prov transit.Provider, stop string) []transit.Departure {
	if prov == nil {
		return nil
	}
	// A failed fetch only loses the hint, so its error is ignored.
	deps, _ := prov.Departures(ctx, transit.Query{StopID: stop, Now: clock(), Window: config.DefaultWindow})
	if names := display.LineNames(deps); len(names) > 0 {
		fmt.Fprintf(p.out, "Lines in the next %d minutes: %s.\n", int(config.DefaultWindow.Minutes()), strings.Join(names, ", "))
	}
	return deps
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

// confirm asks a yes-or-no question; anything but yes is no.
func (p prompter) confirm(ctx context.Context, question string) (bool, error) {
	s, err := p.line(ctx, question+" [y/N] ")
	s = strings.ToLower(s)
	return s == "y" || s == "yes", err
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

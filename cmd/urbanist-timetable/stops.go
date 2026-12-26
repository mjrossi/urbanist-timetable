package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/fold"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func stopsCommand() *cli.Command {
	return &cli.Command{
		Name:      "stops",
		Usage:     "find a stop's ID by its name",
		ArgsUsage: "<system> <words...>",
		Description: "<system> is an ID from `agencies` or `systems`, or a [providers.NAME] block\n" +
			"in the config. Prints stop IDs for `departures`. A station's ID covers all\n" +
			"its platforms; search for that ID to list them, for one direction.\n\n" +
			"   urbanist-timetable stops mta-subway times square\n" +
			"   urbanist-timetable stops mta-subway 127\n" +
			"   urbanist-timetable stops bart embarcadero",
		Flags:         []cli.Flag{&cli.BoolFlag{Name: "json", Usage: "print JSON instead of text"}},
		ShellComplete: completeFirst(completeSources(false)),
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() < 2 {
				return newUsageError(c, "give a system and words to search for, such as `stops mta-subway times sq`")
			}
			name := c.Args().First()
			search := strings.Join(c.Args().Tail(), " ")
			p, err := openSource(ctx, c, name)
			if err != nil {
				return err
			}
			searcher, ok := p.(transit.StopSearcher)
			if !ok {
				return fmt.Errorf("provider %q cannot search stops", name)
			}
			stops, err := searcher.SearchStops(ctx, search)
			if err != nil {
				return err
			}
			rankStops(stops, search)
			rememberStops(c, name, stopEntries(stops))
			return writeStops(ctx, c, name, search, searcher, p, stops)
		},
	}
}

// rankStops puts the stops that search names first, then those whose names
// start with it, those that have its words, and those found in another way,
// such as by a station's address.
func rankStops(stops []transit.Stop, search string) {
	words := fold.String(strings.TrimSpace(search))
	rank := func(s transit.Stop) int {
		name := fold.String(s.Name)
		switch {
		case name == words || strings.EqualFold(s.ID, words):
			return 0
		case strings.HasPrefix(name, words):
			return 1
		case transit.MatchesSearch(s.Name, search):
			return 2
		}
		return 3
	}
	slices.SortStableFunc(stops, func(a, b transit.Stop) int { return rank(a) - rank(b) })
}

// writeStops prints search results, and at a terminal the command that
// uses them.
func writeStops(ctx context.Context, c *cli.Command, source, search string, searcher transit.StopSearcher, p transit.Provider, stops []transit.Stop) error {
	w := c.Root().Writer
	if c.Bool("json") {
		return termout.StopsJSON(w, stops)
	}
	if len(stops) == 0 {
		fmt.Fprintln(w, noMatches("no stops found", suggestStops(ctx, searcher, search), "check the spelling, or try fewer words, or only the start of one"))
		return nil
	}
	termout.Stops(w, stops, false, sharedNameLines(ctx, p, stops))
	if isTerminal(w) {
		writeNextSteps(c.Root().ErrWriter, source, search, stops)
	}
	return nil
}

// writeNextSteps prints the commands that use stops, found by search.
func writeNextSteps(w io.Writer, source, search string, stops []transit.Stop) {
	fmt.Fprintf(w, "\nnext: urbanist-timetable departures %s <ID>\n", source)
	if i := slices.IndexFunc(stops, func(s transit.Stop) bool { return s.Station }); i >= 0 && !strings.EqualFold(stops[i].ID, search) {
		fmt.Fprintf(w, "for one direction: urbanist-timetable stops %s %s lists that station's platforms, often one each way\n", source, termout.Clean(stops[i].ID))
	}
}

// maxLinedStops caps the stops sharedNameLines asks about: each can cost
// a request against a quota.
const maxLinedStops = 10

// sharedNameLines asks p which lines serve the stops whose names repeat,
// such as one stop per side of a street, and where they go from each, so
// they can be told apart. It gives nothing when p cannot tell, or the
// names are all different; a failure only loses the hint.
func sharedNameLines(ctx context.Context, p transit.Provider, stops []transit.Stop) map[string][]transit.StopLine {
	liner, ok := p.(transit.StopLiner)
	if !ok {
		return nil
	}
	count := map[string]int{}
	for _, s := range stops {
		count[fold.String(s.Name)]++
	}
	var ids []string
	for _, s := range stops {
		if count[fold.String(s.Name)] > 1 && len(ids) < maxLinedStops {
			ids = append(ids, s.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	lines, _ := liner.StopLines(ctx, ids, clock())
	return lines
}

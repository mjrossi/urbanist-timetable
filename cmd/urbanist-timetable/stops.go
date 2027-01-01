package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/display"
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
			app.RankStops(stops, search)
			rememberStops(c, name, stopEntries(stops))
			return writeStops(ctx, c, name, search, p, stops)
		},
	}
}

// writeStops prints search results, and at a terminal the command that
// uses them.
func writeStops(ctx context.Context, c *cli.Command, source, search string, p transit.Provider, stops []transit.Stop) error {
	w := c.Root().Writer
	if c.Bool("json") {
		return termout.StopsJSON(w, stops)
	}
	if len(stops) == 0 {
		fmt.Fprintln(w, noMatches("no stops found", app.SuggestStops(ctx, p, search), "check the spelling, or try fewer words, or only the start of one"))
		return nil
	}
	termout.Stops(w, stops, false, app.SharedNameLines(ctx, p, stops, clock()))
	if isTerminal(w) {
		writeNextSteps(c.Root().ErrWriter, source, search, stops)
	}
	return nil
}

// writeNextSteps prints the commands that use stops, found by search.
func writeNextSteps(w io.Writer, source, search string, stops []transit.Stop) {
	fmt.Fprintf(w, "\nnext: urbanist-timetable departures %s <ID>\n", source)
	if i := slices.IndexFunc(stops, func(s transit.Stop) bool { return s.Station }); i >= 0 && !strings.EqualFold(stops[i].ID, search) {
		fmt.Fprintf(w, "for one direction: urbanist-timetable stops %s %s lists that station's platforms, often one each way\n", source, display.Clean(stops[i].ID))
	}
}

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/fold"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func stopsCommand() *cli.Command {
	return &cli.Command{
		Name:      "stops",
		Usage:     "search a source's stops by name or ID",
		ArgsUsage: "<source> <words...>",
		Description: "<source> is a system ID from `agencies` or a [providers.NAME] block\n" +
			"in the config. Prints stop IDs for `departures`.\n\n" +
			"   urbanist-timetable stops mta-subway times sq\n" +
			"   urbanist-timetable stops bart embarcadero",
		Flags:         []cli.Flag{&cli.BoolFlag{Name: "json", Usage: "print JSON instead of text"}},
		ShellComplete: completeFirst(completeSources(false)),
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := movedError(c, "search", "<source> <words>"); err != nil {
				return err
			}
			if c.Args().Len() < 2 {
				return newUsageError(c, "give a source and words to search for, such as `stops mta-subway times sq`")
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
			rememberStops(c, name, stopEntries(stops))
			return writeStops(ctx, c, name, p, stops)
		},
	}
}

// writeStops prints search results, and at a terminal the command that
// uses them.
func writeStops(ctx context.Context, c *cli.Command, source string, p transit.Provider, stops []transit.Stop) error {
	w := c.Root().Writer
	if c.Bool("json") {
		return termout.StopsJSON(w, stops)
	}
	if len(stops) == 0 {
		fmt.Fprintln(w, "no stops found")
		return nil
	}
	termout.Stops(w, stops, false, sharedNameLines(ctx, p, stops))
	if isTerminal(w) {
		fmt.Fprintf(c.Root().ErrWriter, "\nnext: urbanist-timetable departures %s <ID>\n", source)
	}
	return nil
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

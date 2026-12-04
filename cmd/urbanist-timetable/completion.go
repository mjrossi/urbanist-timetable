package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/recent"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// Completion reads only the catalog, the configuration file's names and
// what earlier searches remembered (internal/recent), so it works offline
// and with a configuration that does not validate.

// candidate is a completion and what it is, which may be empty.
type candidate struct{ id, desc string }

// maxDesc keeps descriptions short enough for a completion menu's line.
const maxDesc = 40

// writeCandidates prints one candidate a line, as id:description. The
// completion scripts urfave/cli generates for bash, zsh and fish split
// each line at its first colon, so an ID holding one, as some GTFS stop
// IDs do, would be cut there and is left out. So is an ID holding
// whitespace, which bash's compgen -W splits into words, or control
// characters, since IDs come from upstream and reach the terminal.
func writeCandidates(w io.Writer, cs []candidate) {
	seen := map[string]bool{}
	for _, c := range cs {
		if !completable(c.id) || seen[c.id] {
			continue
		}
		seen[c.id] = true
		if d := shorten(strings.TrimSpace(termout.Clean(c.desc)), maxDesc); d != "" {
			fmt.Fprintf(w, "%s:%s\n", c.id, d)
		} else {
			fmt.Fprintln(w, c.id)
		}
	}
}

func completable(id string) bool {
	return id != "" && !strings.ContainsRune(id, ':') && !strings.ContainsFunc(id, unicode.IsSpace) && termout.Clean(id) == id
}

// completeFirst completes a command's first argument from list, and a
// word starting with - from its flags.
func completeFirst(list func(c *cli.Command) []candidate) cli.ShellCompleteFunc {
	return func(ctx context.Context, c *cli.Command) {
		args := c.Args().Slice()
		switch {
		case len(args) > 0 && strings.HasPrefix(args[len(args)-1], "-"):
			cli.DefaultCompleteWithFlags(ctx, c)
		case len(args) == 0:
			writeCandidates(c.Root().Writer, list(c))
		}
	}
}

// completeDepartures completes a source or board first, then the stops
// earlier searches found for that source.
func completeDepartures(ctx context.Context, c *cli.Command) {
	args := c.Args().Slice()
	if len(args) == 0 || strings.HasPrefix(args[len(args)-1], "-") {
		completeFirst(completeSources(true))(ctx, c)
		return
	}
	boards, _ := config.Names(c.String("config"))
	if slices.Contains(boards, args[0]) {
		return
	}
	var cs []candidate
	for _, s := range recentStops(c, args[0]) {
		if !slices.Contains(args[1:], s.id) {
			cs = append(cs, s)
		}
	}
	writeCandidates(c.Root().Writer, cs)
}

// completeSources lists what can be queried, with boards first when
// withBoards is set.
func completeSources(withBoards bool) func(c *cli.Command) []candidate {
	return func(c *cli.Command) []candidate {
		boards, blocks := config.Names(c.String("config"))
		var cs []candidate
		if withBoards {
			cs = append(cs, bare(boards)...)
		}
		cs = append(cs, bare(blocks)...)
		return append(cs, completeSystems(c)...)
	}
}

// completeSystems lists the catalog's systems, then others that searches
// found.
func completeSystems(c *cli.Command) []candidate {
	all, _ := catalog.All()
	cs := make([]candidate, 0, len(all))
	for _, s := range all {
		cs = append(cs, candidate{s.ID, s.Title()})
	}
	for _, e := range recent.Load(cacheDir(c)).Systems() {
		cs = append(cs, candidate{e.ID, e.Name})
	}
	return cs
}

func recentStops(c *cli.Command, source string) []candidate {
	var cs []candidate
	for _, e := range recent.Load(cacheDir(c)).Stops(source) {
		cs = append(cs, candidate{e.ID, e.Name})
	}
	return cs
}

func bare(ids []string) []candidate {
	cs := make([]candidate, len(ids))
	for i, id := range ids {
		cs[i] = candidate{id: id}
	}
	return cs
}

// systemIDs lists the catalog's system IDs, or nothing when the catalog
// cannot be read.
func systemIDs() []string {
	all, err := catalog.All()
	if err != nil {
		return nil
	}
	ids := make([]string, len(all))
	for i, s := range all {
		ids[i] = s.ID
	}
	return ids
}

// completeFlagValues completes the value of each flag in values, and
// otherwise flags.
func completeFlagValues(values map[string]func(*cli.Command) []candidate) cli.ShellCompleteFunc {
	return func(ctx context.Context, c *cli.Command) {
		args := c.Args().Slice()
		if len(args) > 0 {
			if list, ok := values[strings.TrimLeft(args[len(args)-1], "-")]; ok && strings.HasPrefix(args[len(args)-1], "-") {
				writeCandidates(c.Root().Writer, list(c))
				return
			}
		}
		cli.DefaultCompleteWithFlags(ctx, c)
	}
}

func completeBoards(c *cli.Command) []candidate {
	boards, _ := config.Names(c.String("config"))
	return bare(boards)
}

// boardFlagValues completes `config init` and `config add`: --stop offers
// the stops found in the system that --system names.
var boardFlagValues = map[string]func(*cli.Command) []candidate{
	"system": completeSystems,
	"stop":   func(c *cli.Command) []candidate { return recentStops(c, c.String("system")) },
}

// showCompletionCommand lists `completion`, which urfave/cli hides.
func showCompletionCommand(c *cli.Command) { c.Hidden = false }

// remember saves what a command found for completion. Failing to only
// loses the hint, so it is logged and not returned.
func remember(c *cli.Command, save func(dir string) error) {
	if err := save(cacheDir(c)); err != nil {
		newLogger(c).Debug("could not remember results for completion", "err", err)
	}
}

func systemEntries(systems []directory.System) []recent.Entry {
	es := make([]recent.Entry, len(systems))
	for i, s := range systems {
		es[i] = recent.Entry{ID: s.ID, Name: s.Title()}
	}
	return es
}

func stopEntries(stops []transit.Stop) []recent.Entry {
	es := make([]recent.Entry, len(stops))
	for i, s := range stops {
		es[i] = recent.Entry{ID: s.ID, Name: s.Name}
	}
	return es
}

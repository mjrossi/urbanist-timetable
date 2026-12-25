package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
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

// maxDesc keeps descriptions short enough for a completion menu's line.
const maxDesc = 40

// writeCandidates prints one candidate a line, as id:description. The
// completion scripts urfave/cli generates for bash, zsh and fish split
// each line at its first colon, so an ID holding one, as some GTFS stop
// IDs do, would be cut there and is left out. So is an ID holding
// whitespace, which bash's compgen -W splits into words, or control
// characters, since IDs come from upstream and reach the terminal.
func writeCandidates(w io.Writer, cs []recent.Entry) {
	seen := map[string]bool{}
	for _, c := range cs {
		if !completable(c.ID) || seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		if d := shorten(strings.TrimSpace(termout.Clean(c.Name)), maxDesc); d != "" {
			fmt.Fprintf(w, "%s:%s\n", c.ID, d)
		} else {
			fmt.Fprintln(w, c.ID)
		}
	}
}

func completable(id string) bool {
	return id != "" && !strings.ContainsRune(id, ':') && !strings.ContainsFunc(id, unicode.IsSpace) && termout.Clean(id) == id
}

// completeFirst completes a command's first argument from list, and a
// word starting with - from its flags.
func completeFirst(list func(c *cli.Command) []recent.Entry) cli.ShellCompleteFunc {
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
	file, _ := config.Read(c.String("config"))
	if slices.Contains(file.BoardNames(), args[0]) {
		return
	}
	stops := slices.DeleteFunc(slices.Clone(recentStops(c, args[0])), func(s recent.Entry) bool {
		return slices.Contains(args[1:], s.ID)
	})
	writeCandidates(c.Root().Writer, stops)
}

// completeSources lists what can be queried, with boards first when
// withBoards is set, then systems that searches found.
func completeSources(withBoards bool) func(c *cli.Command) []recent.Entry {
	return func(c *cli.Command) []recent.Entry {
		return append(sources(c.String("config"), withBoards), recent.Load(cacheDir(c)).Systems...)
	}
}

// sources is what sourceNames lists, with catalog systems' titles, after the
// file's boards when withBoards is set.
func sources(path string, withBoards bool) []recent.Entry {
	file, _ := config.Read(path)
	var es []recent.Entry
	if withBoards {
		es = append(es, bare(file.BoardNames())...)
	}
	return append(append(es, bare(slices.Sorted(maps.Keys(file.Blocks())))...), catalogSystems()...)
}

// completeSystems lists the catalog's systems, then others that searches
// found.
func completeSystems(c *cli.Command) []recent.Entry {
	return append(catalogSystems(), recent.Load(cacheDir(c)).Systems...)
}

// catalogSystems lists the catalog's systems, or nothing when the catalog
// cannot be read.
func catalogSystems() []recent.Entry {
	all, _ := catalog.All()
	es := make([]recent.Entry, len(all))
	for i, s := range all {
		es[i] = recent.Entry{ID: s.ID, Name: s.Title()}
	}
	return es
}

func recentStops(c *cli.Command, source string) []recent.Entry {
	return recent.Load(cacheDir(c)).Stops(sourceKey(c.String("config"), source))
}

// sourceKey is what stops are remembered under: the system a [providers]
// block names, so stops found through the block and through the system's
// ID are one list; otherwise name itself.
func sourceKey(path, name string) string {
	file, _ := config.Read(path)
	if sys, ok := file.Blocks()[name]["system"].(string); ok && sys != "" {
		return sys
	}
	return name
}

func bare(ids []string) []recent.Entry {
	cs := make([]recent.Entry, len(ids))
	for i, id := range ids {
		cs[i] = recent.Entry{ID: id}
	}
	return cs
}

// systemIDs lists the catalog's system IDs, or nothing when the catalog
// cannot be read.
func systemIDs() []string { return entryIDs(catalogSystems()) }

func entryIDs(es []recent.Entry) []string {
	ids := make([]string, len(es))
	for i, e := range es {
		ids[i] = e.ID
	}
	return ids
}

// completeFlagValues completes the value of each flag in values, and
// otherwise flags.
func completeFlagValues(values map[string]func(*cli.Command) []recent.Entry) cli.ShellCompleteFunc {
	return func(ctx context.Context, c *cli.Command) {
		if args := c.Args().Slice(); len(args) > 0 {
			if name, ok := strings.CutPrefix(args[len(args)-1], "-"); ok {
				if list, ok := values[strings.TrimLeft(name, "-")]; ok {
					writeCandidates(c.Root().Writer, list(c))
					return
				}
			}
		}
		cli.DefaultCompleteWithFlags(ctx, c)
	}
}

func completeBoards(c *cli.Command) []recent.Entry {
	file, _ := config.Read(c.String("config"))
	return bare(file.BoardNames())
}

// boardFlagValues completes `config add`: --stop offers
// the stops found in the system that --system names.
var boardFlagValues = map[string]func(*cli.Command) []recent.Entry{
	"system": completeSystems,
	"stop":   func(c *cli.Command) []recent.Entry { return recentStops(c, c.String("system")) },
}

// showCompletionCommand lists `completion`, which urfave/cli hides.
func showCompletionCommand(c *cli.Command) { c.Hidden = false }

// remember logs a failure to save what a command found for completion.
// Failing only loses the hint, so it is not returned.
func remember(c *cli.Command, err error) {
	if err != nil {
		newLogger(c).Debug("could not remember results for completion", "err", err)
	}
}

// rememberStops saves stops found or used in source for completion, and
// source itself when it is a directory ID, which no other list holds.
func rememberStops(c *cli.Command, source string, stops []recent.Entry) {
	dir := cacheDir(c)
	var err error
	if directory.IsID(source) {
		err = recent.AddSystems(dir, []recent.Entry{{ID: source}})
	}
	remember(c, errors.Join(err, recent.AddStops(dir, sourceKey(c.String("config"), source), stops)))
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

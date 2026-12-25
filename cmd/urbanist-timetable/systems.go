package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

func systemsCommand() *cli.Command {
	return &cli.Command{
		Name:      "systems",
		Usage:     "list the systems checked by this project, or show how to set one up",
		ArgsUsage: "[<id>]",
		Description: "A system is one schedule an agency publishes, with its realtime feeds. Its ID\n" +
			"works in `departures` and `stops` without a configuration file.\n\n" +
			"Without arguments, lists the verified systems: checked against their live\n" +
			"feeds, with short IDs. Those that need keys read them from the variables\n" +
			"listed. `agencies` finds the system of any other agency.\n\n" +
			"With a system ID, verified or from `agencies`, prints what the system covers,\n" +
			"the environment variables it needs, and a [providers] block to paste into the\n" +
			"configuration.\n\n" +
			"   urbanist-timetable systems\n" +
			"   urbanist-timetable systems mta-subway\n" +
			"   urbanist-timetable systems mdb-2929",
		ShellComplete: completeFirst(completeSystems),
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := movedError(c, "show", "<id>"); err != nil {
				return err
			}
			switch c.Args().Len() {
			case 0:
				return listSystems(c)
			case 1:
				return showSystem(ctx, c, c.Args().First())
			}
			return newUsageError(c, "give one system ID, such as `systems bart`")
		},
	}
}

func listSystems(c *cli.Command) error {
	w := c.Root().Writer
	all, err := catalog.All()
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "Verified systems (for any other agency: urbanist-timetable agencies <agency or city>)")
	for _, s := range all {
		needs := envList("needs", s, s.RequiredOptions) + envList("optional", s, s.OptionalOptions)
		fmt.Fprintf(w, "%-28s %-22s %-24s %s%s\n", s.ID, s.Title(), s.City, strings.Join(s.Modes, ", "), needs)
	}
	fmt.Fprintln(w, "\nShow how to configure one: urbanist-timetable systems <id>")
	return nil
}

// envList is "  label VAR, VAR (set)" for options read from the
// environment, or "" for none.
func envList(label string, s catalog.System, options []string) string {
	if len(options) == 0 {
		return ""
	}
	vars := envNames(s, options)
	for i := range vars {
		if os.Getenv(vars[i]) != "" {
			vars[i] += " (set)"
		}
	}
	return "  " + label + " " + strings.Join(vars, ", ")
}

func showSystem(ctx context.Context, c *cli.Command, id string) error {
	dir := newDirectory(c)
	sys, block, err := resolveSystem(ctx, dir, id)
	if err != nil {
		return err
	}
	w := c.Root().Writer
	if s, ok := catalog.Get(id); ok {
		describeVerified(w, s)
		name := configedit.BoardName(s.ID+"-"+s.SampleStop, nil)
		fmt.Fprintf(w, "\n[[boards]]\nname = %s\nsystem = %s\nstop = %s\n", tomlout.String(name), tomlout.String(s.ID), tomlout.String(s.SampleStop))
	} else {
		text, err := block.TOML(id)
		if err != nil {
			return err
		}
		describeListed(w, sys, block, dir.LargeSchedule(ctx, sys))
		fmt.Fprintf(w, "\n%s", text)
	}
	fmt.Fprintf(w, "\n# Find stop IDs: urbanist-timetable stops %s <words...>\n", id)
	return nil
}

// describeVerified prints what the catalog records about s, as comments.
func describeVerified(w io.Writer, s catalog.System) {
	fmt.Fprintf(w, "# %s, %s (%s)\n", s.Title(), s.City, s.Country)
	fmt.Fprintf(w, "# Status: %s, last verified %s. Data: %s.\n", s.Status, s.Verified, s.DataLicense)
	fmt.Fprintf(w, "# More: %s\n", s.InfoURL)
	for line := range strings.SplitSeq(strings.TrimSpace(s.Notes), "\n") {
		fmt.Fprintf(w, "# %s\n", line)
	}
	if vars := envNames(s, s.RequiredOptions); len(vars) > 0 {
		fmt.Fprintf(w, "# Set %s in the environment.\n", strings.Join(vars, " and "))
	}
	if vars := envNames(s, s.OptionalOptions); len(vars) > 0 {
		fmt.Fprintf(w, "# Optional: %s in the environment.\n", strings.Join(vars, " and "))
	}
}

func envNames(s catalog.System, options []string) []string {
	vars := make([]string, len(options))
	for i, k := range options {
		vars[i] = s.EnvName(k)
	}
	return vars
}

// describeListed prints what a directory says about sys, as comments.
// largeMB is the size of a schedule worth a warning, or 0.
func describeListed(w io.Writer, sys directory.System, b directory.Block, largeMB int64) {
	fmt.Fprintf(w, "# %s", termout.Clean(sys.Title()))
	if sys.Place != "" {
		fmt.Fprintf(w, ", %s", termout.Clean(sys.Place))
	}
	fmt.Fprintf(w, " (%s)\n# %s\n", dataLabel(sys.Data, b.Type == "transitland"), termout.Clean(b.Comment))
	if len(sys.Needs) > 0 {
		fmt.Fprintf(w, "# Needs %s", strings.Join(sys.Needs, ", "))
		if sys.KeyInfo != "" {
			fmt.Fprintf(w, "; get a key at %s", termout.Clean(sys.KeyInfo))
		}
		fmt.Fprintln(w)
	}
	if largeMB > 0 {
		fmt.Fprintf(w, "# The schedule is %d MB, which a small machine such as a NAS may struggle to load.\n", largeMB)
	}
}

// resolveSystem finds a system by catalog or directory ID, and suggests one
// for an ID that is neither.
func resolveSystem(ctx context.Context, dir *directory.Directory, id string) (directory.System, directory.Block, error) {
	sys, b, err := dir.Resolve(ctx, id)
	if errors.Is(err, catalog.ErrUnknownSystem) {
		err = unknownSystemError(id)
	}
	return sys, b, err
}

func unknownSystemError(id string) error {
	if to, ok := catalog.Renamed(id); ok {
		return fmt.Errorf("%w %q: it was renamed %q", catalog.ErrUnknownSystem, id, to)
	}
	return fmt.Errorf("%w %q%s", catalog.ErrUnknownSystem, id, didYouMean(id, systemIDs()))
}

// newDirectory searches with the cache directory and Transitland key the
// command line and environment give.
func newDirectory(c *cli.Command) *directory.Directory {
	return &directory.Directory{
		CacheDir: cacheDir(c), TransitlandKey: os.Getenv(directory.TransitlandKeyVar), Log: newLogger(c), Now: clock,
		MobilityDBURL: directoryURLs.mobilityDB, TransitlandURL: directoryURLs.transitland,
	}
}

// directoryURLs replace the directories' addresses in tests.
var directoryURLs struct{ mobilityDB, transitland string }

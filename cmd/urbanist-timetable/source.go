package main

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/internal/suggest"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/registry"
)

// newApp is the shared core with the options the global flags give.
func newApp(c *cli.Command) *app.App {
	return &app.App{ConfigPath: c.String("config"), Dir: newDirectory(c), Options: providerOptions(c), Now: clock}
}

// isSet reports whether the environment has the variable called name.
func isSet(name string) bool { return os.Getenv(name) != "" }

// openSource opens the block, system or provider type a command names.
func openSource(ctx context.Context, c *cli.Command, name string) (transit.Provider, error) {
	path, err := queryConfig(c)
	if err != nil {
		return nil, err
	}
	file, err := config.Read(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	p, only, err := newApp(c).OpenSource(ctx, file, name)
	if only != nil {
		noteScheduleOnly(c.Root().ErrWriter, *only)
	}
	var te *source.TypeError
	if errors.As(err, &te) {
		serr := &sourceError{name: name, configPath: path, hasBlocks: len(file.Blocks()) > 0, err: te.Err}
		if errors.Is(err, registry.ErrUnknownProvider) {
			serr.suggestion = suggest.Closest(name, sourceNames(path))
		}
		return nil, serr
	}
	return p, err
}

// sourceNames lists what can name a source: the file's provider blocks and
// catalog systems. Provider types are left out: every one either needs
// settings or is behind a system.
func sourceNames(path string) []string { return entryIDs(sources(path, false)) }

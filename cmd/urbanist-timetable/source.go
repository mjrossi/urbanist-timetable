package main

import (
	"context"
	"errors"
	"io/fs"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/registry"
)

// newOpener opens providers with the options the global flags give. dir may
// be nil when only configured blocks are opened.
func newOpener(c *cli.Command, dir *directory.Directory) source.Opener {
	return source.Opener{Dir: dir, Options: providerOptions(c)}
}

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
	p, err := newOpener(c, newDirectory(c)).Open(ctx, file, name)
	var te *source.TypeError
	if errors.As(err, &te) {
		serr := &sourceError{name: name, configPath: path, hasBlocks: len(file.Blocks()) > 0, err: te.Err}
		if errors.Is(err, registry.ErrUnknownProvider) {
			serr.suggestion = closest(name, sourceNames(path, false))
		}
		return nil, serr
	}
	return p, err
}

// sourceNames lists what can name a source: the file's provider blocks and
// catalog systems, and with boards the file's boards. Provider types are
// left out: every one either needs settings or is behind a system.
func sourceNames(path string, boards bool) []string {
	es := sources(path, boards)
	names := make([]string, len(es))
	for i, e := range es {
		names[i] = e.ID
	}
	return names
}

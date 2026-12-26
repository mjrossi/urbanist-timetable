package main

import (
	"context"
	"errors"
	"io/fs"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/internal/suggest"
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
	o := newOpener(c, newDirectory(c))
	p, err := o.Open(ctx, file, name)
	if vars := missingVars(err); len(vars) > 0 {
		settings, written := file.Blocks()[name]
		if !written {
			settings = map[string]any{"system": name}
		}
		if p, hasSchedule, _ := o.OpenWithoutKeys(name, settings, vars); hasSchedule {
			noteScheduleOnly(c.Root().ErrWriter, name, vars)
			return p, nil
		}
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

// missingVars lists the variables that err says are not set.
func missingVars(err error) []string {
	var keys *source.MissingKeysError
	var vars *config.MissingEnvError
	switch {
	case errors.As(err, &keys):
		return keys.Vars
	case errors.As(err, &vars):
		return vars.Names
	}
	return nil
}

// sourceNames lists what can name a source: the file's provider blocks and
// catalog systems. Provider types are left out: every one either needs
// settings or is behind a system.
func sourceNames(path string) []string { return entryIDs(sources(path, false)) }

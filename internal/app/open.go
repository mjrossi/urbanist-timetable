package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/internal/suggest"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// OpenSource opens the block, system or provider type called name. only is set
// when its keys are missing, and p gives its schedule alone.
func (a *App) OpenSource(ctx context.Context, file *config.File, name string) (p transit.Provider, only *ScheduleOnly, err error) {
	if err := a.Allowed(file, name); err != nil {
		return nil, nil, err
	}
	o := a.Opener()
	p, err = o.Open(ctx, file, name)
	if vars := MissingVars(err); len(vars) > 0 {
		settings, written := file.Blocks()[name]
		if !written {
			settings = map[string]any{"system": name}
		}
		if p, hasSchedule, _ := o.OpenWithoutKeys(name, settings, vars); hasSchedule {
			return p, &ScheduleOnly{System: name, Vars: vars}, nil
		}
	}
	return p, nil, err
}

// MissingVars lists the variables that err says are not set.
func MissingVars(err error) []string {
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

// OpenNew opens the system of a board to add. When its keys are missing, p is
// its schedule alone, or nil if that needs a key too.
func (a *App) OpenNew(ctx context.Context, file *config.File, sys directory.System, b directory.Block) (p transit.Provider, missing []string, err error) {
	if a.Rules.NoSections {
		if sys.Source == directory.SourceGiven {
			return nil, nil, &NotOfferedError{ID: sys.ID}
		}
		file = &config.File{}
	}
	if sys.Source != directory.SourceGiven {
		if err := a.allowedSystem(sys.ID); err != nil {
			return nil, nil, err
		}
	}
	if missing = a.MissingFor(file, sys, b); len(missing) > 0 {
		p, err = a.Opener().OpenSchedule(b)
		return p, missing, err
	}
	p, err = a.Opener().OpenSystem(ctx, file, sys, b)
	return p, nil, err
}

// OpenNamed is OpenNew for a system as a board in file names it.
func (a *App) OpenNamed(ctx context.Context, file *config.File, name string) (p transit.Provider, missing []string, err error) {
	if err := a.Allowed(file, name); err != nil {
		return nil, nil, err
	}
	if _, ok := file.Blocks()[name]; ok {
		p, err = a.Opener().Open(ctx, file, name)
		return p, nil, err
	}
	sys, b, err := a.Dir.Resolve(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	return a.OpenNew(ctx, file, sys, b)
}

// MissingFor lists the environment variables a board of sys needs that are
// not set. A section in the file that it would read says which those are.
func (a *App) MissingFor(file *config.File, sys directory.System, b directory.Block) []string {
	if name, ok := file.BlockFor(b.Settings(), sys.Source == directory.SourceGiven); ok && !a.Rules.NoSections {
		return a.MissingIn(file, name)
	}
	return a.unset(sys.Needs)
}

// MissingIn is MissingFor for the section of file called name.
func (a *App) MissingIn(file *config.File, name string) []string {
	_, _, err := file.Provider(name, a.env())
	return MissingVars(err)
}

// HasSchedule reports whether the block called name, as written, has a timetable
// that can be read without its keys.
func HasSchedule(name string, settings map[string]any) bool {
	return source.HasSchedule(name, settings)
}

// InfoURL is where the system that the block called name reads explains itself
// and its keys, if known.
func InfoURL(name string, settings map[string]any) string {
	id, _ := catalog.Identify(name, settings)
	sys, _ := catalog.Get(id)
	return sys.InfoURL
}

// IsSet reports whether the environment has the variable called name. One that
// is empty counts as not set.
func (a *App) IsSet(name string) bool {
	v, _ := a.env()(name)
	return v != ""
}

// Key is an environment variable that the boards' systems read.
type Key struct {
	Name string `json:"name"`
	Set  bool   `json:"set"`
	// URL is where to get it, if known.
	URL string `json:"url,omitempty"`
}

// Keys lists the variables that the boards' systems need, by name.
func (a *App) Keys(file *config.File) []Key {
	cfg, needed, err := file.ConfigWithoutKeys(func(string) (string, bool) { return "", false })
	if err != nil {
		return nil
	}
	keys := map[string]Key{}
	for name := range blocksFor(cfg, cfg.Boards) {
		id, _ := catalog.Identify(name, cfg.Providers[name])
		sys, _ := catalog.Get(id)
		for _, v := range needed[name] {
			k := Key{Name: v, Set: a.IsSet(v)}
			if slices.Contains(catalogVars(sys), v) {
				k.URL = sys.InfoURL
			}
			if k.URL != "" || keys[v].Name == "" {
				keys[v] = k
			}
		}
	}
	return slices.SortedFunc(maps.Values(keys), func(x, y Key) int { return strings.Compare(x.Name, y.Name) })
}

func catalogVars(s catalog.System) []string {
	var out []string
	for _, k := range s.EnvOptions() {
		out = append(out, s.EnvName(k))
	}
	return out
}

// UnsetOptional lists the variables b works without that are not set.
func (a *App) UnsetOptional(b directory.Block) []string {
	vars := make([]string, len(b.Optional))
	for i, o := range b.Optional {
		vars[i] = o.Var
	}
	return a.unset(vars)
}

func (a *App) unset(vars []string) []string {
	return slices.DeleteFunc(slices.Clone(vars), a.IsSet)
}

// UnsetIn lists the variables that file reads and the environment lacks.
func (a *App) UnsetIn(file *config.File) []string {
	_, err := file.Config(a.env())
	return MissingVars(err)
}

// NewlyUnset lists the variables that after reads and the environment lacks,
// without those that before lacked too.
func (a *App) NewlyUnset(before, after *config.File) []string {
	old := a.UnsetIn(before)
	return slices.DeleteFunc(a.UnsetIn(after), func(v string) bool { return slices.Contains(old, v) })
}

// UnknownSystemError is an ID that is no system's. At most one of Renamed, its
// new ID, and Suggestion, the ID probably meant, is set.
type UnknownSystemError struct{ ID, Renamed, Suggestion string }

func (e *UnknownSystemError) Error() string {
	msg := fmt.Sprintf("%v %q", catalog.ErrUnknownSystem, e.ID)
	switch {
	case e.Renamed != "":
		return fmt.Sprintf("%s: it was renamed %q", msg, e.Renamed)
	case e.Suggestion != "":
		return fmt.Sprintf("%s; did you mean %q?", msg, e.Suggestion)
	}
	return msg
}
func (e *UnknownSystemError) Unwrap() error { return catalog.ErrUnknownSystem }

// ResolveSystem finds a system by catalog or directory ID. The error for an ID
// that is neither is an *UnknownSystemError.
func (a *App) ResolveSystem(ctx context.Context, id string) (directory.System, directory.Block, error) {
	if err := a.allowedSystem(id); err != nil {
		return directory.System{}, directory.Block{}, err
	}
	sys, b, err := a.Dir.Resolve(ctx, id)
	if errors.Is(err, catalog.ErrUnknownSystem) {
		err = a.unknownSystem(id)
	}
	return sys, b, err
}

func (a *App) unknownSystem(id string) *UnknownSystemError {
	e := &UnknownSystemError{ID: id}
	// Without the catalog there is only no suggestion.
	all, _ := a.Offered()
	ids := make([]string, len(all))
	for i, s := range all {
		ids[i] = s.ID
	}
	if to, ok := catalog.Renamed(id); ok && slices.Contains(ids, to) {
		e.Renamed = to
		return e
	}
	e.Suggestion = suggest.Closest(id, ids)
	return e
}

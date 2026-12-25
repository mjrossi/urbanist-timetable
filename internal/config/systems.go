package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// UnknownSystemError reports a board's system that is neither a [providers]
// section nor a verified system.
type UnknownSystemError struct{ Name string }

func (e *UnknownSystemError) Error() string {
	return fmt.Sprintf("no verified system or [providers] section is called %q", e.Name)
}

// AmbiguousSystemError reports a board's system that several [providers]
// sections read.
type AmbiguousSystemError struct {
	System   string
	Sections []string
}

func (e *AmbiguousSystemError) Error() string {
	return fmt.Sprintf("several sections read %s: set system to one of %s", e.System, strings.Join(e.Sections, ", "))
}

// resolveSystems points every stop at the provider section it reads: the one
// its system names, else the one for that verified system under another name,
// else a new one. Boards that name the same system share a section, and so
// its caches. The names of variables that hold a system's keys and are not
// set go in missing.
func (c *Config) resolveSystems(lookup func(string) (string, bool), missing map[string]bool) error {
	sections := maps.Clone(c.Providers)
	if sections == nil {
		sections = map[string]map[string]any{}
	}
	section := func(system string) (string, error) {
		name, err := findSection(sections, system)
		if _, ok := sections[name]; !ok && err == nil && name != "" {
			sections[name] = map[string]any{"system": name}
		}
		return name, err
	}
	var errs []error
	for i, b := range c.Boards {
		for j := range b.Stops {
			s := &b.Stops[j]
			var err error
			if s.System, err = section(s.System); err != nil {
				errs = append(errs, boardError(i, b, fmt.Errorf("%s%w", b.stopLabel(j), err)))
			}
			if s.Fallback == nil {
				continue
			}
			fb := *s.Fallback
			s.Fallback = &fb
			if fb.System, err = section(fb.System); err != nil {
				errs = append(errs, boardError(i, b, fmt.Errorf("%sfallback: %w", b.stopLabel(j), err)))
			}
		}
	}
	for name, settings := range sections {
		// A new section also takes the keys its system can do without.
		_, written := c.Providers[name]
		sections[name] = withKeys(name, settings, !written, lookup, missing)
	}
	c.Providers = sections
	return errors.Join(errs...)
}

// findSection names the section for system, which is a new one for a
// verified system that has none. An empty system is left to validation.
func findSection(sections map[string]map[string]any, system string) (string, error) {
	if _, ok := sections[system]; ok || system == "" {
		return system, nil
	}
	if _, ok := catalog.Get(system); !ok {
		return system, &UnknownSystemError{Name: system}
	}
	var found []string
	for _, name := range slices.Sorted(maps.Keys(sections)) {
		if id, _ := catalog.Identify(name, sections[name]); id == system {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 0:
		return system, nil
	case 1:
		return found[0], nil
	}
	return system, &AmbiguousSystemError{System: system, Sections: found}
}

// withKeys returns settings with a ${NAME} reference for each key that the
// section's verified system requires and settings leaves out, and with
// optional, for the other keys that are set in the environment. The variable
// of a required key that is unset, or empty as Compose passes an unset one,
// goes in missing.
func withKeys(name string, settings map[string]any, optional bool, lookup func(string) (string, bool), missing map[string]bool) map[string]any {
	id, _ := catalog.Identify(name, settings)
	sys, ok := catalog.Get(id)
	required := sys.RequiredOptions
	if !ok {
		// Only the catalog says that a system works without its key.
		required = []string{"api_key"}
	}
	for _, k := range required {
		nameEmpty(settings[k], lookup, missing)
	}
	if !ok {
		return settings
	}
	out := maps.Clone(settings)
	if out == nil {
		out = map[string]any{}
	}
	for _, k := range sys.Missing(sys.Merge(settings)) {
		v := sys.EnvName(k)
		out[k] = "${" + v + "}"
		if s, _ := lookup(v); s == "" {
			missing[v] = true
		}
	}
	if optional {
		for _, k := range sys.OptionalOptions {
			if s, _ := lookup(sys.EnvName(k)); s != "" {
				out[k] = "${" + sys.EnvName(k) + "}"
			}
		}
	}
	return out
}

// nameEmpty puts the variables that v refers to in missing when they leave
// nothing of it.
func nameEmpty(v any, lookup func(string) (string, bool), missing map[string]bool) {
	s, _ := v.(string)
	refs := envRef.FindAllStringSubmatch(s, -1)
	if len(refs) == 0 || expander(lookup, map[string]bool{})(s) != "" {
		return
	}
	for _, ref := range refs {
		missing[ref[1]] = true
	}
}

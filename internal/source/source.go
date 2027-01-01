// Package source opens providers by the names that commands and the
// configuration give them.
package source

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/providers"
)

// Opener opens providers.
type Opener struct {
	// Dir looks up systems by directory ID.
	Dir *directory.Directory
	// Options configure every provider opened.
	Options []providers.Option
}

// TypeError is a name that is neither a block nor a system, and could not
// be opened as a provider type: there is no such type, or it needs settings.
type TypeError struct {
	Name string
	Err  error
}

func (e *TypeError) Error() string { return e.Err.Error() }
func (e *TypeError) Unwrap() error { return e.Err }

// MissingKeysError is a system whose keys are not in the
// environment.
type MissingKeysError struct {
	ID   string
	Vars []string
	// KeyURL is where to get a key, if known.
	KeyURL string
	Err    error
}

func (e *MissingKeysError) Error() string {
	return fmt.Sprintf("%s needs %s in the environment", e.ID, strings.Join(e.Vars, " and "))
}
func (e *MissingKeysError) Unwrap() error { return e.Err }

// Open builds the provider name refers to: a [providers.NAME] block in file,
// else a catalog or directory system, with its settings read from the
// environment, else a provider type that needs no settings. Only that block
// is read, so a query works before the rest of the configuration does.
func (o Opener) Open(ctx context.Context, file *config.File, name string) (transit.Provider, error) {
	settings, found, err := file.Provider(name)
	if err != nil {
		return nil, err
	}
	if found {
		return providers.Open(name, settings, o.Options...)
	}
	if sys, ok := catalog.Get(name); ok {
		p, err := providers.Open(name, envSettings(sys), o.Options...)
		var missing *catalog.MissingOptionsError
		if errors.As(err, &missing) {
			vars := make([]string, len(missing.Options))
			for i, k := range missing.Options {
				vars[i] = sys.EnvName(k)
			}
			return nil, &MissingKeysError{ID: sys.ID, Vars: vars, KeyURL: sys.InfoURL, Err: err}
		}
		return p, err
	}
	if directory.IsID(name) {
		return o.openDirectory(ctx, name)
	}
	p, err := providers.Open(name, nil, o.Options...)
	if err != nil {
		return nil, &TypeError{Name: name, Err: err}
	}
	return p, nil
}

// OpenSystem opens sys, whose block is b. A block in file for the same system
// is used, since boards will read it; a block that only shares the system's
// ID as its name is not.
func (o Opener) OpenSystem(ctx context.Context, file *config.File, sys directory.System, b directory.Block) (transit.Provider, error) {
	if name, ok := file.BlockFor(b.Settings(), sys.Source == directory.SourceGiven); ok {
		return o.Open(ctx, file, name)
	}
	if sys.Source == directory.SourceGiven {
		return o.openBlock(sys, b)
	}
	return o.Open(ctx, &config.File{}, sys.ID)
}

// OpenSchedule opens only the schedule of b, a system whose keys are not
// set. It returns nil when b has none, or none that opens without a key.
func (o Opener) OpenSchedule(b directory.Block) (transit.Provider, error) {
	typ, from := b.Type, b.Options
	if sys, ok := catalog.Get(b.System); ok {
		typ, from = sys.Provider, sys.Options
	}
	return o.openSchedule(typ, from)
}

// HasSchedule reports whether OpenSchedule gives a schedule for b.
func HasSchedule(b directory.Block) bool {
	typ, from := b.Type, b.Options
	if sys, ok := catalog.Get(b.System); ok {
		typ, from = sys.Provider, sys.Options
	}
	return scheduleURL(typ, from) != ""
}

// scheduleURL is the address of a schedule that needs no key, or empty.
func scheduleURL(typ string, settings map[string]any) string {
	static, _ := settings["static_url"].(string)
	if typ != "gtfsrt" || strings.Contains(static, "${") {
		return ""
	}
	return static
}

func (o Opener) openSchedule(typ string, settings map[string]any) (transit.Provider, error) {
	static := scheduleURL(typ, settings)
	if static == "" {
		return nil, nil
	}
	return providers.Open("schedule", map[string]any{"type": typ, "static_url": static}, o.Options...)
}

// OpenWithoutKeys opens what works of a block, as written, without vars, the
// variables it needs: its schedule, or else a provider that only reports them,
// so that one system does not stop the others.
func (o Opener) OpenWithoutKeys(name string, settings map[string]any, vars []string) (p transit.Provider, hasSchedule bool, err error) {
	id, typ := catalog.Identify(name, settings)
	var missing error = &config.MissingEnvError{Names: vars}
	if sys, ok := catalog.Get(id); ok {
		typ, settings = sys.Provider, sys.Merge(settings)
		missing = &MissingKeysError{ID: id, Vars: vars, KeyURL: sys.InfoURL}
	}
	if p, err = o.openSchedule(typ, settings); p != nil || err != nil {
		return p, p != nil, err
	}
	return Failing(missing), false, nil
}

// Failing stands in for a provider that cannot be opened, and always gives err.
func Failing(err error) transit.Provider { return &failing{err} }

type failing struct{ err error }

func (p *failing) Departures(context.Context, transit.Query) ([]transit.Departure, error) {
	return nil, p.err
}

func (p *failing) SearchStops(context.Context, string) ([]transit.Stop, error) { return nil, p.err }

// OpenAvailable is OpenBlocks where sections may lack variables, which missing
// lists. OpenWithoutKeys opens those.
func (o Opener) OpenAvailable(blocks map[string]map[string]any, missing map[string][]string) (map[string]transit.Provider, error) {
	whole := maps.Clone(blocks)
	partly := map[string]transit.Provider{}
	for name, vars := range missing {
		p, _, err := o.OpenWithoutKeys(name, blocks[name], vars)
		if err != nil {
			return nil, fmt.Errorf("providers.%s: %w", name, err)
		}
		partly[name] = p
		delete(whole, name)
	}
	out, err := o.OpenBlocks(whole)
	if err != nil {
		return nil, err
	}
	maps.Copy(out, partly)
	return out, nil
}

// OpenBlocks builds every provider block once, so boards that share a
// provider share its caches and connections.
func (o Opener) OpenBlocks(blocks map[string]map[string]any) (map[string]transit.Provider, error) {
	reg := providers.Registry(o.Options...)
	out := make(map[string]transit.Provider, len(blocks))
	for name, raw := range blocks {
		typ, opts, err := catalog.Resolve(name, raw)
		if err != nil {
			return nil, fmt.Errorf("providers.%s: %w", name, err)
		}
		p, err := reg.Build(typ, opts)
		if err != nil {
			return nil, fmt.Errorf("providers.%s: %w", name, err)
		}
		out[name] = p
	}
	return out, nil
}

func (o Opener) openDirectory(ctx context.Context, id string) (transit.Provider, error) {
	sys, b, err := o.Dir.Resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	return o.openBlock(sys, b)
}

// openBlock opens the block of a system that is not in the catalog.
func (o Opener) openBlock(sys directory.System, b directory.Block) (transit.Provider, error) {
	settings, err := config.ExpandSettings(sys.ID, b.Settings(), sys.Needs)
	if err != nil {
		var missing *config.MissingEnvError
		if errors.As(err, &missing) {
			return nil, &MissingKeysError{ID: sys.ID, Vars: missing.Names, KeyURL: sys.KeyInfo, Err: err}
		}
		return nil, err
	}
	return providers.Open(sys.ID, settings, o.Options...)
}

// envSettings is the settings block for sys, with each required or
// optional option that is set in the environment.
func envSettings(sys catalog.System) map[string]any {
	settings := map[string]any{"system": sys.ID}
	for _, k := range sys.EnvOptions() {
		if v := os.Getenv(sys.EnvName(k)); v != "" {
			settings[k] = v
		}
	}
	return settings
}

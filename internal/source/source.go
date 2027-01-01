// Package source opens providers by the names that commands and the
// configuration give them.
package source

import (
	"context"
	"errors"
	"fmt"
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
	// Env finds the systems' keys. Nil reads the environment.
	Env config.Lookup
	// Hold shares what is opened with the others of its Pool. Nil opens anew
	// each time.
	Hold *Hold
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

func (o Opener) env() config.Lookup {
	if o.Env == nil {
		return os.LookupEnv
	}
	return o.Env
}

// build builds every provider that an Opener opens. name and settings are as
// for catalog.Resolve.
func (o Opener) build(name string, settings map[string]any) (transit.Provider, error) {
	if o.Hold == nil {
		return providers.Open(name, settings, o.Options...)
	}
	typ, options, err := catalog.Resolve(name, settings)
	if err != nil {
		return nil, err
	}
	return o.Hold.open(typ, options, func() (transit.Provider, error) {
		return providers.Registry(o.Options...).Build(typ, options)
	})
}

// Open builds the provider name refers to: a [providers.NAME] block in file,
// else a catalog or directory system, with its settings read from the
// environment, else a provider type that needs no settings. Only that block
// is read, so a query works before the rest of the configuration does.
func (o Opener) Open(ctx context.Context, file *config.File, name string) (transit.Provider, error) {
	settings, found, err := file.Provider(name, o.env())
	if err != nil {
		return nil, err
	}
	if found {
		return o.build(name, settings)
	}
	if sys, ok := catalog.Get(name); ok {
		p, err := o.build(name, o.envSettings(sys))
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
	p, err := o.build(name, nil)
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
	typ, settings := reads("", b.Settings())
	return o.openSchedule(typ, settings)
}

// HasSchedule reports whether the block called name, as written, has a schedule
// that opens without a key.
func HasSchedule(name string, settings map[string]any) bool {
	return scheduleURL(reads(name, settings)) != ""
}

// reads is the provider type and the options of the block called name, with its
// system's own. Variables are left as they are.
func reads(name string, settings map[string]any) (typ string, options map[string]any) {
	id, typ := catalog.Identify(name, settings)
	if sys, ok := catalog.Get(id); ok {
		return sys.Provider, sys.Merge(settings)
	}
	return typ, settings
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
	return o.build("schedule", map[string]any{"type": typ, "static_url": static})
}

// OpenWithoutKeys opens what works of a block, as written, without vars, the
// variables it needs: its schedule, or else a provider that only reports them,
// so that one system does not stop the others.
func (o Opener) OpenWithoutKeys(name string, settings map[string]any, vars []string) (p transit.Provider, hasSchedule bool, err error) {
	id, _ := catalog.Identify(name, settings)
	var missing error = &config.MissingEnvError{Names: vars}
	if sys, ok := catalog.Get(id); ok {
		missing = &MissingKeysError{ID: id, Vars: vars, KeyURL: sys.InfoURL}
	}
	if p, err = o.openSchedule(reads(name, settings)); p != nil || err != nil {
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

// OpenBlocks builds every provider block once, so boards that share a
// provider share its caches and connections.
func (o Opener) OpenBlocks(blocks map[string]map[string]any) (map[string]transit.Provider, error) {
	out := make(map[string]transit.Provider, len(blocks))
	for name, raw := range blocks {
		p, err := o.build(name, raw)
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
	settings, err := config.ExpandSettings(sys.ID, b.Settings(), sys.Needs, o.env())
	if err != nil {
		var missing *config.MissingEnvError
		if errors.As(err, &missing) {
			return nil, &MissingKeysError{ID: sys.ID, Vars: missing.Names, KeyURL: sys.KeyInfo, Err: err}
		}
		return nil, err
	}
	return o.build(sys.ID, settings)
}

// envSettings is the settings block for sys, with each required or
// optional option that is set in the environment.
func (o Opener) envSettings(sys catalog.System) map[string]any {
	settings := map[string]any{"system": sys.ID}
	for _, k := range sys.EnvOptions() {
		if v, _ := o.env()(sys.EnvName(k)); v != "" {
			settings[k] = v
		}
	}
	return settings
}

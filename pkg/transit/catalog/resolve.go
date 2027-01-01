package catalog

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// ErrUnknownSystem is returned, wrapped, for a system ID not in the catalog.
var ErrUnknownSystem = errors.New("unknown system")

// MissingOptionsError reports required settings, such as API keys, that a
// system's provider block leaves out.
type MissingOptionsError struct {
	System  string
	Options []string
}

func (e *MissingOptionsError) Error() string {
	return fmt.Sprintf("system %q needs %s", e.System, strings.Join(e.Options, " and "))
}

// EnvName is the environment variable that holds option for this system: the
// one in EnvNames, or else one named after the system, such as
// METRO_LISBOA_CLIENT_ID.
func (s System) EnvName(option string) string {
	if v := s.EnvNames[option]; v != "" {
		return v
	}
	return strings.ToUpper(strings.ReplaceAll(s.ID+"_"+option, "-", "_"))
}

// Identify says what the provider block called name reads: a catalog system,
// by its ID, or else a provider type. A block that sets neither `system` nor
// `type` is a GTFS feed when it gives a feed's address, then the catalog
// system it is named after, then the type it is named after.
func Identify(name string, settings map[string]any) (system, typ string) {
	if id, ok := settings["system"].(string); ok {
		return id, ""
	}
	if t, ok := settings["type"].(string); ok {
		return "", t
	}
	for _, k := range []string{"static_url", "realtime_urls"} {
		if _, ok := settings[k]; ok {
			return "", "gtfsrt"
		}
	}
	if _, ok := Get(name); ok {
		return name, ""
	}
	return "", name
}

// Resolve works out a provider block's type and options. What the block
// reads is as Identify says; a catalog system's settings are overlaid with
// the block's own.
func Resolve(name string, settings map[string]any) (typ string, opts Options, err error) {
	user := maps.Clone(settings)
	if user == nil {
		user = map[string]any{}
	}
	_, hasSystem := user["system"]
	typeName, hasType := user["type"]
	id, typ := Identify(name, user)
	delete(user, "system")
	delete(user, "type")

	if hasSystem && hasType {
		return "", nil, errors.New("set either system or type, not both")
	}
	if t, _ := typeName.(string); hasType && t == "" {
		return "", nil, errors.New("type must be a non-empty string")
	}
	if hasSystem || id != "" {
		sys, ok := Get(id)
		if !ok {
			return "", nil, unknownSystem(id)
		}
		merged := sys.Merge(user)
		if missing := sys.Missing(merged); len(missing) > 0 {
			return "", nil, &MissingOptionsError{System: id, Options: missing}
		}
		return sys.Provider, merged, nil
	}
	return typ, user, nil
}

// Options are one provider block's settings. They decode strictly, so a
// mistyped key is an error.
type Options map[string]any

// Decode decodes the options into v, which is usually a provider's Config.
func (o Options) Decode(v any) error {
	b, err := toml.Marshal(map[string]any(o))
	if err != nil {
		return fmt.Errorf("re-encode options: %w", err)
	}
	dec := toml.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			// Only key names: strict.String() quotes the offending lines,
			// whose values can hold secrets read from the environment.
			keys := make([]string, len(strict.Errors))
			for i, e := range strict.Errors {
				keys[i] = strings.Join(e.Key(), ".")
			}
			return fmt.Errorf("unknown setting %s", strings.Join(keys, ", "))
		}
		return err
	}
	return nil
}

// renamed maps the IDs systems had before v0.7 to their IDs now. Old IDs
// do not work, but their errors name the new one.
var renamed = map[string]string{
	"nyc-subway":                  "mta-subway",
	"boston-mbta":                 "mbta",
	"helsinki-hsl":                "hsl",
	"sf-bart":                     "bart",
	"lisbon-metro":                "metro-lisboa",
	"lisbon-carris-metropolitana": "carris-metropolitana",
}

// Renamed returns the ID now used by a system that id named before v0.7.
func Renamed(id string) (string, bool) {
	to, ok := renamed[id]
	return to, ok
}

func unknownSystem(id string) error {
	if to, ok := renamed[id]; ok {
		return fmt.Errorf("%w %q: it was renamed %q", ErrUnknownSystem, id, to)
	}
	return fmt.Errorf("%w %q", ErrUnknownSystem, id)
}

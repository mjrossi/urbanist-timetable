package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// File is a configuration file as written: ${NAME} references are not
// expanded, and nothing is validated. The zero value is an empty file.
type File struct {
	cfg     Config
	ignored []string
	// credits holds what the [providers] sections say about their data.
	credits map[string]SourceCredit
}

// Read decodes the file at path. The File is never nil: with an error it
// holds what could be decoded, so completion and suggestions work on a file
// with a mistake in it: everything beside an unknown key, and at least the
// names of boards and the provider blocks beside an invalid value.
func Read(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return &File{}, fmt.Errorf("config: %w", err)
	}
	return Decode(b)
}

// Decode decodes a file's contents, as Read does.
func Decode(b []byte) (*File, error) {
	f, err := decode(b)
	if f.cfg.ShowTimezone != nil {
		f.cfg.ShowTimezone = nil
		f.ignored = append(f.ignored, "show_timezone")
	}
	if cerr := f.takeCredits(); err == nil {
		err = cerr
	}
	return f, err
}

func decode(b []byte) (*File, error) {
	var f File
	dec := toml.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f.cfg); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return &f, unknownSettings(strict)
		}
		// Decoding stopped at the mistake. A syntax error stops this too,
		// and keeps what came before it.
		if names, ok := decodeNames(b); ok {
			f = names
		}
		var de *toml.DecodeError
		if errors.As(err, &de) {
			return &f, decodeError(de)
		}
		return &f, fmt.Errorf("config: %w", err)
	}
	return &f, nil
}

var wrongType = regexp.MustCompile(`^cannot decode TOML \w+ into .* of type (\S+)$`)

// decodeError says where a mistake is, and in the words of the file rather
// than of the program that reads it.
func decodeError(err *toml.DecodeError) error {
	line, _ := err.Position()
	msg := strings.TrimPrefix(err.Error(), "toml: ")
	if m := wrongType.FindStringSubmatch(msg); m != nil {
		switch typ := m[1]; {
		case typ == "string":
			msg = "put the value in quotes"
		case typ == "bool":
			msg = "give true or false, without quotes"
		case strings.HasPrefix(typ, "int"):
			msg = "give a whole number, without quotes"
		case strings.HasSuffix(typ, ".DailyWindow"):
			msg = `give hours in quotes, such as "06:00-23:00"`
		case strings.HasSuffix(typ, ".Duration"):
			msg = `give a time with its unit, in quotes, such as "90s" or "5m"`
		case typ == "[]string":
			msg = `give a list, such as ["1", "2"]`
		}
	}
	if strings.Contains(msg, "strings cannot have new lines") {
		msg += ": is a closing quote missing?"
	}
	if key := strings.Join(err.Key(), "."); key != "" {
		msg = key + ": " + msg
	}
	return fmt.Errorf("config: line %d: %s", line, msg)
}

// unknownSettings names the settings in err. Its own text quotes the lines
// around them, which can hold a password.
func unknownSettings(err *toml.StrictMissingError) error {
	errs := make([]error, len(err.Errors))
	for i, e := range err.Errors {
		line, _ := e.Position()
		errs[i] = fmt.Errorf("config: line %d: unknown setting %s", line, strings.Join(e.Key(), "."))
	}
	return errors.Join(errs...)
}

// decodeNames reads only the boards' names and the provider blocks.
func decodeNames(b []byte) (File, bool) {
	var names struct {
		Providers map[string]map[string]any `toml:"providers"`
		Boards    []struct {
			Name string `toml:"name"`
		} `toml:"boards"`
	}
	if err := toml.Unmarshal(b, &names); err != nil {
		return File{}, false
	}
	f := File{cfg: Config{Providers: names.Providers}}
	for _, b := range names.Boards {
		f.cfg.Boards = append(f.cfg.Boards, Board{Name: b.Name})
	}
	return f, true
}

// BoardNames lists the named boards, in file order.
func (f *File) BoardNames() []string {
	var names []string
	for _, b := range f.cfg.Boards {
		if b.Name != "" {
			names = append(names, b.Name)
		}
	}
	return names
}

// Blocks holds the settings of each [providers.NAME] block. Callers must
// not change them.
func (f *File) Blocks() map[string]map[string]any { return f.cfg.Providers }

// BlockFor names a block that reads the same system as settings, a generated
// block: the same catalog system, or the same schedule or feed. Blocks
// written by hand in another way are not found. With all, for settings that a
// person gave, the block must also read every feed in them, with that key.
func (f *File) BlockFor(settings map[string]any, all bool) (string, bool) {
	for _, name := range slices.Sorted(maps.Keys(f.cfg.Providers)) {
		block := f.cfg.Providers[name]
		if all && readsAll(name, block, settings) || !all && sameSystem(name, block, settings) {
			return name, true
		}
	}
	return "", false
}

// readsAll reports whether the block a reads the feeds in b, and has any key
// settings in b.
func readsAll(name string, a, b map[string]any) bool {
	sysA, typA := catalog.Identify(name, a)
	sysB, typB := catalog.Identify("", b)
	if sysA != sysB || typA != typB {
		return false
	}
	for k, v := range b {
		switch k {
		case "type":
		case "realtime_urls":
			has, _ := a[k].([]any)
			want, _ := v.([]any)
			if slices.ContainsFunc(want, func(u any) bool { return !slices.Contains(has, u) }) {
				return false
			}
		default:
			if !reflect.DeepEqual(a[k], v) {
				return false
			}
		}
	}
	return true
}

func sameSystem(name string, a, b map[string]any) bool {
	sysA, typA := catalog.Identify(name, a)
	sysB, typB := catalog.Identify("", b)
	if sysA != sysB || typA != typB {
		return false
	}
	if sysB != "" {
		return true
	}
	for _, k := range []string{"static_url", "feed"} {
		if v, ok := b[k].(string); ok && v != "" {
			return a[k] == v
		}
	}
	return a["static_url"] == nil && b["realtime_urls"] != nil && reflect.DeepEqual(a["realtime_urls"], b["realtime_urls"])
}

// HasClock reports whether the file sets a clock's address.
func (f *File) HasClock() bool { return f.cfg.Clock.URL != "" }

// LongWaits returns the file's long_waits, so that a query that uses no
// board follows it too.
func (f *File) LongWaits() (LongWaits, error) {
	if err := f.cfg.LongWaits.Validate(); err != nil {
		return "", fmt.Errorf("config: long_waits: %w", err)
	}
	return f.cfg.LongWaits, nil
}

// Ignored names the settings in the file that no longer do anything.
func (f *File) Ignored() []string { return f.ignored }

// Provider returns the settings of the [providers.NAME] block, with its
// ${NAME} references expanded and any keys its system needs read from the
// environment. Only that block is read, so a missing variable or a mistake
// elsewhere does not stop a query. found is false when there is no such
// block.
func (f *File) Provider(name string) (settings map[string]any, found bool, err error) {
	raw, found := f.cfg.Providers[name]
	if !found {
		return nil, false, nil
	}
	missing := map[string]bool{}
	settings = withKeys(name, raw, false, os.LookupEnv, missing)
	settings = expandTable(settings, expander(os.LookupEnv, missing))
	if err := missingError(missing); err != nil {
		return nil, false, fmt.Errorf("config: providers.%s: %w", name, err)
	}
	return settings, true, nil
}

// Config expands and validates the whole file. ${NAME} references in the
// clock and provider settings are replaced with environment variables
// through lookup, so secrets can stay out of the file.
func (f *File) Config(lookup func(string) (string, bool)) (*Config, error) {
	c := f.cfg
	// Validation fills in defaults, which must not show in f.
	c.Boards = slices.Clone(c.Boards)
	if err := c.fillStops(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	missing := map[string]bool{}
	unresolved := c.resolveSystems(lookup, missing)
	c.expandEnv(lookup, missing)
	if err := missingError(missing); err != nil {
		return nil, fmt.Errorf("config: %w", errors.Join(unresolved, err))
	}
	if err := errors.Join(unresolved, c.validate()); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &c, nil
}

// ConfigWithoutKeys is Config for a query that can do without some systems:
// variables that are not set are no error. missing lists them for each
// [providers] section that lacks any, whose settings are left unexpanded. The
// clock's settings are not usable.
func (f *File) ConfigWithoutKeys(lookup func(string) (string, bool)) (cfg *Config, missing map[string][]string, err error) {
	cfg, err = f.Config(func(name string) (string, bool) {
		if v, _ := lookup(name); v != "" {
			return v, true
		}
		return "x", true
	})
	if err != nil {
		return nil, nil, err
	}
	missing = map[string][]string{}
	for name := range cfg.Providers {
		raw, written := f.cfg.Providers[name]
		if !written {
			raw = map[string]any{"system": name}
		}
		unset := map[string]bool{}
		settings := withKeys(name, raw, !written, lookup, unset)
		expanded := expandTable(settings, expander(lookup, unset))
		if len(unset) > 0 {
			missing[name] = slices.Sorted(maps.Keys(unset))
			cfg.Providers[name] = settings
			continue
		}
		cfg.Providers[name] = expanded
	}
	return cfg, missing, nil
}

// ConfigForClock is ConfigWithoutKeys with usable settings for the clock: a
// variable that those need is an error when it is not set.
func (f *File) ConfigForClock(lookup func(string) (string, bool)) (cfg *Config, missing map[string][]string, err error) {
	lacking := map[string]bool{}
	clock := f.cfg.Clock
	clock.expand(expander(lookup, lacking))
	if err := missingError(lacking); err != nil {
		return nil, nil, fmt.Errorf("config: %w", err)
	}
	cfg, missing, err = f.ConfigWithoutKeys(lookup)
	if err != nil {
		return nil, nil, err
	}
	// Variables that are set but empty have a stand-in there.
	cfg.Clock.Username, cfg.Clock.Password = clock.Username, clock.Password
	if clock.URL == "" {
		cfg.Clock.URL = ""
	}
	return cfg, missing, nil
}

// Parse decodes, expands and validates a file's contents.
func Parse(b []byte, lookup func(string) (string, bool)) (*Config, error) {
	f, err := Decode(b)
	if err != nil {
		return nil, err
	}
	return f.Config(lookup)
}

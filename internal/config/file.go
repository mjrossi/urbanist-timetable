package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// File is a configuration file as written: ${NAME} references are not
// expanded, and nothing is validated. The zero value is an empty file.
type File struct{ cfg Config }

// Read decodes the file at path. The File is never nil: with an error it
// holds what could be decoded, which is everything when the only mistake is
// an unknown key, so completion and suggestions work on a file with one.
func Read(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return &File{}, fmt.Errorf("config: %w", err)
	}
	return Decode(b)
}

// Decode decodes a file's contents, as Read does.
func Decode(b []byte) (*File, error) {
	var f File
	dec := toml.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f.cfg); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return &f, fmt.Errorf("config: %s", strict.String())
		}
		var de *toml.DecodeError
		if errors.As(err, &de) && len(de.Key()) > 0 {
			return &f, fmt.Errorf("config: %s: %w", strings.Join(de.Key(), "."), err)
		}
		return &f, fmt.Errorf("config: %w", err)
	}
	return &f, nil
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

// BlockFor names a block that reads the same system as settings: by the key
// that says which system a generated block reads. Blocks written by hand in
// another way are not found.
func (f *File) BlockFor(settings map[string]any) (string, bool) {
	for _, name := range slices.Sorted(maps.Keys(f.cfg.Providers)) {
		if sameSystem(f.cfg.Providers[name], settings) {
			return name, true
		}
	}
	return "", false
}

func sameSystem(a, b map[string]any) bool {
	if a["type"] != b["type"] {
		return false
	}
	for _, k := range []string{"system", "static_url", "feed"} {
		if v, ok := b[k].(string); ok && v != "" {
			return a[k] == v
		}
	}
	return false
}

// HasClock reports whether the file sets a clock's address.
func (f *File) HasClock() bool { return f.cfg.Clock.URL != "" }

// Provider returns the settings of the [providers.NAME] block, expanding
// ${NAME} references in that block only, so a missing variable or a mistake
// elsewhere does not stop a query. found is false when there is no such
// block.
func (f *File) Provider(name string) (settings map[string]any, found bool, err error) {
	raw, found := f.cfg.Providers[name]
	if !found {
		return nil, false, nil
	}
	missing := map[string]bool{}
	settings = expandTable(raw, expander(os.LookupEnv, missing))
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
	if err := c.expandEnv(lookup); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &c, nil
}

// Load reads, expands and validates the file at path.
func Load(path string) (*Config, error) {
	f, err := Read(path)
	if err != nil {
		return nil, err
	}
	return f.Config(os.LookupEnv)
}

// Parse decodes, expands and validates a file's contents.
func Parse(b []byte, lookup func(string) (string, bool)) (*Config, error) {
	f, err := Decode(b)
	if err != nil {
		return nil, err
	}
	return f.Config(lookup)
}

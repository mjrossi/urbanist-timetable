// Package config loads and validates the TOML configuration file.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// Defaults applied to boards that leave a field out.
const (
	DefaultPollInterval = 60 * time.Second
	DefaultWindow       = 90 * time.Minute
	DefaultPerRow       = 3
	DefaultMaxStale     = 10 * time.Minute
	// MinPollInterval protects upstream APIs from a typo like "5s".
	MinPollInterval = 15 * time.Second
)

// Config is the whole file.
type Config struct {
	// Timezone is the IANA name for quiet hours, and for active hours on
	// boards that set none. Empty means the process's local zone (the TZ
	// environment variable in Docker).
	Timezone string `toml:"timezone"`
	// QuietHours is when the service hides every board and starts no other
	// requests; see Quiet.
	QuietHours DailyWindow               `toml:"quiet_hours"`
	Clock      Clock                     `toml:"clock"`
	Providers  map[string]map[string]any `toml:"providers"`
	Boards     []Board                   `toml:"boards"`

	location *time.Location
}

// Clock says how to reach the AWTRIX NG clock.
type Clock struct {
	URL      string `toml:"url"`
	Username string `toml:"username"`
	Password string `toml:"password"`
}

// Board is one set of departures, fed by one or more stops. On the clock it
// is one pushed app, named after the board.
type Board struct {
	// Name identifies the board, and is its app name on the clock.
	Name         string   `toml:"name"`
	PollInterval Duration `toml:"poll_interval"`
	Window       Duration `toml:"window"`
	// ActiveHours is when the board is polled and shown, not when the agency
	// runs. Unset means all day.
	ActiveHours DailyWindow `toml:"active_hours"`
	// Timezone is the IANA name for active hours; empty uses the top-level
	// timezone.
	Timezone string `toml:"timezone"`
	PerRow   int    `toml:"per_row"`
	// MaxStale is how long the last good data is reused while providers
	// fail.
	MaxStale Duration   `toml:"max_stale"`
	Stops    []Stop     `toml:"stops"`
	Clock    BoardClock `toml:"clock"`

	location *time.Location
}

// BoardClock is how a board appears on the clock: the [boards.clock] table.
type BoardClock struct {
	// Layout is "departure" (one line and direction, like a platform sign),
	// "rows" (one line and direction per row) or "grid" (up to four lines).
	Layout render.Layout `toml:"layout"`
	// Group is what a row stands for: "destination", "direction" or
	// "train".
	Group   render.Group `toml:"group"`
	MaxRows int          `toml:"max_rows"`
	// Lifetime is how long the clock keeps the app without a fresh push.
	// Defaults to three poll intervals.
	Lifetime Duration `toml:"lifetime"`
	// Duration is how long the app is shown per rotation; 0 uses the
	// clock's setting.
	Duration Duration `toml:"duration"`
	Font     string   `toml:"font"`
	// NameFont is the font for destination names; empty picks one that
	// draws the name's accents well.
	NameFont  string `toml:"name_font"`
	EmptyText string `toml:"empty_text"`
	// NextText comes before the next departure's time when nothing
	// departs in the window.
	NextText string `toml:"next_text"`
	// Overflow is "scroll" or "clip" for names wider than their box.
	Overflow render.Overflow `toml:"overflow"`
	// Labels maps headsigns to shorter display names.
	Labels map[string]string `toml:"labels"`
}

// Render returns the renderer options for the board, with the renderer's
// defaults for anything left unset.
func (c BoardClock) Render() render.Options { return c.options().WithDefaults() }

// options is the board's renderer options as written, which validation
// needs: defaults would replace an invalid max_rows before it is checked.
func (c BoardClock) options() render.Options {
	return render.Options{
		Layout:    c.Layout,
		Group:     c.Group,
		MaxRows:   c.MaxRows,
		Labels:    c.Labels,
		Overflow:  c.Overflow,
		Font:      c.Font,
		NameFont:  c.NameFont,
		EmptyText: c.EmptyText,
		NextText:  c.NextText,
	}
}

// Active reports whether t, in the board's location, is in its active hours.
func (b Board) Active(t time.Time) bool {
	return !b.ActiveHours.IsSet() || b.ActiveHours.Contains(t)
}

// Location is the board's resolved time zone.
func (b Board) Location() *time.Location { return orLocal(b.location) }

func orLocal(loc *time.Location) *time.Location {
	if loc == nil {
		return time.Local
	}
	return loc
}

// Stop is one stop on a board and the filters applied to it.
type Stop struct {
	Provider  string   `toml:"provider"`
	Stop      string   `toml:"stop"`
	Lines     []string `toml:"lines"`
	Headsigns []string `toml:"headsigns"`
	// Directions keeps the departures in these directions, as the provider
	// names them, such as "Westbound".
	Directions []string `toml:"directions"`
	// MinLead hides departures sooner than this, such as the walk to the
	// stop.
	MinLead Duration `toml:"min_lead"`
	// KeepCanceled shows canceled trips, struck through, instead of
	// dropping them.
	KeepCanceled bool `toml:"keep_canceled"`
	// Fallback stands in for the stop while it has no usable data.
	Fallback *StopFallback `toml:"fallback"`
}

// StopFallback is a second source for a stop, such as its schedule from
// another provider. Its filters are its own because sources name lines and
// directions differently.
type StopFallback struct {
	Provider   string   `toml:"provider"`
	Stop       string   `toml:"stop"`
	Lines      []string `toml:"lines"`
	Headsigns  []string `toml:"headsigns"`
	Directions []string `toml:"directions"`
}

// FallbackFilter returns the filter for the stop's fallback: its own
// lines, headsigns and directions, with the stop's min_lead and
// keep_canceled. It is the zero filter when there is no fallback.
func (s Stop) FallbackFilter() transit.Filter {
	if s.Fallback == nil {
		return transit.Filter{}
	}
	return transit.Filter{
		Lines:        s.Fallback.Lines,
		Headsigns:    s.Fallback.Headsigns,
		Directions:   s.Fallback.Directions,
		MinLead:      s.MinLead.D(),
		KeepCanceled: s.KeepCanceled,
	}
}

// Filter returns the transit filter for the stop.
func (s Stop) Filter() transit.Filter {
	return transit.Filter{
		Lines:        s.Lines,
		Headsigns:    s.Headsigns,
		Directions:   s.Directions,
		MinLead:      s.MinLead.D(),
		KeepCanceled: s.KeepCanceled,
	}
}

// Quiet reports whether t is in the quiet hours, which follow the top-level
// time zone even for boards with their own.
func (c *Config) Quiet(t time.Time) bool {
	return c.QuietHours.IsSet() && c.QuietHours.Contains(t.In(c.Location()))
}

// Location is the resolved time zone.
func (c *Config) Location() *time.Location { return orLocal(c.location) }

// DefaultPath is where the configuration lives unless --config says
// otherwise: $XDG_CONFIG_HOME/urbanist-timetable/config.toml, else
// ~/.config/urbanist-timetable/config.toml. A file in the working
// directory is not the default, because config.toml is a common name.
func DefaultPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "config.toml"
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "urbanist-timetable", "config.toml")
}

// LoadProvider reads the [providers.NAME] block from the file at path,
// expanding ${NAME} references in that block only, so a missing variable or
// a mistake elsewhere does not stop a query. found is false when the file or
// the block does not exist.
func LoadProvider(path, name string) (settings map[string]any, found bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("config: %w", err)
	}
	c, err := decode(b)
	if err != nil {
		return nil, false, err
	}
	settings, found = c.Providers[name]
	if !found {
		return nil, false, nil
	}
	missing := map[string]bool{}
	expandAny(settings, expander(os.LookupEnv, missing))
	if err := missingError(missing); err != nil {
		return nil, false, fmt.Errorf("config: providers.%s: %w", name, err)
	}
	return settings, true, nil
}

// ExpandSettings expands ${NAME} references in a provider block's settings
// from the environment, as LoadProvider does, for blocks that come from
// elsewhere than the file. Only the names in allowed are read: such a block
// is built from data the user did not write, and any other reference could
// carry an unrelated secret to the data's chosen host. name labels errors.
func ExpandSettings(name string, settings map[string]any, allowed []string) (map[string]any, error) {
	missing := map[string]bool{}
	var refused []string
	lookup := func(v string) (string, bool) {
		if !slices.Contains(allowed, v) {
			refused = append(refused, v)
			return "", false
		}
		return os.LookupEnv(v)
	}
	expandAny(settings, expander(lookup, missing))
	if len(refused) > 0 {
		return nil, fmt.Errorf("%s: refusing to read %s from the environment", name, strings.Join(slices.Compact(slices.Sorted(slices.Values(refused))), ", "))
	}
	if err := missingError(missing); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return settings, nil
}

// Names lists the board names and provider block names in the file at
// path, without expanding or validating it, for shell completion and
// suggestions. It returns nothing when the file cannot be read or decoded.
func Names(path string) (boards, providers []string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	var c struct {
		Providers map[string]any `toml:"providers"`
		Boards    []struct {
			Name string `toml:"name"`
		} `toml:"boards"`
	}
	if toml.Unmarshal(b, &c) != nil {
		return nil, nil
	}
	for _, b := range c.Boards {
		if b.Name != "" {
			boards = append(boards, b.Name)
		}
	}
	providers = slices.Sorted(maps.Keys(c.Providers))
	return boards, providers
}

// Outline is what a file holds before ${NAME} references are expanded: its
// provider blocks as written, its board names, and whether it sets a clock.
type Outline struct {
	Providers map[string]map[string]any
	Boards    []string
	Clock     bool
}

// ReadOutline decodes a configuration strictly, without expanding or
// validating it.
func ReadOutline(b []byte) (Outline, error) {
	c, err := decode(b)
	if err != nil {
		return Outline{}, err
	}
	o := Outline{Providers: c.Providers, Clock: c.Clock.URL != ""}
	for _, b := range c.Boards {
		o.Boards = append(o.Boards, b.Name)
	}
	return o, nil
}

// Load reads, expands and validates the file at path.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return Parse(b, os.LookupEnv)
}

// Parse decodes and validates a configuration. ${NAME} references in the
// clock and provider settings are replaced with environment variables
// through lookup, so secrets can stay out of the file.
func Parse(b []byte, lookup func(string) (string, bool)) (*Config, error) {
	c, err := decode(b)
	if err != nil {
		return nil, err
	}
	if err := c.expandEnv(lookup); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return c, nil
}

// decode reads a configuration strictly, without expanding or validating it.
func decode(b []byte) (*Config, error) {
	var c Config
	dec := toml.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return nil, fmt.Errorf("config: %s", strict.String())
		}
		var de *toml.DecodeError
		if errors.As(err, &de) && len(de.Key()) > 0 {
			return nil, fmt.Errorf("config: %s: %w", strings.Join(de.Key(), "."), err)
		}
		return nil, fmt.Errorf("config: %w", err)
	}
	return &c, nil
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv works on decoded values rather than the raw file so that
// references in comments are left alone and values need no TOML escaping.
func (c *Config) expandEnv(lookup func(string) (string, bool)) error {
	missing := map[string]bool{}
	expand := expander(lookup, missing)
	c.Clock.URL = expand(c.Clock.URL)
	c.Clock.Username = expand(c.Clock.Username)
	c.Clock.Password = expand(c.Clock.Password)
	for _, opts := range c.Providers {
		expandAny(opts, expand)
	}
	return missingError(missing)
}

// expander replaces ${NAME} references through lookup, recording the names
// it cannot find in missing.
func expander(lookup func(string) (string, bool), missing map[string]bool) func(string) string {
	return func(s string) string {
		return envRef.ReplaceAllStringFunc(s, func(m string) string {
			name := envRef.FindStringSubmatch(m)[1]
			v, ok := lookup(name)
			if !ok {
				missing[name] = true
				return m
			}
			return v
		})
	}
}

func missingError(missing map[string]bool) error {
	if len(missing) == 0 {
		return nil
	}
	names := slices.Sorted(maps.Keys(missing))
	return fmt.Errorf("environment variables not set: %s", strings.Join(names, ", "))
}

// expandAny expands strings in v, updating maps and slices in place.
func expandAny(v any, expand func(string) string) any {
	switch x := v.(type) {
	case string:
		return expand(x)
	case map[string]any:
		for k, e := range x {
			x[k] = expandAny(e, expand)
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = expandAny(e, expand)
		}
		return x
	default:
		return v
	}
}

func (c *Config) validate() error {
	var errs []error
	if c.Timezone != "" {
		loc, err := time.LoadLocation(c.Timezone)
		if err != nil {
			errs = append(errs, fmt.Errorf("timezone: %w", err))
		} else {
			c.location = loc
		}
	}
	if err := c.QuietHours.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("quiet_hours: %w", err))
	}
	for name, raw := range c.Providers {
		if _, _, err := catalog.Resolve(name, raw); err != nil {
			errs = append(errs, fmt.Errorf("providers.%s: %w", name, err))
		}
	}
	seen := map[string]bool{}
	for i := range c.Boards {
		b := &c.Boards[i]
		b.applyDefaults()
		b.location = c.Location()
		if b.Timezone != "" {
			loc, err := time.LoadLocation(b.Timezone)
			if err != nil {
				errs = append(errs, fmt.Errorf("boards[%d] (%s): timezone: %w", i, b.Name, err))
			} else {
				b.location = loc
			}
		}
		if err := b.validate(c.Providers); err != nil {
			errs = append(errs, fmt.Errorf("boards[%d] (%s): %w", i, b.Name, err))
		}
		if seen[b.Name] {
			errs = append(errs, fmt.Errorf("boards[%d]: duplicate name %q", i, b.Name))
		}
		seen[b.Name] = true
	}
	return errors.Join(errs...)
}

// RequireClock reports what the clock commands need and the configuration
// lacks: the clock's URL and at least one board.
func (c *Config) RequireClock() error {
	var errs []error
	if c.Clock.URL == "" {
		errs = append(errs, errors.New("clock.url is required"))
	}
	if len(c.Boards) == 0 {
		errs = append(errs, errors.New("at least one [[boards]] entry is required"))
	}
	return errors.Join(errs...)
}

func (b *Board) applyDefaults() {
	if b.PollInterval == 0 {
		b.PollInterval = Duration(DefaultPollInterval)
	}
	if b.Window == 0 {
		b.Window = Duration(DefaultWindow)
	}
	if b.PerRow == 0 {
		b.PerRow = DefaultPerRow
	}
	if b.Clock.Lifetime == 0 {
		b.Clock.Lifetime = 3 * b.PollInterval
	}
	if b.MaxStale == 0 {
		b.MaxStale = Duration(DefaultMaxStale)
	}
}

func (b *Board) validate(providers map[string]map[string]any) error {
	var errs []error
	if !awtrix.ValidAppName(b.Name) {
		errs = append(errs, fmt.Errorf("name %q must be 1-32 letters, digits, - or _", b.Name))
	}
	if err := b.ActiveHours.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("active_hours: %w", err))
	}
	if b.PollInterval.D() < MinPollInterval {
		errs = append(errs, fmt.Errorf("poll_interval must be at least %s", MinPollInterval))
	}
	if b.Clock.Lifetime < b.PollInterval {
		errs = append(errs, errors.New("clock.lifetime must be at least poll_interval, or the app expires between pushes"))
	}
	if err := b.Clock.options().Validate(); err != nil {
		errs = append(errs, fmt.Errorf("clock: %w", err))
	}
	if b.PerRow < 0 {
		errs = append(errs, errors.New("per_row must not be negative"))
	}
	if b.Window < 0 || b.MaxStale < 0 || b.Clock.Duration < 0 {
		errs = append(errs, errors.New("durations must not be negative"))
	}
	if len(b.Stops) == 0 {
		errs = append(errs, errors.New("at least one [[boards.stops]] entry is required"))
	}
	for j, s := range b.Stops {
		if s.Provider == "" || s.Stop == "" {
			errs = append(errs, fmt.Errorf("stops[%d]: provider and stop are required", j))
			continue
		}
		if _, ok := providers[s.Provider]; !ok {
			errs = append(errs, fmt.Errorf("stops[%d]: no [providers.%s] section", j, s.Provider))
		}
		if s.MinLead < 0 {
			errs = append(errs, fmt.Errorf("stops[%d]: min_lead must not be negative", j))
		}
		if fb := s.Fallback; fb != nil {
			if fb.Provider == "" || fb.Stop == "" {
				errs = append(errs, fmt.Errorf("stops[%d].fallback: provider and stop are required", j))
			} else if _, ok := providers[fb.Provider]; !ok {
				errs = append(errs, fmt.Errorf("stops[%d].fallback: no [providers.%s] section", j, fb.Provider))
			} else if fb.Provider == s.Provider && fb.Stop == s.Stop {
				errs = append(errs, fmt.Errorf("stops[%d].fallback: is the stop itself", j))
			}
		}
	}
	return errors.Join(errs...)
}

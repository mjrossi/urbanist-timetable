// Package config loads and validates the TOML configuration file.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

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
	// LongWaits is for the terminal; the clock's layouts have their own way.
	LongWaits LongWaits `toml:"long_waits"`
	// ShowTimezone is a setting of v0.12 that does nothing now: a decoded
	// file never has it, and File.Ignored names it.
	ShowTimezone *bool                     `toml:"show_timezone"`
	Clock        Clock                     `toml:"clock"`
	Providers    map[string]map[string]any `toml:"providers"`
	Boards       []Board                   `toml:"boards"`

	location *time.Location
}

// Clock says how to reach the AWTRIX NG clock, and holds the settings that
// apply to every board on it.
type Clock struct {
	URL      string `toml:"url"`
	Username string `toml:"username"`
	Password string `toml:"password"`
	// Timezone is the IANA name for quiet hours, and for active hours and
	// the time of the next departure on boards that set none. Empty means
	// the process's local zone (the TZ environment variable in Docker).
	Timezone string `toml:"timezone"`
	// QuietHours is when the service hides every board and starts no other
	// requests; see Quiet.
	QuietHours DailyWindow `toml:"quiet_hours"`
}

// Board is one set of departures, fed by one or more stops. On the clock it
// is one pushed app, named after the board.
type Board struct {
	// Name identifies the board, and is its app name on the clock.
	Name   string   `toml:"name"`
	Window Duration `toml:"window"`
	PerRow int      `toml:"per_row"`
	// Stop holds the settings of a board's only stop, written on the board
	// itself. Its System is also the default for the entries in Stops.
	// File.Config moves it into Stops.
	Stop
	Stops []Stop     `toml:"stops"`
	Clock BoardClock `toml:"clock"`

	location *time.Location
	// listed is set when the stops are written as [[boards.stops]], for
	// error messages.
	listed bool
}

// BoardClock is how a board appears on the clock: the [boards.clock] table.
type BoardClock struct {
	// Show puts the board on the clock. File.Config sets it, to true when it
	// is left out; the web app and the terminal show the board either way.
	Show         *bool    `toml:"show"`
	PollInterval Duration `toml:"poll_interval"`
	// ActiveHours is when the board is polled and shown, not when the agency
	// runs. Unset means all day.
	ActiveHours DailyWindow `toml:"active_hours"`
	// Timezone is the IANA name for active hours and the time of the next
	// departure; empty uses the [clock] table's.
	Timezone string `toml:"timezone"`
	// KeepOldFor is how long the last good data is reused while providers
	// fail.
	KeepOldFor Duration `toml:"keep_old_for"`
	// Layout is "departure" (one line and direction, like a platform sign),
	// "rows" (one line and direction per row) or "grid" (up to four lines).
	Layout render.Layout `toml:"layout"`
	// Group is what a row stands for: "destination", "direction" or
	// "train".
	Group   render.Group `toml:"group"`
	MaxRows int          `toml:"max_rows"`
	// RemoveAfter is how long the clock keeps the app without a fresh push.
	// Defaults to three poll intervals.
	RemoveAfter Duration `toml:"remove_after"`
	// ShowFor is how long the app is shown per rotation; 0 uses the
	// clock's setting.
	ShowFor Duration `toml:"show_for"`
	Font    string   `toml:"font"`
	// NameFont is the font for destination names; empty picks one that
	// draws the name's accents well.
	NameFont  string `toml:"name_font"`
	EmptyText string `toml:"empty_text"`
	// NextText comes before the next departure's time when nothing
	// departs in the window.
	NextText string `toml:"next_text"`
	// Overflow is "scroll" or "clip" for names wider than their box.
	Overflow render.Overflow `toml:"overflow"`
	// Labels maps destinations to shorter display names.
	Labels map[string]string `toml:"labels"`
}

// Shown reports whether the board is for the clock at all.
func (c BoardClock) Shown() bool { return c.Show == nil || *c.Show }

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
	return !b.Clock.ActiveHours.IsSet() || b.Clock.ActiveHours.Contains(t)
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
	// System names a [providers] section or a verified system.
	System       string   `toml:"system"`
	ID           string   `toml:"stop"`
	Lines        []string `toml:"lines"`
	Destinations []string `toml:"destinations"`
	// Directions keeps the departures in these directions, as the provider
	// names them, such as "Westbound".
	Directions []string `toml:"directions"`
	// WalkTime is the walk to the stop: departures sooner than this are
	// hidden.
	WalkTime Duration `toml:"walk_time"`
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
	System       string   `toml:"system"`
	ID           string   `toml:"stop"`
	Lines        []string `toml:"lines"`
	Destinations []string `toml:"destinations"`
	Directions   []string `toml:"directions"`
}

// FallbackFilter returns the filter for the stop's fallback: its own
// lines, destinations and directions, with the stop's walk_time and
// keep_canceled. It is the zero filter when there is no fallback.
func (s Stop) FallbackFilter() transit.Filter {
	if s.Fallback == nil {
		return transit.Filter{}
	}
	return transit.Filter{
		Lines:        s.Fallback.Lines,
		Headsigns:    s.Fallback.Destinations,
		Directions:   s.Fallback.Directions,
		MinLead:      s.WalkTime.D(),
		KeepCanceled: s.KeepCanceled,
	}
}

// Filter returns the transit filter for the stop.
func (s Stop) Filter() transit.Filter {
	return transit.Filter{
		Lines:        s.Lines,
		Headsigns:    s.Destinations,
		Directions:   s.Directions,
		MinLead:      s.WalkTime.D(),
		KeepCanceled: s.KeepCanceled,
	}
}

// Quiet reports whether t is in the quiet hours, which follow the [clock]
// time zone even for boards with their own.
func (c *Config) Quiet(t time.Time) bool {
	return c.Clock.QuietHours.IsSet() && c.Clock.QuietHours.Contains(t.In(c.Location()))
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

// Lookup finds a variable, such as an agency's key, as os.LookupEnv does.
type Lookup = func(name string) (string, bool)

// ExpandSettings expands ${NAME} references in a provider block's settings
// through lookup, as File.Provider does, for blocks that come from
// elsewhere than the file. Only the names in allowed are read: such a block
// is built from data the user did not write, and any other reference could
// carry an unrelated secret to the data's chosen host. name labels errors.
func ExpandSettings(name string, settings map[string]any, allowed []string, lookup Lookup) (map[string]any, error) {
	missing := map[string]bool{}
	var refused []string
	checked := func(v string) (string, bool) {
		if !slices.Contains(allowed, v) {
			refused = append(refused, v)
			return "", false
		}
		return lookup(v)
	}
	settings = expandTable(settings, expander(checked, missing))
	if len(refused) > 0 {
		return nil, fmt.Errorf("%s: refusing to read %s from the environment", name, strings.Join(slices.Compact(slices.Sorted(slices.Values(refused))), ", "))
	}
	if err := missingError(missing); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return settings, nil
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv works on decoded values rather than the raw file so that
// references in comments are left alone and values need no TOML escaping.
func (c *Config) expandEnv(lookup func(string) (string, bool), missing map[string]bool) {
	expand := expander(lookup, missing)
	c.Clock.expand(expand)
	blocks := make(map[string]map[string]any, len(c.Providers))
	for name, settings := range c.Providers {
		blocks[name] = expandTable(settings, expand)
	}
	c.Providers = blocks
}

func (c *Clock) expand(expand func(string) string) {
	c.URL, c.Username, c.Password = expand(c.URL), expand(c.Username), expand(c.Password)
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
	return &MissingEnvError{Names: slices.Sorted(maps.Keys(missing))}
}

// MissingEnvError lists variables that ${NAME} references name and the
// environment lacks.
type MissingEnvError struct{ Names []string }

func (e *MissingEnvError) Error() string {
	return "environment variables not set: " + strings.Join(e.Names, ", ")
}

// expandTable returns a copy of m with every string in it expanded.
func expandTable(m map[string]any, expand func(string) string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = expandAny(v, expand)
	}
	return out
}

func expandAny(v any, expand func(string) string) any {
	switch x := v.(type) {
	case string:
		return expand(x)
	case map[string]any:
		return expandTable(x, expand)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = expandAny(e, expand)
		}
		return out
	default:
		return v
	}
}

// fillStops moves each board's own stop into Stops and gives every stop its
// system. It works on copies, as c shares its boards' stops with the File.
func (c *Config) fillStops() error {
	var errs []error
	for i := range c.Boards {
		if err := c.Boards[i].fillStops(); err != nil {
			errs = append(errs, boardError(i, c.Boards[i], err))
		}
	}
	return errors.Join(errs...)
}

func (b *Board) fillStops() error {
	own := b.Stop
	b.Stop = Stop{}
	b.listed = len(b.Stops) > 0
	if !b.listed {
		b.Stops = []Stop{own}
		return nil
	}
	if keys := own.keys(); len(keys) > 0 {
		return fmt.Errorf("%s: set them in each [[boards.stops]] entry", strings.Join(keys, ", "))
	}
	b.Stops = slices.Clone(b.Stops)
	for i := range b.Stops {
		b.Stops[i].System = cmp.Or(b.Stops[i].System, own.System)
	}
	return nil
}

// keys names the settings of s that belong to one stop, so not its system.
func (s Stop) keys() []string {
	var keys []string
	for _, k := range []struct {
		name string
		set  bool
	}{
		{"stop", s.ID != ""},
		{"lines", len(s.Lines) > 0},
		{"destinations", len(s.Destinations) > 0},
		{"directions", len(s.Directions) > 0},
		{"walk_time", s.WalkTime != 0},
		{"keep_canceled", s.KeepCanceled},
		{"fallback", s.Fallback != nil},
	} {
		if k.set {
			keys = append(keys, k.name)
		}
	}
	return keys
}

func boardError(i int, b Board, err error) error {
	return fmt.Errorf("boards[%d] (%s): %w", i, b.Name, err)
}

func (c *Config) validate() error {
	var errs []error
	if c.Clock.Timezone != "" {
		loc, err := time.LoadLocation(c.Clock.Timezone)
		if err != nil {
			errs = append(errs, fmt.Errorf("clock.timezone: %w", err))
		} else {
			c.location = loc
		}
	}
	if err := c.Clock.QuietHours.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("clock.quiet_hours: %w", err))
	}
	if err := c.LongWaits.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("long_waits: %w", err))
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
		if b.Clock.Timezone != "" {
			loc, err := time.LoadLocation(b.Clock.Timezone)
			if err != nil {
				errs = append(errs, boardError(i, *b, fmt.Errorf("clock.timezone: %w", err)))
			} else {
				b.location = loc
			}
		}
		if err := b.validate(); err != nil {
			errs = append(errs, boardError(i, *b, err))
		}
		if seen[b.Name] {
			errs = append(errs, fmt.Errorf("boards[%d]: duplicate name %q", i, b.Name))
		}
		seen[b.Name] = true
	}
	return errors.Join(errs...)
}

// OnClock returns the configuration without the boards that are kept off the
// clock.
func (c *Config) OnClock() *Config {
	out := *c
	out.Boards = slices.DeleteFunc(slices.Clone(c.Boards), func(b Board) bool { return !b.Clock.Shown() })
	return &out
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
	} else if len(c.OnClock().Boards) == 0 {
		errs = append(errs, errors.New("every board has clock.show = false, so there is none for the clock"))
	}
	return errors.Join(errs...)
}

func (b *Board) applyDefaults() {
	if b.Clock.Show == nil {
		b.Clock.Show = new(true)
	}
	if b.Clock.PollInterval == 0 {
		b.Clock.PollInterval = Duration(DefaultPollInterval)
	}
	if b.Window == 0 {
		b.Window = Duration(DefaultWindow)
	}
	if b.PerRow == 0 {
		b.PerRow = DefaultPerRow
	}
	if b.Clock.RemoveAfter == 0 {
		b.Clock.RemoveAfter = 3 * b.Clock.PollInterval
	}
	if b.Clock.KeepOldFor == 0 {
		b.Clock.KeepOldFor = Duration(DefaultMaxStale)
	}
}

func (b *Board) validate() error {
	var errs []error
	if !awtrix.ValidAppName(b.Name) {
		errs = append(errs, fmt.Errorf("name %q must be 1-32 letters, digits, - or _", b.Name))
	}
	if err := b.Clock.ActiveHours.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("clock.active_hours: %w", err))
	}
	if b.Clock.PollInterval.D() < MinPollInterval {
		errs = append(errs, fmt.Errorf("clock.poll_interval must be at least %s", MinPollInterval))
	}
	if b.Clock.RemoveAfter < b.Clock.PollInterval {
		errs = append(errs, errors.New("clock.remove_after must be at least poll_interval, or the app expires between pushes"))
	}
	if err := b.Clock.options().Validate(); err != nil {
		errs = append(errs, fmt.Errorf("clock: %w", err))
	}
	if b.PerRow < 0 {
		errs = append(errs, errors.New("per_row must not be negative"))
	}
	if b.Window < 0 || b.Clock.KeepOldFor < 0 || b.Clock.ShowFor < 0 {
		errs = append(errs, errors.New("durations must not be negative"))
	}
	for _, d := range []struct {
		name  string
		value Duration
	}{{"window", b.Window}, {"clock.keep_old_for", b.Clock.KeepOldFor}, {"clock.show_for", b.Clock.ShowFor}} {
		if err := checkUnit(d.name, d.value); err != nil {
			errs = append(errs, err)
		}
	}
	for j, s := range b.Stops {
		for _, err := range s.validate() {
			errs = append(errs, fmt.Errorf("%s%w", b.stopLabel(j), err))
		}
	}
	return errors.Join(errs...)
}

// stopLabel says which stop an error is about, for a board that lists its
// stops.
func (b *Board) stopLabel(j int) string {
	if !b.listed {
		return ""
	}
	return fmt.Sprintf("stops[%d]: ", j)
}

// checkUnit reports a duration written as a bare number, which decodes as
// nanoseconds.
func checkUnit(name string, d Duration) error {
	if d > 0 && d.D() < time.Millisecond {
		return fmt.Errorf(`%s: give a time with its unit, in quotes, such as "90s" or "5m"`, name)
	}
	return nil
}

func (s Stop) validate() []error {
	if err := checkSource(s.System, s.ID); err != nil {
		return []error{err}
	}
	var errs []error
	if s.WalkTime < 0 {
		errs = append(errs, errors.New("walk_time must not be negative"))
	}
	if err := checkUnit("walk_time", s.WalkTime); err != nil {
		errs = append(errs, err)
	}
	if fb := s.Fallback; fb != nil {
		if err := checkSource(fb.System, fb.ID); err != nil {
			errs = append(errs, fmt.Errorf("fallback: %w", err))
		} else if fb.System == s.System && fb.ID == s.ID {
			errs = append(errs, errors.New("fallback: is the stop itself"))
		}
	}
	return errs
}

func checkSource(system, stop string) error {
	switch {
	case system == "" && stop == "":
		return errors.New("system and stop are required")
	case system == "":
		return errors.New("system is required")
	case stop == "":
		return errors.New("stop is required")
	}
	return nil
}

// Systems names the systems that b's stops and their fallbacks read.
func (b Board) Systems() []string {
	var out []string
	for _, s := range b.Stops {
		out = append(out, s.System)
		if s.Fallback != nil {
			out = append(out, s.Fallback.System)
		}
	}
	return out
}

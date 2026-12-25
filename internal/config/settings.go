package config

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
)

// Scope is what a setting applies to.
type Scope int

const (
	// ScopeFile settings are written once, for everything.
	ScopeFile Scope = iota
	// ScopeBoard settings are a board's.
	ScopeBoard
	// ScopeStop settings are one stop's: written on the board, or on each
	// entry of a board that lists its stops.
	ScopeStop
)

// Setting describes one setting for a person.
type Setting struct {
	// Key is relative to its scope, such as "clock.active_hours".
	Key   string
	Scope Scope
	// Help is one line on what it does.
	Help string
	// Default is the TOML value that leaving it out means. It is empty when
	// there is none, or when it depends on something else, which Help says.
	Default string
	// Choices are the values it can have, if only some are valid.
	Choices []string
}

// ClockOnly reports whether the setting affects nothing but the clock.
func (s Setting) ClockOnly() bool { return strings.HasPrefix(s.Key, clockTable) }

const clockTable = "clock."

// Settings lists every setting except the providers' own, which differ by
// provider, in the order a person would want to read them.
func Settings() []Setting {
	return []Setting{
		{
			Key: "long_waits", Default: `"time"`, Choices: []string{string(LongWaitsTime), string(LongWaitsMinutes)},
			Help: "How `departures` writes waits of an hour or more: the time, such as 13:04, or minutes.",
		},
		{
			Key: "show_timezone", Default: "false",
			Help: "Always name the time zone in `departures`, not only when it differs from yours.",
		},
		{Key: "clock.url", Help: "The address of your AWTRIX NG clock."},
		{Key: "clock.username", Help: "Only if the clock asks for a login."},
		{Key: "clock.password", Help: "Only if the clock asks for a login. ${NAME} reads it from the environment."},
		{
			Key:  "clock.timezone",
			Help: "Time zone of quiet_hours, active_hours and \"Next 5:42\", such as \"Europe/Lisbon\". Without it: the TZ variable's, or this computer's.",
		},
		{Key: "clock.quiet_hours", Help: "When to hide every board and make no requests, such as \"23:30-06:30\"."},

		{Key: "system", Scope: ScopeStop, Help: "Where the stop is: a verified system, or the name of a [providers] section."},
		{Key: "stop", Scope: ScopeStop, Help: "The stop's ID."},
		{Key: "lines", Scope: ScopeStop, Help: "Show only these lines, by ID or short name."},
		{Key: "headsigns", Scope: ScopeStop, Help: "Show only departures whose destination contains one of these."},
		{Key: "directions", Scope: ScopeStop, Help: "Show only these directions, as the system names them, such as \"Westbound\"."},
		{Key: "min_lead", Scope: ScopeStop, Default: `"0s"`, Help: "Hide departures sooner than this, such as your walk to the stop."},
		{Key: "keep_canceled", Scope: ScopeStop, Default: "false", Help: "Show canceled trips, struck through."},
		{Key: "fallback.system", Scope: ScopeStop, Help: "A second source to show while the stop's own has no data."},
		{Key: "fallback.stop", Scope: ScopeStop, Help: "The stop's ID in that source."},
		{Key: "fallback.lines", Scope: ScopeStop, Help: "Like lines, as that source names them."},
		{Key: "fallback.headsigns", Scope: ScopeStop, Help: "Like headsigns, as that source names them."},
		{Key: "fallback.directions", Scope: ScopeStop, Help: "Like directions, as that source names them."},

		{Key: "window", Scope: ScopeBoard, Default: `"90m"`, Help: "How far ahead to look for departures."},
		{Key: "per_row", Scope: ScopeBoard, Default: "3", Help: "How many departure times to show in a row."},
		{Key: "clock.active_hours", Scope: ScopeBoard, Help: "When to show the board, such as \"06:30-23:30\". Without it: all day."},
		{Key: "clock.timezone", Scope: ScopeBoard, Help: "Time zone of this board's active_hours and \"Next 5:42\". Without it: the one for the whole file."},
		{
			Key: "clock.layout", Scope: ScopeBoard, Default: `"departure"`,
			Choices: []string{string(render.LayoutDeparture), string(render.LayoutRows), string(render.LayoutGrid)},
			Help:    "One line and direction like a platform sign, a row for each, or up to four lines without destinations.",
		},
		{
			Key: "clock.group", Scope: ScopeBoard, Default: `"destination"`,
			Choices: []string{string(render.GroupDestination), string(render.GroupDirection), string(render.GroupTrain)},
			Help:    "What a row stands for. \"direction\" is not for the grid layout, and \"train\" is only for rows.",
		},
		{Key: "clock.max_rows", Scope: ScopeBoard, Default: "2", Help: "How many rows to show, in the rows layout."},
		{Key: "clock.labels", Scope: ScopeBoard, Help: "Shorter names for destinations, such as { \"Santa Apolónia\" = \"Sta Apolónia\" }."},
		{
			Key: "clock.overflow", Scope: ScopeBoard, Default: `"scroll"`,
			Choices: []string{string(render.OverflowScroll), string(render.OverflowClip)},
			Help:    "What to do with a name too wide for the display.",
		},
		{Key: "clock.next_text", Scope: ScopeBoard, Default: `"Next"`, Help: "Comes before the next departure's time when none is in the window."},
		{Key: "clock.empty_text", Scope: ScopeBoard, Default: `"No departures"`, Help: "Shown when there are no departures."},
		{Key: "clock.font", Scope: ScopeBoard, Default: `"small"`, Help: "Font of the lines and minutes, as the clock names it."},
		{Key: "clock.name_font", Scope: ScopeBoard, Help: "Font of destination names. Without it: one that draws the name's accents well."},
		{Key: "clock.duration", Scope: ScopeBoard, Help: "How long the board stays on the display in each rotation. Without it: the clock's own setting."},
		{Key: "clock.poll_interval", Scope: ScopeBoard, Default: `"60s"`, Help: "How often to fetch departures, at least \"15s\"."},
		{Key: "clock.max_stale", Scope: ScopeBoard, Default: `"10m"`, Help: "How long to keep showing the last data while its source fails."},
		{Key: "clock.lifetime", Scope: ScopeBoard, Help: "How long the clock keeps the board without an update. Without it: three times poll_interval."},
	}
}

// Boards holds the boards as written: a board's only stop may be on the
// board itself, and listed stops without a system use the board's. Callers
// must not change them.
func (f *File) Boards() []Board { return f.cfg.Boards }

// Value returns the setting key of a board's stop as TOML, with ${NAME}
// references as written. stop is an index into the board's Stops, or -1 for
// what is written on the board itself, and board is -1 for the whole file's
// settings. set is false for a setting left out, or written as an empty,
// zero or false value, which mean the same.
func (f *File) Value(board, stop int, key string) (value string, set bool) {
	from := reflect.ValueOf(f.cfg)
	switch {
	case board >= 0 && stop >= 0:
		from = reflect.ValueOf(f.cfg.Boards[board].Stops[stop])
	case board >= 0:
		from = reflect.ValueOf(f.cfg.Boards[board])
	}
	v := settingIn(from, key)
	if !v.IsValid() || v.IsZero() {
		return "", false
	}
	return settingText(v.Interface())
}

// settingIn finds the setting key in a struct, or returns the zero Value.
func settingIn(v reflect.Value, key string) reflect.Value {
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if !v.IsValid() {
		return v
	}
	first, rest, nested := strings.Cut(key, ".")
	for i := range v.NumField() {
		field := v.Type().Field(i)
		switch {
		case field.Anonymous:
			if found := settingIn(v.Field(i), key); found.IsValid() {
				return found
			}
		case field.Tag.Get("toml") == first && nested:
			return settingIn(v.Field(i), rest)
		case field.Tag.Get("toml") == first:
			return v.Field(i)
		}
	}
	return reflect.Value{}
}

// settingText writes a setting's value as TOML. ok is false for the tables
// that hold other settings.
func settingText(v any) (text string, ok bool) {
	switch x := v.(type) {
	case Duration:
		return tomlout.String(durationText(x.D())), true
	case int:
		return strconv.Itoa(x), true
	case bool:
		return strconv.FormatBool(x), true
	case []string:
		quoted := make([]string, len(x))
		for i, s := range x {
			quoted[i] = tomlout.String(s)
		}
		return "[" + strings.Join(quoted, ", ") + "]", len(x) > 0
	case map[string]string:
		var pairs []string
		for _, k := range slices.Sorted(maps.Keys(x)) {
			pairs = append(pairs, tomlout.Key(k)+" = "+tomlout.String(x[k]))
		}
		return "{ " + strings.Join(pairs, ", ") + " }", len(x) > 0
	}
	if s := reflect.ValueOf(v); s.Kind() == reflect.String {
		return tomlout.String(s.String()), true
	}
	return "", false
}

// durationText is d in whole minutes or seconds where possible, since
// time.Duration writes "1h30m0s".
func durationText(d time.Duration) string {
	switch {
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return d.String()
}

// Timezone is the time zone written for a board's hours, or with -1 for the
// file's quiet hours. It is empty when they follow the process's zone.
func (f *File) Timezone(board int) string {
	if board < 0 {
		return f.cfg.Clock.Timezone
	}
	return cmp.Or(f.cfg.Boards[board].Clock.Timezone, f.cfg.Clock.Timezone)
}

// Unused lists what the file sets without effect: the settings for the clock
// when there is no clock's address, a board's after its name, and the
// [providers] sections that no board reads.
func (f *File) Unused() (clockOnly, sections []string) {
	if !f.HasClock() {
		for board := -1; board < len(f.cfg.Boards); board++ {
			scope, label := ScopeFile, ""
			if board >= 0 {
				scope, label = ScopeBoard, f.cfg.Boards[board].Name+": "
			}
			for _, s := range Settings() {
				if _, set := f.Value(board, -1, s.Key); set && s.Scope == scope && s.ClockOnly() {
					clockOnly = append(clockOnly, label+s.Key)
				}
			}
		}
	}

	if len(f.cfg.Providers) == 0 {
		return clockOnly, nil
	}
	used := map[string]bool{}
	for _, b := range f.cfg.Boards {
		for _, s := range append([]Stop{b.Stop}, b.Stops...) {
			f.markUsed(used, s.System)
			if s.Fallback != nil {
				f.markUsed(used, s.Fallback.System)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.cfg.Providers)) {
		if !used[name] {
			sections = append(sections, name)
		}
	}
	return clockOnly, sections
}

// Without returns a copy of the file without a board, by its index, and
// without the named [providers] sections.
func (f *File) Without(board int, sections ...string) *File {
	out := *f
	out.cfg.Boards = slices.Delete(slices.Clone(f.cfg.Boards), board, board+1)
	out.cfg.Providers = maps.Clone(f.cfg.Providers)
	for _, name := range sections {
		delete(out.cfg.Providers, name)
	}
	return &out
}

// markUsed puts the sections that system may read in used.
func (f *File) markUsed(used map[string]bool, system string) {
	name, err := findSection(maps.Clone(f.cfg.Providers), system)
	var several *AmbiguousSystemError
	if errors.As(err, &several) {
		for _, name := range several.Sections {
			used[name] = true
		}
	}
	used[name] = true
}

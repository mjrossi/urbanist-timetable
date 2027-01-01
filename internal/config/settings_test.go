package config_test

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/mjrossi/urbanist-timetable/internal/config"
)

// tags lists the keys of the settings in a struct, with the tables that
// hold them, and leaves out those that Settings does not describe.
func tags(t reflect.Type, prefix string) []string {
	var keys []string
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Anonymous {
			continue
		}
		key := f.Tag.Get("toml")
		typ := f.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		switch {
		case slices.Contains([]string{"providers", "boards", "stops", "name", "show_timezone"}, key):
		case typ.Kind() == reflect.Struct:
			keys = append(keys, tags(typ, prefix+key+".")...)
		default:
			keys = append(keys, prefix+key)
		}
	}
	return keys
}

func TestSettingsListEveryKey(t *testing.T) {
	want := map[config.Scope][]string{
		config.ScopeFile:  tags(reflect.TypeFor[config.Config](), ""),
		config.ScopeBoard: tags(reflect.TypeFor[config.Board](), ""),
		config.ScopeStop:  tags(reflect.TypeFor[config.Stop](), ""),
	}
	got := map[config.Scope][]string{}
	for _, s := range config.Settings() {
		got[s.Scope] = append(got[s.Scope], s.Key)
		if s.Help == "" || strings.Contains(s.Help, "\n") {
			t.Errorf("%s: help %q, want one line", s.Key, s.Help)
		}
	}
	if diff := gocmp.Diff(want, got, cmpopts.SortSlices(cmp.Less[string])); diff != "" {
		t.Errorf("settings (-tags +table):\n%s", diff)
	}
}

// settingFile is a file with one setting written in it.
func settingFile(s config.Setting, value string) string {
	line := fmt.Sprintf("%s = %s\n", s.Key, value)
	if s.Scope == config.ScopeFile {
		return line + "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"s\"\n"
	}
	return "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"s\"\n" + line
}

// effect is what a file has the tool do, with every default filled in.
func effect(t *testing.T, src string) config.Config {
	t.Helper()
	c, err := config.Parse([]byte(src), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("%v in\n%s", err, src)
	}
	c.LongWaits = cmp.Or(c.LongWaits, config.LongWaitsTime)
	b := &c.Boards[0]
	o := b.Clock.Render()
	b.Clock.Layout, b.Clock.Group, b.Clock.MaxRows, b.Clock.Overflow = o.Layout, o.Group, o.MaxRows, o.Overflow
	b.Clock.Font, b.Clock.EmptyText, b.Clock.NextText = o.Font, o.EmptyText, o.NextText
	return *c
}

func TestSettingDefaults(t *testing.T) {
	usual := effect(t, "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"s\"\n")
	for _, s := range config.Settings() {
		if s.Default == "" {
			continue
		}
		got := effect(t, settingFile(s, s.Default))
		if diff := gocmp.Diff(usual, got, cmpopts.IgnoreUnexported(config.Config{}, config.Board{})); diff != "" {
			t.Errorf("%s = %s is not the default (-default +set):\n%s", s.Key, s.Default, diff)
		}
	}
}

func TestSettingChoices(t *testing.T) {
	for _, s := range config.Settings() {
		for _, c := range s.Choices {
			src := settingFile(s, `"`+c+`"`)
			if c == "train" { // for this layout only
				src += "clock.layout = \"rows\"\n"
			}
			effect(t, src)
		}
	}
}

func TestFileValue(t *testing.T) {
	f := decode(t, `long_waits = "minutes"
[clock]
url = "http://${HOST}"
[[boards]]
name = "one"
system = "mbta"
stop = "place-harsq"
lines = ["Red", "a\"b"]
walk_time = "90s"
window = "2h"
per_row = 4
keep_canceled = true
fallback = { system = "x", stop = "y" }
clock = { labels = { "Long Name" = "L" }, poll_interval = "1m30s", show = false }
[[boards]]
name = "two"
system = "mbta"
[[boards.stops]]
stop = "s1"
[[boards.stops]]
stop = "s2"
walk_time = "0h5m"
`)
	const file, board = -1, -1
	for _, tt := range []struct {
		board, stop int
		key, want   string
	}{
		{file, board, "long_waits", `"minutes"`},
		{file, board, "clock.url", `"http://${HOST}"`},
		{file, board, "clock.username", ""},
		{file, board, "boards", ""},
		{0, board, "stop", `"place-harsq"`},
		{0, board, "lines", `["Red", "a\"b"]`},
		{0, board, "walk_time", `"90s"`},
		{0, board, "window", `"120m"`},
		{0, board, "per_row", `4`},
		{0, board, "keep_canceled", `true`},
		{0, board, "fallback.stop", `"y"`},
		{0, board, "fallback.lines", ""},
		{0, board, "clock.labels", `{ "Long Name" = "L" }`},
		{0, board, "clock.poll_interval", `"90s"`},
		{0, board, "clock.layout", ""},
		{0, board, "clock.show", "false"},
		{1, board, "clock.show", ""},
		{0, board, "clock.nothing", ""},
		{1, board, "system", `"mbta"`},
		{1, board, "fallback.stop", ""},
		{1, 0, "system", ""},
		{1, 0, "stop", `"s1"`},
		{1, 1, "walk_time", `"5m"`},
	} {
		got, set := f.Value(tt.board, tt.stop, tt.key)
		if got != tt.want || set != (tt.want != "") {
			t.Errorf("Value(%d, %d, %q) = %q, %v; want %q", tt.board, tt.stop, tt.key, got, set, tt.want)
		}
	}
}

func TestFileTimezone(t *testing.T) {
	f := decode(t, `clock.timezone = "Europe/Lisbon"
[[boards]]
name = "a"
[[boards]]
name = "b"
clock.timezone = "Asia/Tokyo"
`)
	for board, want := range map[int]string{-1: "Europe/Lisbon", 0: "Europe/Lisbon", 1: "Asia/Tokyo"} {
		if got := f.Timezone(board); got != want {
			t.Errorf("Timezone(%d) = %q, want %q", board, got, want)
		}
	}
	if got := decode(t, "[[boards]]\nname = \"a\"\n").Timezone(0); got != "" {
		t.Errorf("without a setting: %q", got)
	}
}

func TestFileUnused(t *testing.T) {
	const src = `[clock]
timezone = "UTC"
%s
[providers.metro]
system = "metro-lisboa"
[providers.plan]
static_url = "https://city.example/gtfs.zip"
[providers.spare]
static_url = "https://town.example/gtfs.zip"
[[boards]]
name = "a"
system = "metro-lisboa"
stop = "BC"
fallback = { system = "plan", stop = "1" }
clock = { active_hours = "06:00-23:00", labels = { A = "B" } }
[[boards]]
name = "b"
system = "mbta"
[[boards.stops]]
stop = "s1"
`
	for name, tt := range map[string]struct {
		url  string
		want []string
	}{
		"no address": {"", []string{"clock.timezone", "a: clock.active_hours", "a: clock.labels"}},
		"an address": {`url = "http://clock.local"`, nil},
	} {
		clockOnly, sections := decode(t, fmt.Sprintf(src, tt.url)).Unused()
		if diff := gocmp.Diff(tt.want, clockOnly); diff != "" {
			t.Errorf("%s: clock settings (-want +got):\n%s", name, diff)
		}
		if diff := gocmp.Diff([]string{"spare"}, sections); diff != "" {
			t.Errorf("%s: sections (-want +got):\n%s", name, diff)
		}
	}
}

func TestFileUnusedWithoutSections(t *testing.T) {
	clockOnly, sections := decode(t, "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"s\"\n").Unused()
	if clockOnly != nil || sections != nil {
		t.Errorf("Unused() = %q, %q", clockOnly, sections)
	}
}

func TestSettingParse(t *testing.T) {
	tests := []struct {
		key, answer, want string
	}{
		{"clock.empty_text", "Nothing now", `"Nothing now"`},
		{"clock.empty_text", `"Nothing now"`, `"Nothing now"`},
		{"clock.empty_text", `say "hi"`, `"say \"hi\""`},
		{"clock.layout", "Rows", `"rows"`},
		{"clock.layout", `"rows"`, `"rows"`},
		{"long_waits", "minutes", `"minutes"`},
		{"lines", "1, 2,A", `["1", "2", "A"]`},
		{"lines", `["1", "2"]`, `["1", "2"]`},
		{"destinations", `["Wakefield, 241 St"]`, `["Wakefield, 241 St"]`},
		{"destinations", `"Alewife, Inbound", Braintree`, `["Alewife, Inbound", "Braintree"]`},
		{"destinations", `'Alewife'`, `["Alewife"]`},
		{"destinations", `St. John's, 's-Hertogenbosch, 't Loo`, `["St. John's", "'s-Hertogenbosch", "'t Loo"]`},
		{"clock.next_text", `'Soon'`, `"Soon"`},
		{"clock.labels", `"Foo, Bar" = "F=B", Baz = B`, `{ Baz = "B", "Foo, Bar" = "F=B" }`},
		{"per_row", "4", "4"},
		{"keep_canceled", "Yes", "true"},
		{"keep_canceled", "true", "true"},
		{"keep_canceled", "no", ""},
		{"clock.show", "no", "false"},
		{"clock.show", "yes", ""},
		{"window", "1h30m", `"1h30m"`},
		{"window", `"45m"`, `"45m"`},
		{"walk_time", "0s", ""},
		{"clock.active_hours", "06:30-23:30", `"06:30-23:30"`},
		{"clock.labels", "Santa Apolónia = Sta Apolónia, Reboleira=Reb", `{ Reboleira = "Reb", "Santa Apolónia" = "Sta Apolónia" }`},
		{"clock.labels", `{ "A, B" = "AB" }`, `{ "A, B" = "AB" }`},
	}
	for _, tt := range tests {
		if got, err := settingNamed(t, tt.key).Parse(tt.answer); err != nil || got != tt.want {
			t.Errorf("%s: %q = %s, %v; want %s", tt.key, tt.answer, got, err, tt.want)
		}
	}
	for key, answer := range map[string]string{
		"directions": `"North`, "clock.next_text": `"Soon`, "fallback.lines": `"1" x, 2`,
		"clock.layout": "columns", "per_row": "three", "keep_canceled": "perhaps", "window": "90", "clock.labels": "Alewife", "lines": `["1"`, "destinations": " , ",
	} {
		if got, err := settingNamed(t, key).Parse(answer); err == nil || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %q = %s, %v; want an error on one line", key, answer, got, err)
		}
	}
}

// A setting's kind is that of its field.
func TestSettingKinds(t *testing.T) {
	for _, s := range config.Settings() {
		typ := reflect.TypeFor[config.Config]()
		switch s.Scope {
		case config.ScopeFile:
		case config.ScopeBoard:
			typ = reflect.TypeFor[config.Board]()
		case config.ScopeStop:
			typ = reflect.TypeFor[config.Stop]()
		}
		for part := range strings.SplitSeq(s.Key, ".") {
			if typ.Kind() == reflect.Pointer {
				typ = typ.Elem()
			}
			for f := range typ.Fields() {
				if f.Tag.Get("toml") == part {
					typ = f.Type
					break
				}
			}
		}
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		want := config.KindText
		switch {
		case typ == reflect.TypeFor[config.Duration]():
			want = config.KindDuration
		case typ.Kind() == reflect.Slice:
			want = config.KindList
		case typ.Kind() == reflect.Map:
			want = config.KindLabels
		case typ.Kind() == reflect.Bool:
			want = config.KindYesNo
		case typ.Kind() == reflect.Int:
			want = config.KindNumber
		}
		if s.Kind != want {
			t.Errorf("%s: kind %d, want %d", s.Key, s.Kind, want)
		}
	}
}

func settingNamed(t *testing.T, key string) config.Setting {
	t.Helper()
	i := slices.IndexFunc(config.Settings(), func(s config.Setting) bool { return s.Key == key })
	if i < 0 {
		t.Fatalf("no setting %q", key)
	}
	return config.Settings()[i]
}

func TestSettingEncode(t *testing.T) {
	for _, tt := range []struct {
		key  string
		v    any
		want string
	}{
		{"clock.empty_text", ` say "hi" # 1 `, `"say \"hi\" # 1"`},
		{"clock.empty_text", `"quoted"`, `"\"quoted\""`},
		{"clock.empty_text", "", ""},
		{"clock.empty_text", nil, ""},
		{"clock.empty_text", "${HOME}", `"${HOME}"`},
		{"clock.layout", "rows", `"rows"`},
		{"clock.show", false, "false"},
		{"clock.show", true, ""},
		{"keep_canceled", true, "true"},
		{"per_row", float64(4), "4"},
		{"window", "45m", `"45m"`},
		{"lines", []any{"1", "a, \"b\"", " "}, `["1", "a, \"b\""]`},
		{"lines", []any{}, ""},
		{"clock.labels", map[string]any{"A = B": "x, y"}, `{ "A = B" = "x, y" }`},
		{"clock.labels", map[string]any{}, ""},
	} {
		s := settingNamed(t, tt.key)
		got, err := s.Encode(tt.v)
		if err != nil || got != tt.want {
			t.Errorf("%s: %v = %s, %v; want %s", tt.key, tt.v, got, err, tt.want)
		}
		if got != "" {
			if err := s.Check(got); err != nil {
				t.Errorf("%s = %s: %v", tt.key, got, err)
			}
		}
	}
	for _, tt := range []struct {
		key string
		v   any
	}{
		{"clock.empty_text", 4.0},
		{"clock.empty_text", "a\nb"},
		{"clock.empty_text", strings.Repeat("a", 1001)},
		{"clock.layout", "columns"},
		{"clock.show", "false"},
		{"per_row", 1.5},
		{"per_row", "3"},
		{"per_row", 1e30},
		{"window", "90"},
		{"lines", "1"},
		{"lines", []any{1.0}},
		{"lines", []any{"a\x1b[1m"}},
		{"clock.labels", map[string]any{"A": 1.0}},
		{"clock.labels", map[string]any{"": "x"}},
		{"clock.labels", map[string]any{"A": ""}},
	} {
		if got, err := settingNamed(t, tt.key).Encode(tt.v); err == nil {
			t.Errorf("%s: %#v = %s, want an error", tt.key, tt.v, got)
		}
	}
}

func TestSettingCheck(t *testing.T) {
	for _, tt := range []struct{ key, value, want string }{
		{"clock.active_hours", `"25:00-1"`, "25:00-1"},
		{"clock.quiet_hours", `"11pm-6am"`, "11pm-6am"},
		{"clock.timezone", `"Mars/Base"`, "unknown time zone Mars/Base"},
		{"clock.poll_interval", `"5s"`, "must be at least 15s"},
		{"per_row", "-1", "must not be negative"},
		{"window", `"-5m"`, "must not be negative"},
	} {
		err := settingNamed(t, tt.key).Check(tt.value)
		if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "boards[") || strings.Contains(err.Error(), "config:") {
			t.Errorf("%s = %s: %v; want %q alone", tt.key, tt.value, err, tt.want)
		}
	}
	// These are only right or wrong beside other settings.
	for key, value := range map[string]string{"clock.group": `"train"`, "clock.remove_after": `"20s"`, "clock.poll_interval": `"5m"`} {
		if err := settingNamed(t, key).Check(value); err != nil {
			t.Errorf("%s = %s: %v", key, value, err)
		}
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]any{
		`"a"`: "a", "3": int64(3), "true": true, `["1", "2"]`: []any{"1", "2"}, `{ "A b" = "c" }`: map[string]any{"A b": "c"}, "": nil,
	} {
		if got := config.Plain(in); !reflect.DeepEqual(got, want) {
			t.Errorf("Plain(%s) = %#v, want %#v", in, got, want)
		}
	}
}

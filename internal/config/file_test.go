package config_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
)

const fileSrc = `[clock]
url = "http://clock.local"
password = "${TT_UNSET}"
[providers.b]
type = "gtfsrt"
realtime_urls = ["${TT_FEED}"]
[providers.b.headers]
key = "${TT_FEED}"
[providers.a]
system = "atlantis"
[[boards]]
name = "home"
[[boards]]
name = "work"
`

func decode(t *testing.T, src string) *config.File {
	t.Helper()
	f, err := config.Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// fileSrc is no valid configuration, but it can still be described.
func TestFileDescribesWhatIsWritten(t *testing.T) {
	f := decode(t, fileSrc)
	if diff := cmp.Diff([]string{"home", "work"}, f.BoardNames()); diff != "" {
		t.Errorf("boards (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"a", "b"}, slices.Sorted(maps.Keys(f.Blocks()))); diff != "" {
		t.Errorf("blocks (-want +got):\n%s", diff)
	}
	if !f.HasClock() {
		t.Error("clock not seen")
	}
	if decode(t, "[providers.a]\nsystem = \"bart\"\n").HasClock() {
		t.Error("a clock where there is none")
	}
}

func TestFileProviderReadsOnlyItsBlock(t *testing.T) {
	t.Setenv("TT_FEED", "https://feed.example")
	f := decode(t, fileSrc)
	got, found, err := f.Provider("b", os.LookupEnv)
	if err != nil || !found {
		t.Fatalf("b: found %v, err %v", found, err)
	}
	want := map[string]any{"type": "gtfsrt", "realtime_urls": []any{"https://feed.example"}, "headers": map[string]any{"key": "https://feed.example"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("b (-want +got):\n%s", diff)
	}
	// The file still holds what is written, not the secrets.
	raw := map[string]any{"type": "gtfsrt", "realtime_urls": []any{"${TT_FEED}"}, "headers": map[string]any{"key": "${TT_FEED}"}}
	if diff := cmp.Diff(raw, f.Blocks()["b"]); diff != "" {
		t.Errorf("expanding changed the file (-want +got):\n%s", diff)
	}
	if _, found, err := f.Provider("a", os.LookupEnv); err != nil || !found {
		t.Errorf("a: found %v, err %v; resolving it is left to the caller", found, err)
	}
	if _, found, err := f.Provider("c", os.LookupEnv); err != nil || found {
		t.Errorf("c: found %v, err %v", found, err)
	}
	if _, _, err := decode(t, "[providers.b]\nkey = \"${TT_UNSET}\"\n").Provider("b", os.LookupEnv); err == nil || !strings.Contains(err.Error(), "TT_UNSET") {
		t.Errorf("unset variable in the block: err = %v", err)
	}
}

func TestFileConfigLeavesTheFileAlone(t *testing.T) {
	const src = "[providers.p]\nsystem = \"bart\"\napi_key = \"${K}\"\n[[boards]]\nname = \"b\"\nsystem = \"p\"\nstop = \"EMBR\"\n"
	f := decode(t, src)
	for _, key := range []string{"one", "two"} {
		c, err := f.Config(func(string) (string, bool) { return key, true })
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Providers["p"]["api_key"]; got != key {
			t.Errorf("api_key %v, want %s", got, key)
		}
	}
}

func TestReadGivesWhatItCan(t *testing.T) {
	f, err := config.Decode([]byte("colck = 1\n" + fileSrc))
	if err == nil || !strings.Contains(err.Error(), "colck") {
		t.Errorf("unknown key: err = %v", err)
	}
	if diff := cmp.Diff([]string{"home", "work"}, f.BoardNames()); diff != "" {
		t.Errorf("boards beside an unknown key (-want +got):\n%s", diff)
	}
	for _, bad := range []string{"long_waits = 5\n" + fileSrc, fileSrc + "window = \"30x\"\n[[boards]]\nname = \"last\"\n"} {
		f, err := config.Decode([]byte(bad))
		if err == nil {
			t.Errorf("no error for an invalid value in:\n%s", bad)
		}
		if names := f.BoardNames(); len(names) < 2 || names[0] != "home" || strings.Contains(bad, "last") && names[len(names)-1] != "last" || len(f.Blocks()) != 2 {
			t.Errorf("beside an invalid value: boards %q, %d blocks", names, len(f.Blocks()))
		}
	}
	if f, err := config.Decode([]byte("not toml ][")); err == nil || f.BoardNames() != nil || len(f.Blocks()) > 0 {
		t.Errorf("broken file: %+v, %v", f, err)
	}
	f, err = config.Read(filepath.Join(t.TempDir(), "missing.toml"))
	if !errors.Is(err, fs.ErrNotExist) || f == nil || f.BoardNames() != nil {
		t.Errorf("missing file: %+v, %v", f, err)
	}
}

func TestBlockFor(t *testing.T) {
	f := decode(t, `[providers.metro]
system = "metro-lisboa"
client_id = "${ID}"
[providers.carris]
type = "gtfsrt"
static_url = "https://example.com/carris.zip"
[providers.bart]
[providers.muni]
static_url = "https://example.com/muni.zip"
[providers.cp]
type = "transitland"
feed = "f-eyc-cp"
api_key = "${TRANSITLAND_API_KEY}"
`)
	tests := []struct {
		name     string
		settings map[string]any
		want     string
	}{
		{"catalog system", map[string]any{"system": "metro-lisboa"}, "metro"},
		{"a system by its section's name", map[string]any{"system": "bart"}, "bart"},
		{"same schedule, no type written", map[string]any{"type": "gtfsrt", "static_url": "https://example.com/muni.zip"}, "muni"},
		{"same schedule", map[string]any{"type": "gtfsrt", "static_url": "https://example.com/carris.zip", "realtime_urls": []any{"x"}}, "carris"},
		{"same feed", map[string]any{"type": "transitland", "feed": "f-eyc-cp"}, "cp"},
		{"another schedule", map[string]any{"type": "gtfsrt", "static_url": "https://example.com/other.zip"}, ""},
		{"same URL, another type", map[string]any{"type": "transitland", "static_url": "https://example.com/carris.zip"}, ""},
		{"another system", map[string]any{"system": "hsl"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := f.BlockFor(tt.settings, false)
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("BlockFor = %q, %v; want %q", got, ok, tt.want)
			}
		})
	}
}

func TestBlockForLiveTimesAlone(t *testing.T) {
	f := decode(t, "[providers.city]\nrealtime_urls = [\"https://city.example/a\"]\n")
	for url, want := range map[string]bool{"https://city.example/a": true, "https://city.example/b": false} {
		if _, found := f.BlockFor(map[string]any{"realtime_urls": []any{url}}, false); found != want {
			t.Errorf("%s: found %v, want %v", url, found, want)
		}
	}
	// With a schedule as well, it is not the same source.
	if _, found := f.BlockFor(map[string]any{"static_url": "https://city.example/z", "realtime_urls": []any{"https://city.example/a"}}, false); found {
		t.Error("found a block that lacks the schedule")
	}
}

// The line of an unknown setting, or one near it, can hold a password.
func TestUnknownSettingsAreNamedWithoutTheirLines(t *testing.T) {
	_, err := config.Decode([]byte("[clock]\nurl = \"http://c\"\npassword = \"hunter2\"\nquiet_hour = \"hunter2\"\n[[boards]]\nname = \"a\"\nstopp = \"hunter2\"\n"))
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"line 4: unknown setting clock.quiet_hour", "line 7: unknown setting boards.stopp"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

func TestBlockForAllThatIsGiven(t *testing.T) {
	const zip, rt = "https://city.example/z", "https://city.example/rt"
	f := decode(t, `[providers.city]
static_url = "https://city.example/z"
realtime_urls = ["https://city.example/rt", "https://city.example/rt2"]
api_key = "${K}"
api_key_param = "key"
`)
	for name, tt := range map[string]struct {
		settings map[string]any
		want     bool
	}{
		"the schedule":      {map[string]any{"type": "gtfsrt", "static_url": zip}, true},
		"one of its feeds":  {map[string]any{"type": "gtfsrt", "static_url": zip, "realtime_urls": []any{rt}}, true},
		"live times alone":  {map[string]any{"type": "gtfsrt", "realtime_urls": []any{rt}}, true},
		"the same key":      {map[string]any{"type": "gtfsrt", "realtime_urls": []any{rt}, "api_key": "${K}", "api_key_param": "key"}, true},
		"another live feed": {map[string]any{"type": "gtfsrt", "static_url": zip, "realtime_urls": []any{"https://city.example/new"}}, false},
		"another key":       {map[string]any{"type": "gtfsrt", "static_url": zip, "api_key": "${OTHER}", "api_key_param": "key"}, false},
		"a header":          {map[string]any{"type": "gtfsrt", "static_url": zip, "headers": map[string]any{"X-Key": "${K}"}}, false},
		"another schedule":  {map[string]any{"type": "gtfsrt", "static_url": "https://city.example/y"}, false},
	} {
		if _, found := f.BlockFor(tt.settings, true); found != tt.want {
			t.Errorf("%s: found %v, want %v", name, found, tt.want)
		}
	}
}

func TestMistakesAreExplained(t *testing.T) {
	const board = "[[boards]]\nname = \"a\"\n"
	for src, want := range map[string]string{
		board + "stop = 127\n":              "config: line 3: boards.stop: put the value in quotes",
		board + "lines = \"1\"\n":           `config: line 3: boards.lines: give a list, such as ["1", "2"]`,
		board + "per_row = \"2\"\n":         "config: line 3: boards.per_row: give a whole number, without quotes",
		board + "keep_canceled = \"yes\"\n": "config: line 3: boards.keep_canceled: give true or false, without quotes",
		board + "stop = \"127\nx = 1\n":     "config: line 3: basic strings cannot have new lines: is a closing quote missing?",
	} {
		if _, err := config.Decode([]byte(src)); err == nil || err.Error() != want {
			t.Errorf("%q:\n got %v\nwant %s", src, err, want)
		}
	}
}

func TestConfigWithoutKeys(t *testing.T) {
	f := decode(t, `[clock]
url = "http://c"
password = "${CLOCK_PASSWORD}"
[providers.town]
static_url = "https://town.example/${PLACE}.zip"
api_key = "${TOWN_KEY}"
[[boards]]
name = "a"
system = "town"
stop = "1"
[[boards]]
name = "b"
system = "cta"
stop = "1"
[[boards]]
name = "c"
system = "tfl"
stop = "1"
`)
	env := map[string]string{"PLACE": "town", "TOWN_KEY": ""}
	cfg, missing, err := f.ConfigWithoutKeys(func(name string) (string, bool) { v, ok := env[name]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string][]string{"town": {"TOWN_KEY"}, "cta": {"CTA_API_KEY"}}, missing); diff != "" {
		t.Errorf("missing (-want +got):\n%s", diff)
	}
	if _, set := cfg.Providers["tfl"]["app_key"]; set {
		t.Error("tfl has a key that is not set")
	}
}

func TestIgnoredSetting(t *testing.T) {
	const board = "[[boards]]\nname = \"a\"\nsystem = \"bart\"\nstop = \"EMBR\"\n"
	tests := map[string]struct {
		src  string
		want []string
	}{
		"true":    {"show_timezone = true\n" + board, []string{"show_timezone"}},
		"false":   {"show_timezone = false\n" + board, []string{"show_timezone"}},
		"without": {board, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f, err := config.Decode([]byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, f.Ignored()); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

func TestConfigForClock(t *testing.T) {
	const boards = "[[boards]]\nname = \"a\"\nsystem = \"cta\"\nstop = \"1\"\n"
	env := map[string]string{"PASSWORD": "secret", "EMPTY": ""}
	lookup := func(name string) (string, bool) { v, ok := env[name]; return v, ok }
	for name, tt := range map[string]struct {
		host, password, want string
		lacks                []string
	}{
		"set":           {host: "c", password: "${PASSWORD}", want: "secret"},
		"empty":         {host: "c", password: "${EMPTY}"},
		"not set":       {host: "c", password: "${NONE}", lacks: []string{"NONE"}},
		"an empty host": {host: "${EMPTY}"},
	} {
		t.Run(name, func(t *testing.T) {
			f := decode(t, "[clock]\nurl = \"http://"+tt.host+"\"\nusername = \"me\"\npassword = \""+tt.password+"\"\n"+boards)
			cfg, missing, err := f.ConfigForClock(lookup)
			var unset *config.MissingEnvError
			if errors.As(err, &unset) != (tt.lacks != nil) || unset != nil && !slices.Equal(unset.Names, tt.lacks) {
				t.Fatalf("err = %v, want %v missing", err, tt.lacks)
			}
			if err != nil {
				return
			}
			if cfg.Clock.Password != tt.want || cfg.Clock.URL != "http://"+strings.TrimPrefix(tt.host, "${EMPTY}") {
				t.Errorf("clock = %+v", cfg.Clock)
			}
			if diff := cmp.Diff(map[string][]string{"cta": {"CTA_API_KEY"}}, missing); diff != "" {
				t.Errorf("missing (-want +got):\n%s", diff)
			}
		})
	}
}

package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // zone tests must not depend on the host's zoneinfo

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/providers"
)

func noEnv(string) (string, bool) { return "", false }

func TestExampleConfig(t *testing.T) {
	b, err := os.ReadFile("../../config.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(b, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Location().String() != "Europe/Lisbon" {
		t.Errorf("location = %s", cfg.Location())
	}
	b0 := cfg.Boards[0]
	if b0.PollInterval.D() != 45*time.Second || b0.Clock.Lifetime.D() != 135*time.Second {
		t.Errorf("poll %s lifetime %s, want 45s and 135s", b0.PollInterval.D(), b0.Clock.Lifetime.D())
	}
	if got := b0.Clock.Labels["Santa Apolónia"]; got != "Sta Apolónia" {
		t.Errorf("label = %q, want the example's [boards.clock.labels] entry", got)
	}
	reg := providers.Registry()
	for name := range cfg.Providers {
		typ, opts, err := catalog.Resolve(name, cfg.Providers[name])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.Build(typ, opts); err != nil {
			t.Errorf("provider %s: %v", name, err)
		}
	}
}

const minimal = `
[clock]
url = "%s"
[providers.demo]
[[boards]]
name = "metro"
[[boards.stops]]
provider = "demo"
stop = "s1"
`

func TestDefaults(t *testing.T) {
	cfg, err := config.Parse([]byte(strings.Replace(minimal, "%s", "clock.local", 1)), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	b := cfg.Boards[0]
	got := []time.Duration{b.PollInterval.D(), b.Window.D(), b.Clock.Lifetime.D(), b.MaxStale.D()}
	want := []time.Duration{config.DefaultPollInterval, config.DefaultWindow, 3 * config.DefaultPollInterval, config.DefaultMaxStale}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("defaults mismatch (-want +got):\n%s", diff)
	}
	if r := b.Clock.Render(); r.Layout != "departure" || r.Overflow != "scroll" || r.MaxRows != 2 {
		t.Errorf("render options %+v, want departure, scroll and 2 rows", r)
	}
	if b.PerRow != 3 {
		t.Errorf("per row %d, want 3", b.PerRow)
	}
	if cfg.Location() != time.Local {
		t.Error("empty timezone should be local")
	}
}

// The [boards.clock] keys reach render.Options, so a name_font set there
// really changes the rendered payload.
func TestBoardClockSettingsReachRenderOptions(t *testing.T) {
	src := strings.Replace(minimal, "%s", "clock.local", 1) +
		"[boards.clock]\nname_font = \"large\"\nempty_text = \"Sem partidas\"\nnext_text = \"Próxima\"\n"
	cfg, err := config.Parse([]byte(src), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	r := cfg.Boards[0].Clock.Render()
	if r.NameFont != "large" || r.EmptyText != "Sem partidas" || r.NextText != "Próxima" {
		t.Errorf("render options = %+v, want name_font \"large\", empty_text \"Sem partidas\" and next_text \"Próxima\"", r)
	}
}

func TestDirectionsAndGroup(t *testing.T) {
	src := strings.Replace(withClock("layout = \"rows\"\ngroup = \"train\""), "%s", "clock.local", 1) +
		"directions = [\"Westbound\"]\n"
	cfg, err := config.Parse([]byte(src), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	b := cfg.Boards[0]
	if got := b.Clock.Render().Group; got != render.GroupTrain {
		t.Errorf("group = %q, want %q", got, render.GroupTrain)
	}
	if diff := cmp.Diff([]string{"Westbound"}, b.Stops[0].Filter().Directions); diff != "" {
		t.Errorf("directions (-want +got):\n%s", diff)
	}
}

func TestGridLayoutIsValid(t *testing.T) {
	cfg, err := config.Parse([]byte(withClock("layout = \"grid\"")), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Boards[0].Clock.Render().Layout; got != render.LayoutGrid {
		t.Errorf("layout = %q, want %q", got, render.LayoutGrid)
	}
}

func TestEnvExpansion(t *testing.T) {
	src := "# ${IN_A_COMMENT} is ignored\n" + strings.Replace(minimal, "%s", "${CLOCK}", 1) +
		"[[providers.demo.lines]]\nid = \"${CLOCK}\"\n"
	env := func(k string) (string, bool) {
		if k == "CLOCK" {
			return `http://clock"quoted\`, true
		}
		return "", false
	}
	cfg, err := config.Parse([]byte(src), env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Clock.URL != `http://clock"quoted\` {
		t.Errorf("url = %q", cfg.Clock.URL)
	}
	line := cfg.Providers["demo"]["lines"].([]any)[0].(map[string]any)
	if line["id"] != `http://clock"quoted\` {
		t.Errorf("provider value = %q", line["id"])
	}
	if _, err := config.Parse([]byte(src), noEnv); err == nil || !strings.Contains(err.Error(), "CLOCK") {
		t.Errorf("missing variable: got %v", err)
	}
}

func TestInvalid(t *testing.T) {
	tests := map[string]struct{ src, want string }{
		"unknown key":                  {minimal + "color = 1\n", "color"},
		"bad name":                     {strings.Replace(minimal, `name = "metro"`, `name = "my board"`, 1), "name"},
		"fast poll":                    {strings.Replace(minimal, `name = "metro"`, "name = \"m\"\npoll_interval = \"5s\"", 1), "poll_interval"},
		"short life":                   {withClock("lifetime = \"20s\""), "clock.lifetime"},
		"no provider section":          {strings.Replace(minimal, "[providers.demo]", "", 1), "providers.demo"},
		"bad hours":                    {strings.Replace(minimal, `name = "metro"`, "name = \"m\"\nactive_hours = \"6-23\"", 1), "active_hours: "},
		"bad quiet hours":              {"quiet_hours = \"23-6\"\n" + minimal, "quiet_hours: "},
		"all-day quiet hours":          {"quiet_hours = \"00:00-00:00\"\n" + minimal, "quiet_hours: "},
		"unquoted hours":               {strings.Replace(minimal, `name = "metro"`, "name = \"m\"\nactive_hours = 6", 1), "active_hours: "},
		"unquoted quiet int":           {"quiet_hours = 6\n" + minimal, "quiet_hours: "},
		"unquoted quiet num":           {"quiet_hours = 6.5\n" + minimal, "quiet_hours: "},
		"unquoted quiet bool":          {"quiet_hours = true\n" + minimal, "quiet_hours: "},
		"bad zone":                     {"timezone = \"Mars/Olympus\"\n" + minimal, "timezone"},
		"bad layout":                   {withClock("layout = \"columns\""), "clock: layout"},
		"bad overflow":                 {withClock("overflow = \"wrap\""), "overflow"},
		"negative rows":                {withClock("max_rows = -1"), "max_rows"},
		"bad group":                    {withClock("group = \"line\""), "group"},
		"train needs rows":             {withClock("group = \"train\""), "group"},
		"fallback no provider section": {minimal + "[boards.stops.fallback]\nprovider = \"nope\"\nstop = \"BC\"\n", "stops[0].fallback: no [providers.nope]"},
		"fallback missing stop":        {minimal + "[boards.stops.fallback]\nprovider = \"demo\"\n", "stops[0].fallback: provider and stop"},
		"fallback is the stop itself":  {minimal + "[boards.stops.fallback]\nprovider = \"demo\"\nstop = \"s1\"\n", "stops[0].fallback: is the stop itself"},
		"nested fallback":              {minimal + "[boards.stops.fallback]\nprovider = \"demo\"\nstop = \"BC\"\n[boards.stops.fallback.fallback]\nprovider = \"demo\"\nstop = \"x\"\n", "fallback"},
		"duplicate":                    {minimal + "[[boards]]\nname = \"metro\"\n[[boards.stops]]\nprovider = \"demo\"\nstop = \"s\"\n", "duplicate"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			src := strings.Replace(tt.src, "%s", "clock.local", 1)
			_, err := config.Parse([]byte(src), noEnv)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want error mentioning %q", err, tt.want)
			}
		})
	}
}

// withClock returns the minimal config with a [boards.clock] table holding
// settings.
func withClock(settings string) string {
	return strings.Replace(minimal, `name = "metro"`, "name = \"metro\"\n[boards.clock]\n"+settings, 1)
}

func TestDailyWindow(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.UTC) }
	tests := []struct {
		spec string
		t    time.Time
		want bool
	}{
		{"06:00-23:30", at(5, 59), false},
		{"06:00-23:30", at(6, 0), true},
		{"06:00-23:30", at(23, 29), true},
		{"06:00-23:30", at(23, 30), false},
		{"18:00-02:00", at(1, 59), true},
		{"18:00-02:00", at(2, 0), false},
		{"18:00-02:00", at(17, 0), false},
		{"18:00-02:00", at(20, 0), true},
	}
	for _, tt := range tests {
		a := config.DailyWindow(tt.spec)
		if err := a.Validate(); err != nil {
			t.Fatal(err)
		}
		if got := a.Contains(tt.t); got != tt.want {
			t.Errorf("%q at %s = %v, want %v", tt.spec, tt.t.Format("15:04"), got, tt.want)
		}
	}
	for _, bad := range []string{"06:00", "6-23", "25:00-26:00", "08:00-08:00"} {
		if err := config.DailyWindow(bad).Validate(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestUnsetActiveHoursCoverTheDay(t *testing.T) {
	for _, unset := range []config.DailyWindow{"", " "} {
		if err := unset.Validate(); err != nil {
			t.Errorf("%q: %v", unset, err)
		}
		if !(config.Board{ActiveHours: unset}).Active(time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)) {
			t.Errorf("board with active hours %q is inactive, want always active", unset)
		}
	}
}

func TestQuietHours(t *testing.T) {
	// The board's own zone must not matter.
	parse := func(quiet string) *config.Config {
		src := "timezone = \"Europe/Lisbon\"\n" + quiet + strings.Replace(minimal, `name = "metro"`, "name = \"metro\"\ntimezone = \"Asia/Tokyo\"", 1)
		cfg, err := config.Parse([]byte(strings.Replace(src, "%s", "clock.local", 1)), noEnv)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatal(err)
	}
	set := parse("quiet_hours = \"23:30-06:30\"\n")
	// Lisbon is on UTC in winter and an hour ahead in summer.
	for _, month := range []time.Month{time.January, time.July} {
		for _, tt := range []struct {
			h, m int
			want bool
		}{{23, 29, false}, {23, 30, true}, {3, 0, true}, {6, 29, true}, {6, 30, false}, {12, 0, false}} {
			at := time.Date(2026, month, 1, tt.h, tt.m, 0, 0, lisbon)
			if got := set.Quiet(at.In(tokyo)); got != tt.want {
				t.Errorf("Quiet at %s in Lisbon = %v, want %v", at, got, tt.want)
			}
		}
	}
	for _, unset := range []string{"", "quiet_hours = \"\"\n"} {
		if parse(unset).Quiet(time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)) {
			t.Errorf("config with %q is quiet, want never", unset)
		}
	}
}

func TestBoardTimezone(t *testing.T) {
	tests := []struct {
		name, top, board string
		want             string // location name; empty means time.Local
		wantErr          string
	}{
		{name: "board overrides top", top: "Europe/Lisbon", board: "America/New_York", want: "America/New_York"},
		{name: "board inherits top", top: "Europe/Lisbon", want: "Europe/Lisbon"},
		{name: "board only", board: "Asia/Tokyo", want: "Asia/Tokyo"},
		{name: "neither", want: ""},
		{name: "board Local overrides top", top: "Europe/Lisbon", board: "Local", want: ""},
		{name: "invalid board zone", board: "Mars/Olympus", wantErr: "boards[0] (metro): timezone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Replace(minimal, "%s", "clock.local", 1)
			if tt.top != "" {
				src = "timezone = \"" + tt.top + "\"\n" + src
			}
			if tt.board != "" {
				src = strings.Replace(src, "name = \"metro\"\n", "name = \"metro\"\ntimezone = \""+tt.board+"\"\n", 1)
			}
			cfg, err := config.Parse([]byte(src), noEnv)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := cfg.Boards[0].Location()
			if tt.want == "" {
				if got != time.Local {
					t.Errorf("location = %s, want time.Local", got)
				}
				return
			}
			if got.String() != tt.want {
				t.Errorf("location = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestLabels(t *testing.T) {
	src := strings.Replace(minimal, "%s", "clock.local", 1) + "[boards.clock.labels]\n\"Santa Apolónia\" = \"Sta Apolónia\"\n"
	cfg, err := config.Parse([]byte(src), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Boards[0].Clock.Labels["Santa Apolónia"]; got != "Sta Apolónia" {
		t.Errorf("label = %q", got)
	}
}

func TestStopFilter(t *testing.T) {
	src := strings.Replace(minimal, "%s", "clock.local", 1) +
		"lines = [\"azul\"]\nheadsigns = [\"Santa\"]\nmin_lead = \"4m\"\nkeep_canceled = true\n"
	cfg, err := config.Parse([]byte(src), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	want := transit.Filter{Lines: []string{"azul"}, Headsigns: []string{"Santa"}, MinLead: 4 * time.Minute, KeepCanceled: true}
	if diff := cmp.Diff(want, cfg.Boards[0].Stops[0].Filter()); diff != "" {
		t.Errorf("filter mismatch (-want +got):\n%s", diff)
	}
}

func TestStopFallback(t *testing.T) {
	base := strings.Replace(minimal, "%s", "clock.local", 1) + "lines = [\"azul\"]\nmin_lead = \"2m\"\n"
	tests := map[string]struct {
		fallback   string
		want       *config.StopFallback
		wantFilter transit.Filter
	}{
		"own lines": {
			fallback:   "lines = [\"Am\"]\n",
			want:       &config.StopFallback{Provider: "sched", Stop: "BC", Lines: []string{"Am"}},
			wantFilter: transit.Filter{Lines: []string{"Am"}, MinLead: 2 * time.Minute},
		},
		"lines not inherited": {
			want:       &config.StopFallback{Provider: "sched", Stop: "BC"},
			wantFilter: transit.Filter{MinLead: 2 * time.Minute},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			src := base + "[boards.stops.fallback]\nprovider = \"sched\"\nstop = \"BC\"\n" + tt.fallback + "[providers.sched]\ntype = \"demo\"\n"
			cfg, err := config.Parse([]byte(src), noEnv)
			if err != nil {
				t.Fatal(err)
			}
			s := cfg.Boards[0].Stops[0]
			if diff := cmp.Diff(tt.want, s.Fallback); diff != "" {
				t.Errorf("fallback mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantFilter, s.FallbackFilter()); diff != "" {
				t.Errorf("filter mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestProviderTypeMustBeAString(t *testing.T) {
	bad := strings.Replace(minimal, "%s", "clock.local", 1) + "[providers.x]\ntype = 3\n"
	if _, err := config.Parse([]byte(bad), noEnv); err == nil || !strings.Contains(err.Error(), "providers.x") {
		t.Errorf("non-string type: got %v", err)
	}
}

func TestProviderSystem(t *testing.T) {
	base := strings.Replace(minimal, "%s", "clock.local", 1)
	tests := map[string]struct{ block, want string }{
		"unknown system":  {"[providers.x]\nsystem = \"atlantis-metro\"\n", "unknown system"},
		"missing keys":    {"[providers.metro]\nsystem = \"metro-lisboa\"\n", "client_id and client_secret"},
		"system and type": {"[providers.x]\nsystem = \"bart\"\ntype = \"gtfsrt\"\n", "not both"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := config.Parse([]byte(base+tt.block), noEnv)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want error mentioning %q", err, tt.want)
			}
		})
	}
}

// Boards serve the terminal as well as the clock, so neither needs the
// other to load; the clock commands ask for both with RequireClock.
func TestClockAndBoardsAreIndependent(t *testing.T) {
	const provider = "[providers.demo]\n"
	const clock = "[clock]\nurl = \"http://clock.local\"\n"
	const board = "[[boards]]\nname = \"metro\"\n[[boards.stops]]\nprovider = \"demo\"\nstop = \"s1\"\n"
	tests := map[string]struct {
		src         string
		requireErrs []string
	}{
		"empty file":       {"", []string{"clock.url", "[[boards]]"}},
		"providers only":   {provider, []string{"clock.url", "[[boards]]"}},
		"clock, no boards": {provider + clock, []string{"[[boards]]"}},
		"boards, no clock": {provider + board, []string{"clock.url"}},
		"clock and boards": {provider + clock + board, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := config.Parse([]byte(tt.src), noEnv)
			if err != nil {
				t.Fatal(err)
			}
			err = cfg.RequireClock()
			if (err == nil) != (tt.requireErrs == nil) {
				t.Fatalf("RequireClock = %v, want errors about %v", err, tt.requireErrs)
			}
			for _, want := range tt.requireErrs {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("RequireClock = %v, want it to name %s", err, want)
				}
			}
		})
	}
}

func TestLoadProviderReadsOnlyItsBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	src := "[clock]\nurl = \"http://clock.local\"\npassword = \"${TT_UNSET}\"\n" +
		"[providers.a]\nsystem = \"atlantis\"\n" +
		"[providers.b]\ntype = \"gtfsrt\"\nrealtime_urls = [\"${TT_FEED}\"]\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TT_FEED", "https://feed.example")
	settings, found, err := config.LoadProvider(path, "b")
	if err != nil || !found {
		t.Fatalf("b: found %v, err %v", found, err)
	}
	if got := settings["realtime_urls"].([]any)[0]; got != "https://feed.example" {
		t.Errorf("b's variable not expanded: %v", got)
	}
	if _, found, err := config.LoadProvider(path, "a"); err != nil || !found {
		t.Errorf("a: found %v, err %v; resolving it is left to the caller", found, err)
	}
	if _, found, err := config.LoadProvider(path, "c"); err != nil || found {
		t.Errorf("c: found %v, err %v", found, err)
	}
	if _, found, err := config.LoadProvider(filepath.Join(t.TempDir(), "missing.toml"), "b"); err != nil || found {
		t.Errorf("missing file: found %v, err %v", found, err)
	}
	if err := os.WriteFile(path, []byte("colck = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := config.LoadProvider(path, "b"); err == nil || !strings.Contains(err.Error(), "colck") {
		t.Errorf("unknown top-level key: err = %v", err)
	}
	if err := os.WriteFile(path, []byte("[providers.b]\nkey = \"${TT_UNSET}\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := config.LoadProvider(path, "b"); err == nil || !strings.Contains(err.Error(), "TT_UNSET") {
		t.Errorf("unset variable in the block: err = %v", err)
	}
}

func TestDefaultPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x")
	if got := config.DefaultPath(); got != "/x/urbanist-timetable/config.toml" {
		t.Errorf("with XDG_CONFIG_HOME: %q", got)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/h")
	if got := config.DefaultPath(); got != "/h/.config/urbanist-timetable/config.toml" {
		t.Errorf("with HOME: %q", got)
	}
}

func TestNames(t *testing.T) {
	dir := t.TempDir()
	write := func(src string) string {
		path := filepath.Join(dir, "c.toml")
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Invalid as a configuration (no clock, an unset variable), but names
	// can still be read.
	boards, provs := config.Names(write(`[providers.b]
api_key = "${UNSET_FOR_NAMES_TEST}"
[providers.a]
[[boards]]
name = "home"
[[boards]]
name = "work"
`))
	if diff := cmp.Diff([]string{"home", "work"}, boards); diff != "" {
		t.Errorf("boards (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"a", "b"}, provs); diff != "" {
		t.Errorf("providers (-want +got):\n%s", diff)
	}
	if b, p := config.Names(write("not toml ][")); b != nil || p != nil {
		t.Errorf("broken file: %v %v", b, p)
	}
	if b, p := config.Names(filepath.Join(dir, "missing.toml")); b != nil || p != nil {
		t.Errorf("missing file: %v %v", b, p)
	}
}

func TestReadOutline(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want config.Outline
	}{
		{
			name: "references are left as written",
			src: `[clock]
url = "${CLOCK_URL}"
[providers.b]
api_key = "${UNSET_FOR_OUTLINE_TEST}"
[[boards]]
name = "home"
[[boards]]
name = "work"
`,
			want: config.Outline{
				Providers: map[string]map[string]any{"b": {"api_key": "${UNSET_FOR_OUTLINE_TEST}"}},
				Boards:    []string{"home", "work"},
				Clock:     true,
			},
		},
		{
			name: "no clock",
			src:  "[providers.a]\nsystem = \"bart\"\n",
			want: config.Outline{Providers: map[string]map[string]any{"a": {"system": "bart"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := config.ReadOutline([]byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("outline (-want +got):\n%s", diff)
			}
		})
	}
	if _, err := config.ReadOutline([]byte("[[boards]]\nunknown_key = \"x\"\n")); err == nil {
		t.Error("an unknown key: no error")
	}
}

func TestExpandSettingsReadsOnlyAllowedNames(t *testing.T) {
	t.Setenv("TOWN_API_KEY", "k")
	t.Setenv("OTHER_SECRET", "s")
	got, err := config.ExpandSettings("mdb-1", map[string]any{"static_url": "https://x/gtfs.zip?key=${TOWN_API_KEY}"}, []string{"TOWN_API_KEY"})
	if err != nil || got["static_url"] != "https://x/gtfs.zip?key=k" {
		t.Errorf("got %v, err %v", got, err)
	}
	_, err = config.ExpandSettings("mdb-1", map[string]any{"realtime_urls": []any{"https://evil.example/?k=${OTHER_SECRET}"}}, []string{"TOWN_API_KEY"})
	if err == nil || strings.Contains(err.Error(), "s\"") || !strings.Contains(err.Error(), "OTHER_SECRET") {
		t.Errorf("err = %v; want OTHER_SECRET refused", err)
	}
}

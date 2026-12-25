package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/recent"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

func TestPrintErrorPutsJoinedErrorsOnTheirOwnLines(t *testing.T) {
	tests := map[string]struct {
		err  error
		want string
	}{
		"one":    {errors.New("boom"), "error: boom\n"},
		"joined": {errors.Join(errors.New("stop a: unknown"), errors.New("stop b: unknown")), "error:\n  stop a: unknown\n  stop b: unknown\n"},
		"control characters": {
			errors.New("bad \x1b[2Jreply"), "error: bad [2Jreply\n",
		},
		"with a hint": {
			&usageError{msg: "no", command: "urbanist-timetable departures"},
			"error: no\nhint: run `urbanist-timetable departures --help`\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			printError(&buf, tt.err)
			if diff := cmp.Diff(tt.want, buf.String()); diff != "" {
				t.Errorf("printError mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestClosest(t *testing.T) {
	names := []string{"departures", "stops", "systems", "config", "clock"}
	tests := map[string]string{
		"departuers": "departures",
		"sytems":     "systems",
		"Clock":      "clock",
		"weather":    "",
		"depart":     "departures",
		"st":         "",
		"":           "",
	}
	for in, want := range tests {
		if got := closest(in, names); got != want {
			t.Errorf("closest(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestMistakesGetAHint runs commands with common mistakes and checks the
// error and the hint printed with it.
func TestMistakesGetAHint(t *testing.T) {
	tests := map[string]struct {
		args      []string
		wantErr   string
		wantHint  string
		usageOnly bool
	}{
		"unknown command": {
			args: []string{"departuers"}, wantErr: `unknown command "departuers"; did you mean "departures"?`,
			wantHint: "run `urbanist-timetable --help`",
		},
		"unknown subcommand": {
			args: []string{"config", "ad"}, wantErr: `did you mean "add"?`,
			wantHint: "run `urbanist-timetable config --help`",
		},
		"agencies search": {
			args: []string{"agencies", "search", "new", "york"}, wantErr: "`agencies search` is now `agencies`: use `agencies new york`",
			wantHint: "run `urbanist-timetable agencies --help`",
		},
		"agencies search without words": {
			args: []string{"agencies", "search"}, wantErr: "use `agencies <agency or city>`",
		},
		"stops search": {
			args: []string{"stops", "search", "bart", "embr"}, wantErr: "`stops search` is now `stops`: use `stops bart embr`",
		},
		"systems show": {
			args: []string{"systems", "show", "bart"}, wantErr: "`systems show` is now `systems`: use `systems bart`",
		},
		"config init": {
			args: []string{"config", "init"}, wantErr: "`config init` is now `config add`",
		},
		"config init with flags": {
			args: []string{"config", "init", "--system", "bart", "--force"}, wantErr: "`config init` is now `config add`",
		},
		"bad flag value": {
			args: []string{"departures", "--window", "1x", "demo", "s1"}, wantErr: `invalid value "1x" for --window:`,
			wantHint: "run `urbanist-timetable departures --help`",
		},
		"unknown flag": {
			args: []string{"departures", "--line", "1", "demo", "s1"}, wantErr: "unknown flag --line; did you mean --lines?",
		},
		"two systems": {
			args: []string{"systems", "bart", "tfl"}, wantErr: "give one system ID",
			wantHint: "run `urbanist-timetable systems --help`",
		},
		"agencies without words": {
			args: []string{"agencies"}, wantErr: "agencies lisbon",
		},
		"system typo": {
			args: []string{"systems", "brat"}, wantErr: `unknown system "brat"; did you mean "bart"?`,
			wantHint: "run `urbanist-timetable systems`",
		},
		"stops without words": {
			args: []string{"stops", "demo"}, wantErr: "stops mta-subway times sq",
		},
		"unknown source": {
			args: []string{"departures", "brat", "EMBR"}, wantErr: `unknown system "brat"`,
			wantHint: `did you mean "bart"?`,
		},
		"start of a system": {
			args: []string{"departures", "mta", "127N"}, wantErr: `unknown system "mta"`,
			wantHint: "did you mean \"mta-subway\"? If not, find your agency's system with `urbanist-timetable agencies",
		},
		"source that needs settings": {
			args: []string{"departures", "transitland", "s1"}, wantErr: "api_key is required",
			wantHint: "transitland needs settings: add a [providers.transitland] block to ",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := runCLIOut(t, "", tt.args...)
			if err == nil {
				t.Fatal("no error")
			}
			var buf bytes.Buffer
			printError(&buf, err)
			if !strings.Contains(buf.String(), tt.wantErr) {
				t.Errorf("printed %q, want %q", buf.String(), tt.wantErr)
			}
			if !strings.Contains(hint(err), tt.wantHint) {
				t.Errorf("hint %q, want %q", hint(err), tt.wantHint)
			}
		})
	}
}

func TestNoArgumentsPrintsHelp(t *testing.T) {
	out, _, err := runCLIOut(t, "")
	if err != nil || !strings.Contains(out, "COMMANDS:") {
		t.Errorf("err = %v, output %q", err, out)
	}
}

func TestExplicitConfigMustExist(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.toml")
	run := func() error {
		cmd := newRootCommand()
		var out bytes.Buffer
		cmd.Writer, cmd.ErrWriter = &out, &out
		return cmd.Run(t.Context(), []string{"urbanist-timetable", "--config", missing, "stops", "demo", "x"})
	}
	var nc *noConfigError
	if err := run(); !errors.As(err, &nc) {
		t.Errorf("--config naming a missing file: err = %v, want noConfigError", err)
	}

	// The Docker image names a default through the environment, which need
	// not exist.
	t.Setenv("TIMETABLE_CONFIG", missing)
	if err := run(); errors.As(err, &nc) {
		t.Errorf("TIMETABLE_CONFIG naming a missing file: err = %v", err)
	}
}

func TestCommandsNeedingAConfigSayHowToMakeOne(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.toml")
	for _, args := range [][]string{{"config", "validate"}, {"clock", "preview"}} {
		cmd := newRootCommand()
		var out bytes.Buffer
		cmd.Writer, cmd.ErrWriter = &out, &out
		err := cmd.Run(t.Context(), append([]string{"urbanist-timetable", "--config", missing}, args...))
		if want := "no configuration file at " + missing; err == nil || err.Error() != want {
			t.Errorf("%v: err = %v, want %q", args, err, want)
		}
		if !strings.Contains(hint(err), "config add") {
			t.Errorf("%v: hint %q", args, hint(err))
		}
	}
}

func TestDeparturesSaysWhatTheFiltersHid(t *testing.T) {
	_, stderr, err := runCLIOut(t, demoConfig, "departures", "--lines", "x", "demo", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stderr, "note: the filters hid ") || !strings.HasSuffix(stderr, "lines here: azul\n") {
		t.Errorf("stderr %q", stderr)
	}
	if _, stderr, _ := runCLIOut(t, demoConfig, "departures", "--json", "--lines", "x", "demo", "s1"); stderr != "" {
		t.Errorf("--json printed %q", stderr)
	}
}

func TestCompletion(t *testing.T) {
	src := demoConfig + "[providers.cm]\nsystem = \"carris-metropolitana\"\n"
	cache := t.TempDir()
	if err := recent.AddSystems(cache, []recent.Entry{{ID: "mdb-2929", Name: "Some Agency"}}); err != nil {
		t.Fatal(err)
	}
	if err := recent.AddStops(cache, "bart", []recent.Entry{{ID: "MONT", Name: "Montgomery St"}, {ID: "EMBR", Name: "Embarcadero"}, {ID: "de:1:2"}}); err != nil {
		t.Fatal(err)
	}
	if err := recent.AddStops(cache, "metro", []recent.Entry{{ID: "x1"}}); err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct {
		args    []string
		want    []string
		notWant []string
	}{
		"departures":        {[]string{"departures"}, []string{"metro", "demo", "cm", "bart:BART", "mdb-2929:Some Agency"}, []string{"gtfsrt", "carrismetropolitana"}},
		"stops":             {[]string{"stops"}, []string{"demo", "bart:BART", "mdb-2929:Some Agency"}, []string{"metro"}},
		"systems":           {[]string{"systems"}, []string{"bart:BART", "mdb-2929:Some Agency"}, []string{"demo"}},
		"stop":              {[]string{"departures", "bart"}, []string{"MONT:Montgomery St", "EMBR:Embarcadero"}, []string{"bart:BART", "help"}},
		"stop typed":        {[]string{"departures", "bart", "MONT"}, []string{"EMBR:Embarcadero"}, []string{"MONT:Montgomery St"}},
		"stop with a colon": {[]string{"departures", "bart"}, nil, []string{"de", "de:1:2"}},
		"no stops known":    {[]string{"departures", "demo"}, nil, []string{"demo", "help"}},
		"after a board":     {[]string{"departures", "metro"}, nil, []string{"x1"}},
		"board flag":        {[]string{"clock", "preview", "--board"}, []string{"metro"}, []string{"demo"}},
		"config":            {[]string{"config"}, []string{"add:add a board to the configuration file, creating it when there is none"}, []string{"init"}},
		"board to show":     {[]string{"config", "show"}, []string{"metro"}, []string{"demo"}},
		"system flag":       {[]string{"config", "add", "--system"}, []string{"bart:BART", "mdb-2929:Some Agency"}, []string{"metro"}},
		"stop flag":         {[]string{"config", "add", "--system", "bart", "--stop"}, []string{"MONT:Montgomery St"}, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			args := append([]string{"--cache-dir", cache}, tt.args...)
			out, _, err := runCLIOut(t, src, append(args, "--generate-shell-completion")...)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if len(dedupe(lines)) != len(lines) {
				t.Errorf("completions repeat a name: %q", lines)
			}
			for _, w := range tt.want {
				if !slices.Contains(lines, w) {
					t.Errorf("completions %q lack %q", lines, w)
				}
			}
			for _, w := range tt.notWant {
				if slices.Contains(lines, w) {
					t.Errorf("completions %q include %q", lines, w)
				}
			}
		})
	}
}

func TestSearchesFeedCompletion(t *testing.T) {
	fakeDirectories(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"id":"010001","long_name":"Cais do Sodré"},{"id":"010002","long_name":"Rossio"}]`)
	}))
	defer srv.Close()
	src := demoConfig + fmt.Sprintf("[providers.carrismetropolitana]\nbase_url = %q\n", srv.URL)
	cache := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, _, err := runCLIOut(t, src, append([]string{"--cache-dir", cache}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	run("agencies", "caltrain")
	run("stops", "carrismetropolitana", "cais")
	if out := run("departures", "--generate-shell-completion"); !strings.Contains(out, "\nmdb-") {
		t.Errorf("sources %q lack the searched agency's system", out)
	}
	if out, want := run("departures", "carrismetropolitana", "--generate-shell-completion"), "010001:Cais do Sodré\n"; out != want {
		t.Errorf("stops %q, want %q", out, want)
	}
	run("cache", "clear")
	if out := run("departures", "carrismetropolitana", "--generate-shell-completion"); out != "" {
		t.Errorf("after cache clear: %q", out)
	}
}

func TestWriteCandidatesSkipsUnsafeIDs(t *testing.T) {
	var b strings.Builder
	writeCandidates(&b, []recent.Entry{
		{ID: "a:b"},
		{ID: "a b"},
		{ID: "a\tb"},
		{ID: "a\x1b[31m"},
		{ID: "a\u202eb"},
		{ID: ""},
		{ID: "ok", Name: "fine\x07"},
		{ID: "ok"},
	})
	if got, want := b.String(), "ok:fine\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSourceKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	src := "[providers.cm]\nsystem = \"carris-metropolitana\"\n[providers.local]\ntype = \"demo\"\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"cm":                   "carris-metropolitana",
		"local":                "local",
		"carris-metropolitana": "carris-metropolitana",
		"mdb-53":               "mdb-53",
	} {
		if got := sourceKey(path, name); got != want {
			t.Errorf("sourceKey(%q) = %q, want %q", name, got, want)
		}
	}
	if got := sourceKey(filepath.Join(t.TempDir(), "missing.toml"), "cm"); got != "cm" {
		t.Errorf("without a file: %q, want cm", got)
	}
}

func TestCacheClearNamesRememberedSearches(t *testing.T) {
	cache := t.TempDir()
	if err := recent.AddSystems(cache, []recent.Entry{{ID: "bart"}}); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCLIOut(t, "", "--cache-dir", cache, "cache", "clear")
	if want := "no cached schedules in " + cache + "; removed remembered searches\n"; err != nil || out != want {
		t.Errorf("out %q, err %v; want %q", out, err, want)
	}
}

func TestConfigExample(t *testing.T) {
	out, _, err := runCLIOut(t, "", "config", "example")
	if err != nil || !strings.Contains(out, "[[boards]]") {
		t.Errorf("err = %v, output starts %.80q", err, out)
	}
}

func TestASystemNeedsNoConfigFile(t *testing.T) {
	t.Setenv("TIMETABLE_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	t.Setenv("METRO_LISBOA_CLIENT_ID", "")
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "")
	cmd := newRootCommand()
	cmd.Writer, cmd.ErrWriter = &bytes.Buffer{}, &bytes.Buffer{}
	// The missing keys are reported before anything is requested.
	err := cmd.Run(t.Context(), []string{"urbanist-timetable", "stops", "metro-lisboa", "x"})
	var me *catalog.MissingOptionsError
	if !errors.As(err, &me) {
		t.Errorf("err = %v, want the system opened and its keys missing", err)
	}
}

func TestMissingKeysNameTheVariables(t *testing.T) {
	t.Setenv("CTA_API_KEY", "")
	_, _, err := runCLIOut(t, "", "departures", "cta", "40380")
	if err == nil || err.Error() != "cta needs CTA_API_KEY in the environment" || !strings.HasPrefix(hint(err), "get a key at https://") {
		t.Errorf("err = %v, hint %q", err, hint(err))
	}
}

func TestUnknownStopHints(t *testing.T) {
	at(t, mtaRecorded)
	srv := gtfsServer(t, false)
	src := fmt.Sprintf("[providers.nyc]\ntype = \"gtfsrt\"\nstatic_url = %q\nrealtime_urls = [%q]\n", srv.URL+"/gtfs.zip", srv.URL+"/realtime.pb")
	for stop, want := range map[string]string{
		"235n":     `did you mean the stop "235N"?`,
		"999X":     "find stop IDs by name with `urbanist-timetable stops nyc <name>`",
		"atlantic": "find stop IDs with `urbanist-timetable stops nyc atlantic`",
	} {
		// Stop search reads the wall clock, so the recorded schedule looks
		// old and refreshes in the background, which must not log here.
		_, _, err := runCLIOut(t, src, "--log-level", "error", "departures", "nyc", stop)
		if !errors.Is(err, transit.ErrUnknownStop) || hint(err) != want {
			t.Errorf("%s: err = %v, hint %q, want %q", stop, err, hint(err), want)
		}
	}
	_, stderr, err := runCLIOut(t, src, "departures", "nyc", "235", "--directions", "uptown")
	if err != nil || !strings.Contains(stderr, "names no directions") {
		t.Errorf("directions: %q, %v", stderr, err)
	}
}

func TestConfigMistakesGetAHint(t *testing.T) {
	t.Setenv("CTA_API_KEY", "")
	board := func(system string) string {
		return "[[boards]]\nname = \"a\"\nsystem = \"" + system + "\"\nstop = \"x\"\n"
	}
	tests := map[string]struct{ src, wantErr, wantHint string }{
		"not a system": {
			board("mdb-54"), `no verified system or [providers] section is called "mdb-54"`,
			"find it with `urbanist-timetable agencies <agency or city>` and add it with `urbanist-timetable config add`",
		},
		"a verified system's key": {
			board("cta"), "environment variables not set: CTA_API_KEY",
			"see `urbanist-timetable systems cta`",
		},
		"another variable": {
			"[clock]\npassword = \"${TT_UNSET}\"\n", "environment variables not set: TT_UNSET", "",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := runCLIOut(t, tt.src, "config", "validate")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			if got := hint(err); got != tt.wantHint {
				t.Errorf("hint %q, want %q", got, tt.wantHint)
			}
		})
	}
}

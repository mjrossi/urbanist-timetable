package main

import (
	"bufio"
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// startConfig writes the file `config init --system bart --stop EMBR`
// would, plus extra, and returns its path.
func startConfig(t *testing.T, extra string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	run := newRootCommand()
	run.Writer, run.ErrWriter, run.Reader = &bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader("")
	if err := run.Run(t.Context(), []string{"urbanist-timetable", "--config", path, "config", "init", "--system", "bart", "--stop", "EMBR"}); err != nil {
		t.Fatal(err)
	}
	if extra != "" {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(extra); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func runAdd(t *testing.T, path string, args ...string) (string, error) {
	t.Helper()
	cmd := newRootCommand()
	var out bytes.Buffer
	cmd.Writer, cmd.ErrWriter, cmd.Reader = &out, &bytes.Buffer{}, strings.NewReader("")
	err := cmd.Run(t.Context(), append([]string{"urbanist-timetable", "--config", path, "config", "add"}, args...))
	return out.String(), err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestConfigAdd(t *testing.T) {
	type stop struct{ Board, Provider, Stop, Layout string }
	tests := []struct {
		name   string
		extra  string
		args   []string
		out    string
		stops  []stop
		blocks []string
	}{
		{
			name:   "same system reuses its block",
			args:   []string{"--system", "bart", "--stop", "MONT", "--lines", "Red-S"},
			out:    "Added board bart-mont to PATH.\nTry: urbanist-timetable departures bart-mont\n",
			stops:  []stop{{"bart-embr", "bart", "EMBR", ""}, {"bart-mont", "bart", "MONT", ""}},
			blocks: []string{"bart"},
		},
		{
			name:   "another system gets a block",
			args:   []string{"--system", "mta-subway", "--stop", "127N", "--name", "times", "--layout", "rows"},
			out:    "Added board times to PATH, with [providers.mta-subway].\nTry: urbanist-timetable departures times\n",
			stops:  []stop{{"bart-embr", "bart", "EMBR", ""}, {"times", "mta-subway", "127N", "rows"}},
			blocks: []string{"bart", "mta-subway"},
		},
		{
			name:   "a block name in use for another system",
			extra:  "\n[providers.mta-subway]\nsystem = \"bart\"\n",
			args:   []string{"--system", "mta-subway", "--stop", "127N", "--layout", "departure"},
			out:    "Added board mta-subway-127n to PATH, with [providers.mta-subway-2].\nTry: urbanist-timetable departures mta-subway-127n\n",
			stops:  []stop{{"bart-embr", "bart", "EMBR", ""}, {"mta-subway-127n", "mta-subway-2", "127N", ""}},
			blocks: []string{"bart", "mta-subway", "mta-subway-2"},
		},
		{
			name:   "a default board name in use",
			args:   []string{"--system", "bart", "--stop", "EMBR"},
			out:    "Added board bart-embr-2 to PATH.\nTry: urbanist-timetable departures bart-embr-2\n",
			stops:  []stop{{"bart-embr", "bart", "EMBR", ""}, {"bart-embr-2", "bart", "EMBR", ""}},
			blocks: []string{"bart"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := startConfig(t, tt.extra)
			before := readFile(t, path)
			out, err := runAdd(t, path, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.ReplaceAll(tt.out, "PATH", path); out != want {
				t.Errorf("output %q, want %q", out, want)
			}
			after := readFile(t, path)
			if !strings.HasPrefix(after, before) {
				t.Errorf("the file was not appended to:\n%s", after)
			}
			cfg, err := config.Parse([]byte(after), func(string) (string, bool) { return "x", true })
			if err != nil {
				t.Fatal(err)
			}
			var stops []stop
			for _, b := range cfg.Boards {
				for _, s := range b.Stops {
					stops = append(stops, stop{b.Name, s.Provider, s.Stop, string(b.Clock.Layout)})
				}
			}
			if diff := cmp.Diff(tt.stops, stops); diff != "" {
				t.Errorf("stops (-want +got):\n%s", diff)
			}
			outline, err := config.ReadOutline([]byte(after))
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.blocks, slices.Sorted(maps.Keys(outline.Providers))); diff != "" {
				t.Errorf("blocks (-want +got):\n%s", diff)
			}
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("file mode %v, %v", fi.Mode(), err)
			}
		})
	}
}

func TestConfigAddLeavesTheFileAlone(t *testing.T) {
	tests := []struct {
		name  string
		extra string
		args  []string
		err   string
	}{
		{"a board name in use", "", []string{"--system", "bart", "--stop", "MONT", "--name", "bart-embr"}, "already exists"},
		{"a bad layout", "", []string{"--system", "bart", "--stop", "MONT", "--layout", "big"}, "must be departure, rows or grid"},
		{"no stop", "", []string{"--system", "bart"}, "config add --system"},
		{"an invalid file", "\n[[boards]]\nunknown_key = \"x\"\n", []string{"--system", "bart", "--stop", "MONT"}, "fix "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := startConfig(t, tt.extra)
			before := readFile(t, path)
			_, err := runAdd(t, path, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("err = %v, want one with %q", err, tt.err)
			}
			if after := readFile(t, path); after != before {
				t.Errorf("the file changed:\n%s", after)
			}
		})
	}
}

func TestConfigAddToAFileThatCannotTakeABoard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	// Valid, but [[boards]] cannot follow boards written as an array.
	const src = "boards = [{ name = \"a\", stops = [{ provider = \"bart\", stop = \"EMBR\" }] }]\n\n[providers.bart]\nsystem = \"bart\"\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runAdd(t, path, "--system", "bart", "--stop", "MONT")
	if err == nil || !strings.Contains(err.Error(), "would make an invalid file") {
		t.Errorf("err = %v", err)
	}
	if readFile(t, path) != src {
		t.Error("the file changed")
	}
}

func TestConfigAddWithoutAFile(t *testing.T) {
	_, err := runAdd(t, filepath.Join(t.TempDir(), "none.toml"), "--system", "bart", "--stop", "MONT")
	if err == nil || !strings.Contains(err.Error(), "config init") {
		t.Errorf("err = %v, want a hint to run config init", err)
	}
}

func TestConfigAddStdout(t *testing.T) {
	path := startConfig(t, "")
	before := readFile(t, path)
	out, err := runAdd(t, path, "--system", "bart", "--stop", "MONT", "--stdout")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, before) || !strings.Contains(out, `stop = "MONT"`) {
		t.Errorf("output:\n%s", out)
	}
	if readFile(t, path) != before {
		t.Error("--stdout changed the file")
	}
}

func TestConfigAddFollowsALink(t *testing.T) {
	path := startConfig(t, "")
	link := filepath.Join(t.TempDir(), "link.toml")
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}
	if _, err := runAdd(t, link, "--system", "bart", "--stop", "MONT"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v, %v", fi, err)
	}
	if !strings.Contains(readFile(t, path), `stop = "MONT"`) {
		t.Error("the linked file lacks the board")
	}
}

func TestFindBlock(t *testing.T) {
	blocks := map[string]map[string]any{
		"metro":  {"system": "metro-lisboa", "client_id": "${ID}"},
		"carris": {"type": "gtfsrt", "static_url": "https://example.com/carris.zip"},
		"cp":     {"type": "transitland", "feed": "f-eyc-cp", "api_key": "${TRANSITLAND_API_KEY}"},
	}
	tests := []struct {
		name     string
		settings map[string]any
		want     string
	}{
		{"catalog system", map[string]any{"system": "metro-lisboa"}, "metro"},
		{"same schedule", map[string]any{"type": "gtfsrt", "static_url": "https://example.com/carris.zip", "realtime_urls": []any{"x"}}, "carris"},
		{"same feed", map[string]any{"type": "transitland", "feed": "f-eyc-cp"}, "cp"},
		{"another schedule", map[string]any{"type": "gtfsrt", "static_url": "https://example.com/other.zip"}, ""},
		{"same URL, another type", map[string]any{"type": "transitland", "static_url": "https://example.com/carris.zip"}, ""},
		{"another system", map[string]any{"system": "bart"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := findBlock(blocks, tt.settings)
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("findBlock = %q, %v; want %q", got, ok, tt.want)
			}
		})
	}
}

func TestUnused(t *testing.T) {
	long := strings.Repeat("a", 32)
	tests := []struct {
		name  string
		taken []string
		want  string
	}{
		{"free", []string{"x"}, "free"},
		{"home", []string{"home"}, "home-2"},
		{"home", []string{"home", "home-2"}, "home-3"},
		{long, []string{long}, strings.Repeat("a", 30) + "-2"},
	}
	for _, tt := range tests {
		if got := unused(tt.name, tt.taken); got != tt.want {
			t.Errorf("unused(%q, %v) = %q, want %q", tt.name, tt.taken, got, tt.want)
		}
	}
}

func TestPrompterForAnotherBoard(t *testing.T) {
	tests := []struct {
		name       string
		askLayouts bool
		given      boardAnswers
		input      string
		board      string
		layout     render.Layout
	}{
		// A taken name is refused, and the suggestion avoids it.
		{"without a clock", false, boardAnswers{}, "mta-subway\ntimes\n1\n\ntimes-sq-42-st\n\n", "times-sq-42-st-2", ""},
		{"with a clock", true, boardAnswers{}, "mta-subway\ntimes\n1\n\n\nbig\nGrid\n", "times-sq-42-st-2", render.LayoutGrid},
		// Flags answer their questions, so only the system and stop are asked.
		{"with flags", false, boardAnswers{lines: []string{"1"}, board: "work", layout: render.LayoutRows}, "mta-subway\ntimes\n1\n", "work", render.LayoutRows},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			p := withCatalog(prompter{
				in:  bufio.NewReader(strings.NewReader(tt.input)),
				out: &out,
				open: func(chosenSystem) (transit.Provider, error) {
					return fakeSource{stops: []transit.Stop{{ID: "127", Name: "Times Sq-42 St"}}}, nil
				},
				taken:      []string{"times-sq-42-st"},
				given:      tt.given,
				askLayouts: tt.askLayouts,
			})
			a, err := p.ask(t.Context())
			if err != nil {
				t.Fatalf("%v; prompts:\n%s", err, out.String())
			}
			if a.board != tt.board || a.layout != tt.layout {
				t.Errorf("board %q, layout %q; want %q, %q", a.board, a.layout, tt.board, tt.layout)
			}
			if asked := strings.Contains(out.String(), "Clock layout"); asked != tt.askLayouts {
				t.Errorf("asked for a layout: %v; prompts:\n%s", asked, out.String())
			}
			for prompt, given := range map[string]bool{"Only some lines": tt.given.lines != nil, "Board name": tt.given.board != ""} {
				if asked := strings.Contains(out.String(), prompt); asked == given {
					t.Errorf("asked %q: %v; prompts:\n%s", prompt, asked, out.String())
				}
			}
		})
	}
}

func TestGivenAnswers(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want boardAnswers
		err  string
	}{
		{"none", nil, boardAnswers{}, ""},
		{"all", []string{"--lines", "1,2", "--name", "work", "--layout", "Grid"}, boardAnswers{lines: []string{"1", "2"}, board: "work", layout: render.LayoutGrid}, ""},
		{"bad layout", []string{"--layout", "big"}, boardAnswers{}, "must be departure, rows or grid"},
		{"bad name", []string{"--name", "a b"}, boardAnswers{}, "must be 1-32 letters"},
		{"taken name", []string{"--name", "home"}, boardAnswers{}, "already exists"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				got boardAnswers
				err error
			)
			c := &cli.Command{Name: "add", Flags: boardFlags(), Action: func(_ context.Context, c *cli.Command) error {
				got, err = givenAnswers(c, []string{"home"})
				return nil
			}}
			if rerr := c.Run(t.Context(), append([]string{"add"}, tt.args...)); rerr != nil {
				t.Fatal(rerr)
			}
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("error %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(boardAnswers{}, chosenSystem{})); diff != "" {
				t.Errorf("answers (-want +got):\n%s", diff)
			}
		})
	}
}

// The stop search opens the block the board will read, found by its
// system rather than by its name.
func TestOpenChosen(t *testing.T) {
	bart, _ := catalog.Get("bart")
	sys := catalogChoice(bart)
	for _, tt := range []struct {
		name, file, err string
	}{
		{"no block", "", ""},
		{"a block named for another system", "[providers.bart]\nsystem = \"mta-subway\"\napi_key = \"${UNSET_FOR_OPEN_CHOSEN}\"\n", ""},
		{"a block for the system", "[providers.home]\nsystem = \"bart\"\napi_key = \"${UNSET_FOR_OPEN_CHOSEN}\"\n", "providers.home"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tt.file), 0o600); err != nil {
				t.Fatal(err)
			}
			existing, err := config.ReadOutline([]byte(tt.file))
			if err != nil {
				t.Fatal(err)
			}
			_, err = openChosen(t.Context(), path, existing, sys, nil)
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("error %v, want %q", err, tt.err)
			}
		})
	}
}

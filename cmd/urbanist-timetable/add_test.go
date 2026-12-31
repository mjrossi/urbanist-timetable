package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// startConfig writes the file `config add --system bart --stop EMBR`
// would, plus extra, and returns its path.
func startConfig(t *testing.T, extra string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	run := newRootCommand()
	run.Writer, run.ErrWriter, run.Reader = &bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader("")
	if err := run.Run(t.Context(), []string{"urbanist-timetable", "--config", path, "config", "add", "--system", "bart", "--stop", "EMBR"}); err != nil {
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

func loadFile(t *testing.T, path string) (*config.Config, error) {
	t.Helper()
	return config.Parse([]byte(readFile(t, path)), os.LookupEnv)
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
			name:  "the same system",
			args:  []string{"--system", "bart", "--stop", "MONT", "--lines", "Red-S"},
			out:   "Added board bart-mont to PATH.\nTry: urbanist-timetable departures bart-mont\n",
			stops: []stop{{"bart-embr", "bart", "EMBR", ""}, {"bart-mont", "bart", "MONT", ""}},
		},
		{
			name:  "another verified system",
			args:  []string{"--system", "mta-subway", "--stop", "127N", "--name", "times", "--layout", "rows"},
			out:   "Added board times to PATH.\nTry: urbanist-timetable departures times\n",
			stops: []stop{{"bart-embr", "bart", "EMBR", ""}, {"times", "mta-subway", "127N", "rows"}},
		},
		{
			name:   "a block name in use for another system",
			extra:  "\n[providers.mta-subway]\nsystem = \"tfl\"\n",
			args:   []string{"--system", "mta-subway", "--stop", "127N", "--layout", "departure"},
			out:    "Added board mta-subway-127n to PATH, with [providers.mta-subway-2].\nTry: urbanist-timetable departures mta-subway-127n\n",
			stops:  []stop{{"bart-embr", "bart", "EMBR", ""}, {"mta-subway-127n", "mta-subway-2", "127N", ""}},
			blocks: []string{"mta-subway", "mta-subway-2"},
		},
		{
			name:  "a default board name in use",
			args:  []string{"--system", "bart", "--stop", "EMBR"},
			out:   "Added board bart-embr-2 to PATH.\nTry: urbanist-timetable departures bart-embr-2\n",
			stops: []stop{{"bart-embr", "bart", "EMBR", ""}, {"bart-embr-2", "bart", "EMBR", ""}},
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
			if tt.blocks == nil && !strings.HasPrefix(after, before) {
				t.Errorf("the file was not appended to:\n%s", after)
			}
			cfg, err := config.Parse([]byte(after), func(string) (string, bool) { return "x", true })
			if err != nil {
				t.Fatal(err)
			}
			var stops []stop
			for _, b := range cfg.Boards {
				for _, s := range b.Stops {
					stops = append(stops, stop{b.Name, s.System, s.ID, string(b.Clock.Layout)})
				}
			}
			if diff := cmp.Diff(tt.stops, stops); diff != "" {
				t.Errorf("stops (-want +got):\n%s", diff)
			}
			file, err := config.Decode([]byte(after))
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.blocks, slices.Sorted(maps.Keys(file.Blocks()))); diff != "" {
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
	const src = "boards = [{ name = \"a\", stops = [{ system = \"bart\", stop = \"EMBR\" }] }]\n\n[providers.bart]\nsystem = \"bart\"\n"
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

func TestConfigAddCreatesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "config.toml")
	run := func(args ...string) (string, error) {
		cmd := newRootCommand()
		var out, errOut bytes.Buffer
		cmd.Writer, cmd.ErrWriter = &out, &errOut
		cmd.Reader = strings.NewReader("")
		err := cmd.Run(t.Context(), append([]string{"urbanist-timetable", "--config", path, "config", "add"}, args...))
		return out.String(), err
	}

	out, err := run("--system", "bart", "--stop", "EMBR", "--lines", "Red-S")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Saved " + path + ".\nTry: urbanist-timetable departures\n"; out != want {
		t.Errorf("output %q, want %q", out, want)
	}
	cfg, err := loadFile(t, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Boards) != 1 || cfg.Boards[0].Name != "bart-embr" || cfg.Boards[0].Stops[0].ID != "EMBR" || cfg.Boards[0].Stops[0].Lines[0] != "Red-S" {
		t.Errorf("boards %+v", cfg.Boards)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v, %v", fi.Mode(), err)
	}

	if diff := cmp.Diff(configedit.Header, readFile(t, path)[:len(configedit.Header)]); diff != "" {
		t.Errorf("header (-want +got):\n%s", diff)
	}

	// Another add keeps the first board.
	if _, err := run("--system", "bart", "--stop", "MONT", "--name", "work"); err != nil {
		t.Fatal(err)
	}
	if cfg, err := loadFile(t, path); err != nil || len(cfg.Boards) != 2 || cfg.Boards[1].Name != "work" {
		t.Errorf("after a second add: %+v, %v", cfg, err)
	}

	out, err = run("--system", "metro-lisboa", "--stop", "MP", "--stdout")
	if err != nil || !strings.HasSuffix(out, "system = \"metro-lisboa\"\nstop = \"MP\"\n") || strings.Contains(out, "[providers") {
		t.Errorf("--stdout: %q, %v", out, err)
	}

	out, err = run("--system", "bart", "--stop", "EMBR", "--layout", "grid", "--stdout")
	if err != nil || !strings.Contains(out, "\nclock = { layout = \"grid\" }\n") {
		t.Errorf("--layout: %q, %v", out, err)
	}

	usage := map[string][]string{
		"bad layout":     {"--system", "bart", "--stop", "x", "--layout", "big"},
		"no flags":       nil,
		"no stop":        {"--system", "bart"},
		"unknown system": {"--system", "sf-brat", "--stop", "x"},
		"bad name":       {"--system", "bart", "--stop", "x", "--name", "my board"},
	}
	for name, args := range usage {
		t.Run(name, func(t *testing.T) {
			if _, err := run(append(args, "--stdout")...); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestConfigAddFromADirectorySystem(t *testing.T) {
	fakeDirectories(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	cmd := newRootCommand()
	var out, errOut bytes.Buffer
	cmd.Writer, cmd.ErrWriter = &out, &errOut
	cmd.Reader = strings.NewReader("")
	t.Setenv("CALTRAIN_API_KEY", "")
	if err := cmd.Run(t.Context(), []string{"urbanist-timetable", "--config", path, "config", "add", "--system", "mdb-54", "--stop", "70011"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Set CALTRAIN_API_KEY in the environment") {
		t.Errorf("output %q does not name the key", out.String())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{"# From the Mobility Database (mdb-54).", "[providers.caltrain]\nstatic_url = ", "# Get a key: https://511.org/open-data/token\n", "api_key=${CALTRAIN_API_KEY}", "system = \"caltrain\"", "name = \"caltrain-70011\""} {
		if !strings.Contains(src, want) {
			t.Errorf("config lacks %q:\n%s", want, src)
		}
	}
	t.Setenv("CALTRAIN_API_KEY", "k")
	if _, err := loadFile(t, path); err != nil {
		t.Errorf("written config does not load: %v", err)
	}
}

func TestConfigAddToADanglingLink(t *testing.T) {
	dir := t.TempDir()
	link, target := filepath.Join(dir, "link.toml"), filepath.Join(dir, "gone.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	_, err := runAdd(t, link, "--system", "bart", "--stop", "MONT")
	if err == nil || !strings.Contains(err.Error(), "link to a file that does not exist") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Lstat(target); err == nil {
		t.Error("the link's target was created")
	}
}

func TestConfigAddInterruptedBeforeTheCheckSavesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cmd := newRootCommand()
	cmd.Writer, cmd.ErrWriter, cmd.Reader = &bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader("")
	err := cmd.Run(ctx, []string{
		"urbanist-timetable", "--config", path, "--cache-dir", t.TempDir(), "config", "add",
		"--system", "town", "--static", "http://127.0.0.1:1/g.zip?key=${TT_UNSET}", "--stop", "1",
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the file was saved")
	}
}

func TestConfigAddToAnEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runAdd(t, path, "--system", "bart", "--stop", "MONT"); err != nil || !strings.HasPrefix(out, "Added board bart-mont") {
		t.Errorf("out %q, err %v", out, err)
	}
	if _, err := loadFile(t, path); err != nil {
		t.Error(err)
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

func TestPrompterForAnotherBoard(t *testing.T) {
	tests := []struct {
		name       string
		askLayouts bool
		given      configedit.Board
		input      string
		board      string
		layout     render.Layout
	}{
		// A taken name is refused, and the suggestion avoids it.
		{"without a clock", false, configedit.Board{}, "mta-subway\ntimes\n1\n\ntimes-sq-42-st\n\n", "times-sq-42-st-2", ""},
		{"with a clock", true, configedit.Board{}, "mta-subway\ntimes\n1\n\n\nbig\nGrid\n", "times-sq-42-st-2", render.LayoutGrid},
		// Flags answer their questions, so only the system and stop are asked.
		{"with flags", false, configedit.Board{Lines: []string{"1"}, Name: "work", Layout: render.LayoutRows}, "mta-subway\ntimes\n1\n", "work", render.LayoutRows},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			p := withCatalog(prompter{
				in:  bufio.NewReader(strings.NewReader(tt.input)),
				out: &out,
				open: func(directory.System, directory.Block) (transit.Provider, []string, error) {
					return fakeSource{stops: []transit.Stop{{ID: "127", Name: "Times Sq-42 St"}}}, nil, nil
				},
				taken:      []string{"times-sq-42-st"},
				given:      tt.given,
				askLayouts: tt.askLayouts,
			})
			a, err := p.ask(t.Context())
			if err != nil {
				t.Fatalf("%v; prompts:\n%s", err, out.String())
			}
			if a.Name != tt.board || a.Layout != tt.layout {
				t.Errorf("board %q, layout %q; want %q, %q", a.Name, a.Layout, tt.board, tt.layout)
			}
			if asked := strings.Contains(out.String(), "Clock layout"); asked != tt.askLayouts {
				t.Errorf("asked for a layout: %v; prompts:\n%s", asked, out.String())
			}
			for prompt, given := range map[string]bool{"Only some lines": tt.given.Lines != nil, "Board name": tt.given.Name != ""} {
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
		want configedit.Board
		err  string
	}{
		{"none", nil, configedit.Board{}, ""},
		{"all", []string{"--lines", "1,2", "--name", "work", "--layout", "Grid"}, configedit.Board{Lines: []string{"1", "2"}, Name: "work", Layout: render.LayoutGrid}, ""},
		{"empty lines", []string{"--lines", ""}, configedit.Board{Lines: []string{}}, ""},
		{"bad layout", []string{"--layout", "big"}, configedit.Board{}, "must be departure, rows or grid"},
		{"bad name", []string{"--name", "a b"}, configedit.Board{}, "must be 1-32 letters"},
		{"taken name", []string{"--name", "home"}, configedit.Board{}, "already exists"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				got configedit.Board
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
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("answers (-want +got):\n%s", diff)
			}
		})
	}
}

func TestConfigAddChecksTheStop(t *testing.T) {
	at(t, mtaRecorded)
	srv := gtfsServer(t, false)
	src := "[providers.nyc]\nsystem = \"mta-subway\"\nstatic_url = \"" + srv.URL + "/gtfs.zip\"\nrealtime_urls = [\"" + srv.URL + "/realtime.pb\"]\n"
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	// As in TestUnknownStopHints, a background refresh must not log.
	t.Setenv("TIMETABLE_LOG_LEVEL", "error")
	_, err := runAdd(t, path, "--system", "mta-subway", "--stop", "235", "--stop", "999")
	if !errors.Is(err, transit.ErrUnknownStop) || !strings.Contains(err.Error(), "nothing was saved") || !strings.Contains(err.Error(), "999") {
		t.Errorf("err = %v, want stop 999 refused", err)
	}
	if got := readFile(t, path); got != src {
		t.Errorf("the file changed:\n%s", got)
	}
	if _, err := runAdd(t, path, "--system", "mta-subway", "--stop", "235"); err != nil {
		t.Errorf("a stop that exists: %v", err)
	}
}

// A stop that cannot be checked, here because tests reach no live server,
// is saved with a warning.
func TestConfigAddWithoutAnAnswer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cmd := newRootCommand()
	var errOut bytes.Buffer
	cmd.Writer, cmd.ErrWriter, cmd.Reader = &bytes.Buffer{}, &errOut, strings.NewReader("")
	err := cmd.Run(t.Context(), []string{"urbanist-timetable", "--config", path, "--cache-dir", "off", "config", "add", "--system", "bart", "--stop", "EMBR"})
	if err != nil || !strings.Contains(errOut.String(), "warning: could not check stop EMBR") {
		t.Errorf("err %v, stderr %q", err, errOut.String())
	}
	if _, err := loadFile(t, path); err != nil {
		t.Error(err)
	}
}

// With a feed down, an unknown stop cannot be told from a quiet one.
func TestConfigAddWarnsWhenAFeedIsDown(t *testing.T) {
	at(t, mtaRecorded)
	srv := gtfsServer(t, true)
	src := "[providers.nyc]\nsystem = \"mta-subway\"\nstatic_url = \"" + srv.URL + "/gtfs.zip\"\nrealtime_urls = [\"" + srv.URL + "/realtime.pb\"]\n"
	_, stderr, err := runCLIOut(t, src, "--log-level", "error", "config", "add", "--system", "mta-subway", "--stop", "BOGUS", "--lines", "1")
	if err != nil || !strings.Contains(stderr, "warning: could not check stop BOGUS") || strings.Contains(stderr, "nothing on 1") {
		t.Errorf("err %v, stderr %q", err, stderr)
	}
}

func TestConfigAddWithoutKeysSaysTheStopIsUnchecked(t *testing.T) {
	t.Setenv("METRO_LISBOA_CLIENT_ID", "")
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "")
	_, stderr, err := runCLIOut(t, "[providers.demo]\n", "config", "add", "--system", "metro-lisboa", "--stop", "NOPE")
	if err != nil || !strings.Contains(stderr, "warning: could not check the stops: METRO_LISBOA_CLIENT_ID and METRO_LISBOA_CLIENT_SECRET not set") {
		t.Errorf("err %v, stderr %q", err, stderr)
	}
}

// townServer serves a schedule of the stop 235, Town Hall, and fails the
// test for any other request. It fixes the clock to when the schedule runs.
func townServer(t *testing.T) *httptest.Server {
	t.Helper()
	at(t, time.Date(2026, 11, 23, 13, 0, 0, 0, time.UTC))
	t.Setenv("TIMETABLE_LOG_LEVEL", "error")
	t.Setenv("TOWN_API_KEY", "")
	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	for name, text := range map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nt,Town,https://town.example,UTC\n",
		"routes.txt":     "route_id,route_short_name,route_type\nr,9,3\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\n235,Town Hall,1,1\n236,Harbor,1,1.1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nall,1,1,1,1,1,1,1,20260101,20271231\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign\nr,all,t1,Harbor\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nt1,13:30:00,13:30:00,235,1\nt1,13:40:00,13:40:00,236,2\n",
	} {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(f, text)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gtfs.zip" {
			t.Errorf("asked for %s without its key", r.URL.Path)
		}
		_, _ = w.Write(zipped.Bytes())
	}))
	t.Cleanup(srv.Close)
	return srv
}

// keyedFeed makes mdb-1 a system whose live feed needs TOWN_API_KEY and
// whose schedule does not.
func keyedFeed(t *testing.T) {
	t.Helper()
	srv := townServer(t)
	fakeDirectories(t)
	csv := "id,data_type,entity_type,provider,static_reference,urls.direct_download,urls.authentication_type,urls.authentication_info,urls.api_key_parameter_name,status\n" +
		"mdb-1,gtfs,,Town,," + srv.URL + "/gtfs.zip,0,,,active\n" +
		"mdb-2,gtfs_rt,tu,Town,mdb-1," + srv.URL + "/realtime.pb,1,https://town.example/key,key,active\n"
	list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, csv) }))
	t.Cleanup(list.Close)
	directoryURLs.mobilityDB = list.URL
}

func TestConfigAddWithoutAKeyChecksTheSchedule(t *testing.T) {
	keyedFeed(t)
	_, _, err := runCLIOut(t, "", "config", "add", "--system", "mdb-1", "--stop", "999")
	if !errors.Is(err, transit.ErrUnknownStop) {
		t.Errorf("err = %v, want stop 999 refused", err)
	}
	out, stderr, err := runCLIOut(t, "", "config", "add", "--system", "mdb-1", "--stop", "235")
	if err != nil || !strings.Contains(stderr, "note: checked against the schedule only, as TOWN_API_KEY is not set") || !strings.Contains(out, "Set TOWN_API_KEY in the environment, then try: ") {
		t.Errorf("err %v, stdout %q, stderr %q", err, out, stderr)
	}
}

// A verified system gets no section, so nothing in the file names its key.
func TestConfigAddNamesAVerifiedSystemsKey(t *testing.T) {
	t.Setenv("CTA_API_KEY", "")
	out, _, err := runCLIOut(t, "", "config", "add", "--system", "cta", "--stop", "40380")
	if err != nil || !strings.Contains(out, "Set CTA_API_KEY in the environment, then try: ") || !strings.Contains(out, "\nGet a key at https://www.transitchicago.com/") || strings.Contains(out, "[providers") {
		t.Errorf("err %v, output %q", err, out)
	}
	t.Setenv("TFL_APP_KEY", "")
	out, _, err = runCLIOut(t, "", "config", "add", "--system", "tfl", "--stop", "940GZZLUKSX")
	if err != nil || !strings.Contains(out, "Optional: TFL_APP_KEY in the environment.\n") {
		t.Errorf("err %v, output %q", err, out)
	}
}

func TestConfigAddRefusesTheOldFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(oldConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runAdd(t, path, "--system", "bart", "--stop", "MONT")
	if !errors.Is(err, configedit.ErrOldFormat) || !strings.Contains(hint(err), "config tidy") {
		t.Errorf("err = %v, hint %q", err, hint(err))
	}
	if readFile(t, path) != oldConfig {
		t.Error("the file changed")
	}
}

func TestConfigAddChecksWithTheBlocksOwnKey(t *testing.T) {
	t.Setenv("METRO_LISBOA_CLIENT_ID", "")
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "")
	src := "[providers.metro]\nsystem = \"metro-lisboa\"\nclient_id = \"a\"\nclient_secret = \"b\"\n"
	_, stderr, err := runCLIOut(t, src, "config", "add", "--system", "metro-lisboa", "--stop", "MP")
	if err != nil || !strings.Contains(stderr, "could not check stop MP") {
		t.Errorf("err %v, stderr %q; want the check tried", err, stderr)
	}
}

func TestConfigAddToAReadOnlyFolder(t *testing.T) {
	for name, src := range map[string]string{"an existing file": "[providers.demo]\n", "a new file": ""} {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.toml")
		if src != "" {
			if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		_, err := runAdd(t, path, "--system", "bart", "--stop", "MONT")
		if err == nil {
			t.Skip("this user can write anywhere")
		}
		if !strings.Contains(hint(err), "--stdout") || !strings.Contains(err.Error(), "could not save "+path) {
			t.Errorf("%s: err = %v, hint %q", name, err, hint(err))
		}
	}
}

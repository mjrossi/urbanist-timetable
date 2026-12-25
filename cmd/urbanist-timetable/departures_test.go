package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// runCLIOut is runCLI that also returns what the command writes to stderr.
func runCLIOut(t *testing.T, src string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newRootCommand()
	var out, errOut bytes.Buffer
	cmd.Writer, cmd.ErrWriter = &out, &errOut
	err = cmd.Run(t.Context(), append([]string{"urbanist-timetable", "--config", path, "--cache-dir", "off"}, args...))
	return out.String(), errOut.String(), err
}

// at fixes the command's clock for one test.
func at(t *testing.T, when time.Time) {
	t.Helper()
	old := clock
	clock = func() time.Time { return when }
	t.Cleanup(func() { clock = old })
}

var (
	mtaRecorded    = time.Date(2026, 11, 23, 13, 41, 9, 0, time.UTC)
	carrisRecorded = time.Date(2026, 11, 23, 11, 30, 6, 0, time.UTC)
)

// carrisServer serves the provider's recorded stop 060001 and 404 for
// every other stop.
func carrisServer(t *testing.T) string {
	t.Helper()
	dir := "../../pkg/transit/providers/carrismetropolitana/testdata"
	file := func(w http.ResponseWriter, name string) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(b)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/lines", func(w http.ResponseWriter, _ *http.Request) { file(w, "lines.json") })
	mux.HandleFunc("GET /v2/arrivals/by_stop/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "060001" {
			http.Error(w, "[]", http.StatusNotFound)
			return
		}
		file(w, "arrivals_060001.json")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return "[providers.cm]\ntype = \"carrismetropolitana\"\nbase_url = \"" + srv.URL + "/v2\"\n"
}

// gtfsServer serves the gtfsrt provider's recorded New York feeds. The
// realtime feed answers 500 when fail is set.
func gtfsServer(t *testing.T, fail bool) *httptest.Server {
	t.Helper()
	dir := "../../pkg/transit/providers/gtfsrt/testdata/mta"
	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	for _, name := range []string{"routes.txt", "stops.txt", "trips.txt"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		w, _ := zw.Create(name)
		_, _ = w.Write(b)
	}
	_ = zw.Close()
	rt, err := os.ReadFile(filepath.Join(dir, "realtime.pb"))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /gtfs.zip", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(zipped.Bytes()) })
	mux.HandleFunc("GET /realtime.pb", func(w http.ResponseWriter, _ *http.Request) {
		if fail {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(rt)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestDeparturesFromDemo(t *testing.T) {
	out, _, err := runCLIOut(t, demoConfig, "departures", "demo", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Reboleira") || !strings.HasPrefix(out, "s1 ") {
		t.Errorf("output %q, want the stop ID as title and the demo line", out)
	}
	out, _, err = runCLIOut(t, demoConfig, "departures", "--lines", "x", "demo", "s1")
	if err != nil || !strings.Contains(out, "No departures in the next 90 minutes") {
		t.Errorf("filtered out: %q, %v", out, err)
	}
}

func departuresJSON(t *testing.T, src string, args ...string) []map[string]any {
	t.Helper()
	out, _, err := runCLIOut(t, src, append([]string{"departures", "--json"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Source     string
		Departures []map[string]any
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	if v.Source != args[0] {
		t.Errorf("source = %q, want %q", v.Source, args[0])
	}
	return v.Departures
}

func TestDeparturesJSONAndDuplicateStops(t *testing.T) {
	once := departuresJSON(t, demoConfig, "demo", "s1")
	if len(once) == 0 {
		t.Fatal("no departures")
	}
	if twice := departuresJSON(t, demoConfig, "demo", "s1", "s1"); len(twice) != len(once) {
		t.Errorf("s1 twice gave %d departures, once %d", len(twice), len(once))
	}
}

func TestDeparturesWithOneStopFailing(t *testing.T) {
	at(t, carrisRecorded)
	src := carrisServer(t)
	cache := t.TempDir()
	out, stderr, err := runCLIOut(t, src, "--cache-dir", cache, "departures", "cm", "060001", "999999")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stderr, "warning: ") || !strings.Contains(out, "060001") {
		t.Errorf("stdout %q stderr %q; want the good stop and a warning", out, stderr)
	}
	if out, _, _ := runCLIOut(t, src, "--cache-dir", cache, "departures", "cm", "--generate-shell-completion"); out != "060001\n" {
		t.Errorf("completions %q; want only the stop that answered", out)
	}
	_, _, err = runCLIOut(t, src, "departures", "cm", "999998", "999999")
	if !errors.Is(err, transit.ErrUnknownStop) || hint(err) != "find stop IDs with `urbanist-timetable stops cm 999998 999999`" {
		t.Errorf("all failing: err = %v, hint %q", err, hint(err))
	}
}

func TestDeparturesFromFeedURLs(t *testing.T) {
	at(t, mtaRecorded)
	srv := gtfsServer(t, false)
	out, _, err := runCLIOut(t, "", "departures", "--static", srv.URL+"/gtfs.zip", "--realtime", srv.URL+"/realtime.pb", "235")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "Atlantic Av-Barclays Ctr ") || !strings.Contains(out, "Flatbush Av-Brooklyn College") {
		t.Errorf("output %q, want the stop's name and its departures", out)
	}

	bad := gtfsServer(t, true)
	_, _, err = runCLIOut(t, "", "departures", "--realtime", bad.URL+"/realtime.pb?key=SECRET", "235")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err = %v, want an error without the key", err)
	}
}

func TestDeparturesScheduleCache(t *testing.T) {
	at(t, mtaRecorded)
	srv := gtfsServer(t, false)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	args := []string{"departures", "--static", srv.URL + "/gtfs.zip", "--realtime", srv.URL + "/realtime.pb", "235"}
	if _, _, err := runCLIOut(t, "", args...); err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(home); len(es) != 0 {
		t.Errorf("--cache-dir off wrote %v", es)
	}
	dir := filepath.Join(t.TempDir(), "c")
	if _, _, err := runCLIOut(t, "", append([]string{"--cache-dir", dir}, args...)...); err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("cache dir holds %v, want one schedule", es)
	}
}

func TestDeparturesLogs(t *testing.T) {
	at(t, mtaRecorded)
	srv := gtfsServer(t, false)
	args := []string{"departures", "--static", srv.URL + "/gtfs.zip", "--realtime", srv.URL + "/realtime.pb", "235"}
	tests := []struct {
		level string
		want  []string
		not   []string
	}{
		{"info", []string{"downloaded GTFS schedule"}, []string{"fetched stop"}},
		{"debug", []string{"downloaded GTFS schedule", `msg="fetched stop" board="" stop=gtfsrt:235`}, nil},
		{"warn", nil, []string{"GTFS schedule", "fetched stop"}},
	}
	for _, tt := range tests {
		t.Run(tt.level, func(t *testing.T) {
			_, stderr, err := runCLIOut(t, "", append([]string{"--log-format", "text", "--log-level", tt.level}, args...)...)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tt.want {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr lacks %q:\n%s", w, stderr)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(stderr, n) {
					t.Errorf("stderr has %q:\n%s", n, stderr)
				}
			}
		})
	}
}

func TestCacheClear(t *testing.T) {
	at(t, mtaRecorded)
	srv := gtfsServer(t, false)
	dir := filepath.Join(t.TempDir(), "c")
	args := []string{"--cache-dir", dir, "departures", "--static", srv.URL + "/gtfs.zip", "--realtime", srv.URL + "/realtime.pb", "235"}
	if _, _, err := runCLIOut(t, "", args...); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"removed 1 schedule (", "no cached schedules in "} {
		out, _, err := runCLIOut(t, "", "--cache-dir", dir, "cache", "clear")
		if err != nil || !strings.HasPrefix(out, want) || !strings.HasSuffix(out, dir+"\n") {
			t.Errorf("out %q, err %v; want %q and the directory", out, err, want)
		}
	}
	if _, _, err := runCLIOut(t, "", "cache", "clear"); err == nil || !strings.Contains(err.Error(), "off") {
		t.Errorf("with the cache off: err = %v, want one saying it is off", err)
	}
}

func TestDeparturesUsageErrors(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"no stop":            {[]string{"departures", "demo"}, "stop IDs"},
		"watch and json":     {[]string{"departures", "--watch", "--json", "demo", "s1"}, "--json"},
		"watch, no terminal": {[]string{"departures", "--watch", "demo", "s1"}, "terminal"},
		"short interval":     {[]string{"departures", "--watch", "--interval", "5s", "demo", "s1"}, "15s"},
		"log level":          {[]string{"--log-level", "loud", "departures", "demo", "s1"}, "log-level"},
		"log format":         {[]string{"--log-format", "xml", "departures", "demo", "s1"}, "log-format"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := runCLIOut(t, demoConfig, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tt.want)
			}
		})
	}
}

func TestWatch(t *testing.T) {
	start := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	tick := make(chan time.Time)
	shows := 0
	show := func(_ context.Context, now time.Time) (string, error) {
		shows++
		if shows == 2 {
			return "", errors.New("feed down")
		}
		return "board at " + now.Format("15:04:05") + "\n", nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	var out bytes.Buffer
	done := make(chan error)
	go func() { done <- watch(ctx, &out, start, tick, show) }()
	tick <- start.Add(30 * time.Second)
	tick <- start.Add(60 * time.Second)
	cancel()
	if err := <-done; err != nil {
		t.Errorf("watch returned %v after cancel", err)
	}
	frames := strings.Split(out.String(), clearScreen)[1:]
	if len(frames) != 3 {
		t.Fatalf("%d frames, want 3: %q", len(frames), out.String())
	}
	if frames[0] != "board at 08:00:00\n" {
		t.Errorf("first frame %q", frames[0])
	}
	if !strings.HasPrefix(frames[1], "board at 08:00:00\n") || !strings.Contains(frames[1], "last updated 30s ago: feed down") {
		t.Errorf("after a failure: %q", frames[1])
	}
	if frames[2] != "board at 08:01:00\n" {
		t.Errorf("recovered frame %q", frames[2])
	}
}

func TestWatchExplainsProblems(t *testing.T) {
	problem := func(host string) error {
		return &transit.Problem{Title: "Unauthorized", Status: 401, Instance: "https://" + host + "/x", Hint: "check api_key"}
	}
	start := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	for _, worked := range []bool{false, true} {
		tick := make(chan time.Time)
		shows := 0
		ctx, cancel := context.WithCancel(t.Context())
		var out bytes.Buffer
		done := make(chan error)
		go func() {
			done <- watch(ctx, &out, start, tick, func(context.Context, time.Time) (string, error) {
				if shows++; worked && shows == 1 {
					return "board\n", nil
				}
				return "", errors.Join(inContext("board one", problem("a.example")), inContext("board two", problem("b.example")))
			})
		}()
		tick <- start.Add(time.Minute)
		tick <- start.Add(2 * time.Minute)
		// Taking another tick means that the draw before it is done.
		tick <- start.Add(3 * time.Minute)
		cancel()
		<-done
		last := strings.Split(out.String(), clearScreen)[3]
		if strings.Count(last, "Check api_key") != 2 || !strings.Contains(last, "; board two: ") {
			t.Errorf("worked before %v: %q, want each board's advice, set apart", worked, last)
		}
		if worked && !strings.Contains(last, "last updated 2m0s ago") {
			t.Errorf("age in %q, want it from the last good output", last)
		}
	}
}

func TestOneLineSeparatesSentences(t *testing.T) {
	err := errors.Join(&usageError{msg: "first."}, &usageError{msg: "second."})
	if got := oneLine(err); got != "first; second." {
		t.Errorf("got %q", got)
	}
}

func TestSomeOf(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e", "f", "g\x1b"}
	if got := someOf(names[:6]); got != "a, b, c, d, e, f" {
		t.Errorf("six names: %q", got)
	}
	if got := someOf(names); got != "a, b, c, d, e, f and 1 more" {
		t.Errorf("seven names: %q", got)
	}
	if got := someOf(names[6:]); got != "g" {
		t.Errorf("control characters kept: %q", got)
	}
}

func TestWarningsNameTheirBoard(t *testing.T) {
	stop := scheduler.Source{Provider: failing{err: errors.New("no alerts"), partial: true}, StopID: "s"}
	board := func(name string) fetch.Board {
		return fetch.Board{Name: name, Window: time.Hour, Stops: []scheduler.Source{stop}}
	}
	for _, tt := range []struct {
		boards []fetch.Board
		want   string
	}{
		{[]fetch.Board{board("one")}, "warning: stop s: partial result: no alerts\n"},
		{[]fetch.Board{board("one"), board("two")}, "warning: board one: stop s: partial result: no alerts\nwarning: board two: stop s: partial result: no alerts\n"},
	} {
		var warnings bytes.Buffer
		q := query{boards: tt.boards, perRow: make([]int, len(tt.boards)), warnings: &warnings, log: slog.New(slog.DiscardHandler)}
		if _, err := q.show(t.Context(), time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(tt.want, warnings.String()); diff != "" {
			t.Errorf("%d boards (-want +got):\n%s", len(tt.boards), diff)
		}
	}
}

// failing answers with err, or with departures and err when partial.
type failing struct {
	err     error
	partial bool
}

func (f failing) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	if f.partial {
		return []transit.Departure{{Line: transit.Line{ID: "1"}, StopID: q.StopID, Scheduled: q.Now.Add(time.Minute), Status: transit.StatusScheduled}}, &transit.PartialError{Err: f.err}
	}
	return nil, f.err
}

func TestServerTextCannotDriveTheTerminal(t *testing.T) {
	hostile := errors.New("GET x: 500 a\x1b]0;pwned\x07b\u202e")
	now := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	var warnings bytes.Buffer
	q := query{boards: []fetch.Board{{
		Sources: []string{"x"}, Window: time.Hour,
		Stops: []scheduler.Source{{Provider: failing{err: hostile, partial: true}, StopID: "s"}},
	}}, perRow: []int{0}, warnings: &warnings, log: slog.New(slog.DiscardHandler)}
	if _, err := q.show(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	var printed bytes.Buffer
	printError(&printed, hostile)
	var watched bytes.Buffer
	tick := make(chan time.Time)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	shows := 0
	go func() {
		done <- watch(ctx, &watched, now, tick, func(context.Context, time.Time) (string, error) {
			shows++
			if shows == 1 {
				return "board\n", nil
			}
			return "", hostile
		})
	}()
	tick <- now.Add(time.Minute)
	cancel()
	<-done
	for name, s := range map[string]string{"warning": warnings.String(), "error": printed.String(), "watch": strings.ReplaceAll(watched.String(), clearScreen, "")} {
		if strings.ContainsAny(s, "\x1b\x07\u202e") {
			t.Errorf("%s output kept control characters: %q", name, s)
		}
	}
}

// A schedule alone, without --realtime, gives timetabled departures.
// scheduleServer serves a schedule whose one trip leaves stop S daily at
// 14:05 for Harbor, and returns its URL.
func scheduleServer(t *testing.T) string {
	t.Helper()
	files := map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,Town,https://example.com,UTC\n",
		"routes.txt":     "route_id,route_short_name,route_type\nR1,1,3\n",
		"stops.txt":      "stop_id,stop_name\nS,Central\nT,Harbor\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign\nR1,ALL,t1,Harbor\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nt1,14:05:00,14:05:00,S,1\nt1,14:20:00,14:20:00,T,2\n",
	}
	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(zipped.Bytes()) }))
	t.Cleanup(srv.Close)
	return srv.URL + "/gtfs.zip"
}

func TestDeparturesFromAScheduleAlone(t *testing.T) {
	url := scheduleServer(t)
	at(t, time.Date(2026, 11, 26, 14, 0, 0, 0, time.UTC))

	out, _, err := runCLIOut(t, "", "departures", "--static", url, "--json", "S")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"headsign": "Harbor"`) || strings.Contains(out, `"predicted"`) {
		t.Errorf("output %s, want a timetabled departure to Harbor", out)
	}
}

// The look-ahead crosses midnight into the next service day.
func TestEmptyBoardShowsNextDeparture(t *testing.T) {
	url := scheduleServer(t)
	at(t, time.Date(2026, 11, 26, 22, 0, 0, 0, time.UTC))

	out, _, err := runCLIOut(t, "", "departures", "--static", url, "S")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "No departures in the next 90 minutes; next at 14:05") {
		t.Errorf("output %q, want the next day's 14:05", out)
	}
	out, _, err = runCLIOut(t, "", "departures", "--static", url, "--lines", "9", "S")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "next at") {
		t.Errorf("output %q; the look-ahead must apply the board's filter", out)
	}
}

func TestDeparturesBoardFallsBack(t *testing.T) {
	at(t, carrisRecorded)
	providers := carrisServer(t) + "[providers.demo]\n[[providers.demo.lines]]\nid = \"azul\"\nheadsign = \"Reboleira\"\nheadway = \"6m\"\n"
	config := func(stop string) string {
		return "[clock]\nurl = \"http://clock.local\"\n" + providers +
			"[[boards]]\nname = \"bus\"\nsystem = \"cm\"\nstop = \"" + stop + "\"\n" +
			"[boards.fallback]\nsystem = \"demo\"\nstop = \"s1\"\n"
	}
	const note = "Stop source unavailable; showing demo:s1."

	out, stderr, err := runCLIOut(t, config("999999"), "departures", "bus")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Reboleira") || !strings.Contains(out, note) {
		t.Errorf("stdout %q, want the fallback's departures and %q", out, note)
	}
	if !strings.Contains(stderr, "stop 999999") || !strings.Contains(stderr, "showing demo:s1") {
		t.Errorf("stderr %q, want a warning naming the stop and its fallback", stderr)
	}

	out, _, err = runCLIOut(t, config("999999"), "departures", "--json", "bus")
	if err != nil || !strings.Contains(out, `"source": "cm, demo"`) {
		t.Errorf("JSON source must name the fallback that answered: %q, %v", out, err)
	}

	out, _, err = runCLIOut(t, config("999999"), "departures", "--lines", "x", "bus")
	if err != nil || !strings.Contains(out, "No departures") {
		t.Errorf("--lines must filter the fallback too: %q, %v", out, err)
	}

	out, _, err = runCLIOut(t, config("060001"), "departures", "bus")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Reboleira") || strings.Contains(out, "Stop source unavailable") {
		t.Errorf("working primary: %q, want no fallback", out)
	}
}

// named is a provider that answers with err (nil for one departure) and
// names every stop name, counting how often it is asked.
type named struct {
	err   error
	name  string
	asked *int
}

func (n named) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	if n.err != nil {
		return nil, n.err
	}
	return []transit.Departure{{Line: transit.Line{ID: "1"}, StopID: q.StopID, Scheduled: q.Now.Add(time.Minute), Status: transit.StatusScheduled}}, nil
}

func (n named) StopName(context.Context, string, time.Time) (string, bool) {
	*n.asked++
	return n.name, n.name != ""
}

// A stop whose source failed is not asked for its name: the request would
// fail too, and can take as long as the failed fetch.
func TestTitleComesFromTheSourcesShown(t *testing.T) {
	now := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	var primaryAsked, fallbackAsked, brokenAsked int
	down := errors.New("token: context deadline exceeded")
	q := query{boards: []fetch.Board{{
		Name: "metro", Sources: []string{"metro"}, Window: time.Hour,
		Stops: []scheduler.Source{
			{
				Name: "metro:BC", Provider: named{err: down, asked: &primaryAsked}, StopID: "BC",
				Fallback: &scheduler.Source{Name: "sched:BC", Provider: named{name: "Baixa / Chiado", asked: &fallbackAsked}, StopID: "BC"},
			},
			{Name: "metro:XX", Provider: named{err: down, asked: &brokenAsked}, StopID: "XX"},
		},
	}}, perRow: []int{0}, warnings: io.Discard, log: slog.New(slog.DiscardHandler)}
	out, err := q.show(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "metro: Baixa / Chiado / XX ") {
		t.Errorf("output %q, want the fallback's name and the failed stop's ID", out)
	}
	if primaryAsked != 0 || brokenAsked != 0 || fallbackAsked != 1 {
		t.Errorf("asked primary %d, failed stop %d, fallback %d; want 0, 0, 1", primaryAsked, brokenAsked, fallbackAsked)
	}
}

// partialProv answers with one departure and a PartialError.
type partialProv struct{}

func (partialProv) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	d := transit.Departure{Line: transit.Line{ID: "1"}, StopID: q.StopID, Scheduled: q.Now.Add(time.Minute), Status: transit.StatusScheduled}
	return []transit.Departure{d}, &transit.PartialError{Err: fmt.Errorf("trip updates: %w", unavailable)}
}

var (
	unavailable = &transit.Problem{Status: 503, Title: "Service Unavailable", Instance: "https://feeds.example.org/rt/trips", Retryable: true}
	refused     = &transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://feeds.example.org/rt/trips", Hint: "check the key and headers the source needs"}
)

func TestPartialFallbackIsShown(t *testing.T) {
	now := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	var asked int
	var warnings bytes.Buffer
	q := query{boards: []fetch.Board{{
		Name: "metro", Sources: []string{"metro"}, FallbackBlocks: map[string]string{"sched:BC": "sched"}, Window: time.Hour,
		Stops: []scheduler.Source{{
			Name: "metro:BC", Provider: named{err: errors.New("upstream down"), asked: &asked}, StopID: "BC",
			Fallback: &scheduler.Source{Name: "sched:BC", Provider: partialProv{}, StopID: "BC"},
		}},
	}}, perRow: []int{0}, warnings: &warnings, log: slog.New(slog.DiscardHandler)}
	out, err := q.show(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	const footer = "Some data could not be loaded.\nStop source unavailable; showing sched:BC.\nfeeds.example.org is unavailable (503 Service Unavailable).\n"
	if !strings.HasSuffix(out, footer) {
		t.Errorf("output %q, want it to end %q", out, footer)
	}
	want := "warning: stop BC (showing sched:BC): upstream down\nwarning: stop BC: feeds.example.org is unavailable (503 Service Unavailable).\n"
	if warnings.String() != want {
		t.Errorf("warnings %q, want %q", warnings.String(), want)
	}
}

// The primary's refusal is named on screen even though the fallback
// answered in full, since schedule-only times otherwise look like success.
func TestFallbackNamesPrimaryStatus(t *testing.T) {
	now := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	var asked int
	var warnings bytes.Buffer
	q := query{boards: []fetch.Board{{
		Name: "metro", Sources: []string{"metro"}, Window: time.Hour,
		Stops: []scheduler.Source{{
			Name: "metro:BC", Provider: named{err: fmt.Errorf("gtfsrt: GET x: %w", refused), asked: &asked}, StopID: "BC",
			Fallback: &scheduler.Source{Name: "sched:BC", Provider: named{asked: &asked}, StopID: "BC"},
		}},
	}}, perRow: []int{0}, warnings: &warnings, log: slog.New(slog.DiscardHandler)}
	out, err := q.show(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	const sentence = "feeds.example.org refused access (403 Forbidden). Check the key and headers the source needs."
	if footer := "\nStop source unavailable; showing sched:BC.\n" + sentence + "\n"; !strings.HasSuffix(out, footer) {
		t.Errorf("output %q, want it to end %q", out, footer)
	}
	if want := "warning: stop BC (showing sched:BC): " + sentence + "\n"; warnings.String() != want {
		t.Errorf("warnings %q, want %q", warnings.String(), want)
	}
}

func TestExplain(t *testing.T) {
	tests := map[string]struct {
		err  error
		want []string
	}{
		"plain": {err: errors.New("a\nb"), want: []string{"a", "b"}},
		"problem in a chain": {
			err:  inContext("stop BC", &transit.PartialError{Err: fmt.Errorf("gtfsrt: GET x: %w", refused)}),
			want: []string{"stop BC: feeds.example.org refused access (403 Forbidden). Check the key and headers the source needs."},
		},
		"joined problems": {
			err:  &transit.PartialError{Err: errors.Join(refused, fmt.Errorf("alerts: %w", unavailable))},
			want: []string{"feeds.example.org refused access (403 Forbidden). Check the key and headers the source needs. feeds.example.org is unavailable (503 Service Unavailable)."},
		},
		"same sentence from several feeds": {
			err: &transit.PartialError{Err: errors.Join(refused, &transit.Problem{
				Status: refused.Status, Title: refused.Title, Hint: refused.Hint,
				Instance: "https://feeds.example.org/rt/alerts",
			})},
			want: []string{"feeds.example.org refused access (403 Forbidden). Check the key and headers the source needs."},
		},
		"problem beside another error": {
			err:  &transit.PartialError{Err: errors.Join(unavailable, errors.New("decode"))},
			want: []string{"partial result: 503 Service Unavailable", "decode"},
		},
		"problem beside another error in one line": {
			err:  &transit.PartialError{Err: fmt.Errorf("feed: %w", errors.Join(refused, errors.New("decode")))},
			want: []string{"partial result: feed: 403 Forbidden", "decode", "To fix: check the key and headers the source needs."},
		},
		"every context on every line": {
			err: inContext("board b", errors.Join(
				inContext("stop A", unavailable),
				inContext("stop B", errors.New("unknown stop")),
			)),
			want: []string{
				"board b: stop A: feeds.example.org is unavailable (503 Service Unavailable).",
				"board b: stop B: unknown stop",
			},
		},
		"control characters": {
			err:  inContext("stop \x1b[2J", &transit.Problem{Status: 500, Title: "Internal Server Error", Detail: "a\u202eb"}),
			want: []string{"stop [2J: the server answered 500 Internal Server Error: ab."},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, explain(tt.err)); diff != "" {
				t.Errorf("explain (-want +got):\n%s", diff)
			}
		})
	}
}

const hourly = `[providers.demo]
[[providers.demo.lines]]
id = "A"
headsign = "Harbor"
headway = "60m"
offset = "15m"

[[boards]]
name = "home"
window = "90m"
system = "demo"
stop = "x"
`

func TestLongWaitsSetting(t *testing.T) {
	at(t, time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC))
	const inMinutes = "long_waits = \"minutes\"\n"
	tests := map[string]struct {
		file, env string
		emptyEnv  bool
		args      []string
		want      string
	}{
		"default":            {"", "", false, nil, "15* 09:15*"},
		"file":               {inMinutes, "", false, nil, "15* 75*"},
		"variable over file": {inMinutes, "time", false, nil, "15* 09:15*"},
		"empty variable":     {inMinutes, "", true, nil, "15* 75*"},
		"flag over variable": {"", "time", false, []string{"--long-waits", "minutes"}, "15* 75*"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if tt.env != "" || tt.emptyEnv {
				t.Setenv("TIMETABLE_LONG_WAITS", tt.env)
			}
			for _, query := range [][]string{{"home"}, {"demo", "x"}} {
				args := append(append([]string{"departures"}, tt.args...), query...)
				out, _, err := runCLIOut(t, tt.file+hourly, args...)
				if err != nil || !strings.Contains(out, tt.want) {
					t.Errorf("%q: err %v, want %q in:\n%s", args, err, tt.want, out)
				}
			}
		})
	}
}

func TestShowTimezoneSetting(t *testing.T) {
	at(t, time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC))
	const always = "show_timezone = true\n"
	tests := map[string]struct {
		file, env string
		emptyEnv  bool
		args      []string
		want      bool
	}{
		"default":               {"", "", false, nil, false},
		"file":                  {always, "", false, nil, true},
		"variable":              {"", "true", false, nil, true},
		"variable over file":    {always, "false", false, nil, false},
		"empty variable":        {always, "", true, nil, true},
		"flag":                  {"", "", false, []string{"--show-timezone"}, true},
		"flag over file":        {always, "", false, []string{"--show-timezone=false"}, false},
		"flag, empty variable":  {always, "", true, []string{"--show-timezone=false"}, false},
		"flag over a variable":  {"", "false", false, []string{"--show-timezone"}, true},
		"nothing to show, flag": {"", "", false, []string{"--show-timezone", "--window", "1m"}, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if tt.env != "" || tt.emptyEnv {
				t.Setenv("TIMETABLE_SHOW_TIMEZONE", tt.env)
			}
			for _, query := range [][]string{{"home"}, {"demo", "x"}} {
				args := append(append([]string{"departures"}, tt.args...), query...)
				out, _, err := runCLIOut(t, tt.file+hourly, args...)
				title, _, _ := strings.Cut(out, "\n")
				if err != nil || !strings.Contains(title, "08:00") || strings.HasSuffix(title, "08:00 UTC") != tt.want {
					t.Errorf("%q: err %v, title %q, want the zone %v", args, err, title, tt.want)
				}
			}
		})
	}
}

func TestLongWaitsRefusesOtherValues(t *testing.T) {
	const want = `"hours" must be time or minutes`
	tests := map[string]struct {
		file string
		args []string
	}{
		"flag":               {"", []string{"departures", "--long-waits", "hours", "demo", "x"}},
		"file, a board":      {"long_waits = \"hours\"\n", []string{"departures"}},
		"file, a stop":       {"long_waits = \"hours\"\n", []string{"departures", "demo", "x"}},
		"file, when checked": {"long_waits = \"hours\"\n", []string{"config", "validate"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, _, err := runCLIOut(t, tt.file+hourly, tt.args...); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %s", err, want)
			}
		})
	}
}

// A system whose key is not set must not stop the boards of the others.
func TestBoardsWithoutTheirKeys(t *testing.T) {
	t.Setenv("METRO_LISBOA_CLIENT_ID", "")
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "")
	t.Setenv("TOWN_API_KEY", "")
	srv := townServer(t)
	zip := "static_url = \"" + srv.URL + "/gtfs.zip\"\n"
	src := "[providers.free]\n" + zip + "\n[providers.town]\n" + zip + "realtime_urls = [\"" + srv.URL + "/rt\"]\napi_key = \"${TOWN_API_KEY}\"\n" +
		"\n[[boards]]\nname = \"home\"\nsystem = \"free\"\nstop = \"235\"\n" +
		"\n[[boards]]\nname = \"keyed\"\nsystem = \"town\"\nstop = \"236\"\n" +
		"\n[[boards]]\nname = \"lisbon\"\nsystem = \"metro-lisboa\"\nstop = \"BC\"\n"
	const note = "note: town is from the schedule only, without live times: set TOWN_API_KEY in the environment\n"

	out, stderr, err := runCLIOut(t, src, "departures")
	if err != nil || !strings.Contains(out, "Town Hall") || !strings.Contains(out, "Harbor") {
		t.Errorf("all: err %v, output:\n%s", err, out)
	}
	if !strings.Contains(stderr, note) || !strings.Contains(stderr, "board lisbon: ") || !strings.Contains(stderr, "METRO_LISBOA_CLIENT_ID and METRO_LISBOA_CLIENT_SECRET") {
		t.Errorf("all: stderr:\n%s", stderr)
	}
	if out, stderr, err := runCLIOut(t, src, "departures", "home"); err != nil || stderr != "" || !strings.Contains(out, "Town Hall") {
		t.Errorf("home: err %v, stderr %q, output:\n%s", err, stderr, out)
	}
	if _, _, err := runCLIOut(t, src, "departures", "lisbon"); err == nil || !strings.HasPrefix(hint(err), "get a key at ") {
		t.Errorf("lisbon: err %v, hint %q", err, hint(err))
	}
	if out, stderr, err := runCLIOut(t, src, "stops", "town", "harbor"); err != nil || !strings.Contains(stderr, note) || !strings.Contains(out, "236") {
		t.Errorf("stops: err %v, stderr %q, output:\n%s", err, stderr, out)
	}
	if _, _, err := runCLIOut(t, src, "config", "validate"); err == nil {
		t.Error("config validate passes without the keys that the clock needs")
	}
}

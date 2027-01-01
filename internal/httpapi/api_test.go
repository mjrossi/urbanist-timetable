package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

var now = time.Date(2026, 12, 31, 11, 45, 0, 0, time.UTC)

// town answers with one live, one timetabled and one canceled trip.
type town struct{ err error }

func (p town) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	if p.err != nil {
		return nil, p.err
	}
	line := transit.Line{ID: "1", ShortName: "1", Color: "#D82233", Mode: transit.ModeMetro}
	live := q.Now.Add(4 * time.Minute)
	return []transit.Departure{
		{StopID: q.StopID, Line: line, Headsign: "<b>Harbor</b>", Scheduled: q.Now.Add(3 * time.Minute), Predicted: &live, Status: transit.StatusScheduled},
		{StopID: q.StopID, Line: line, Headsign: "<b>Harbor</b>", Scheduled: q.Now.Add(9 * time.Minute), Status: transit.StatusScheduled},
		{StopID: q.StopID, Line: line, Headsign: "<b>Harbor</b>", Scheduled: q.Now.Add(15 * time.Minute), Status: transit.StatusCanceled},
	}, nil
}

// initialed has a line whose ID is not its name.
type initialed struct{ town }

func (initialed) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	return []transit.Departure{{StopID: q.StopID, Line: transit.Line{ID: "Red", ShortName: "Red Line"}, Scheduled: q.Now.Add(time.Minute), Status: transit.StatusScheduled}}, nil
}

// A board's lines can hold IDs, which a page has to recognize.
func TestLinesHaveTheirID(t *testing.T) {
	h, _ := handler(t, src, map[string]transit.Provider{"town": initialed{}}, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/systems/town/departures?stop=S", nil))
	if want := `"line":{"name":"Red Line","id":"Red"}`; !strings.Contains(w.Body.String(), want) {
		t.Errorf("%d %s, want %s in it", w.Code, w.Body, want)
	}
}

func (town) SearchStops(_ context.Context, search string) ([]transit.Stop, error) {
	if search != "central" {
		return nil, nil
	}
	return []transit.Stop{{ID: "S", Name: "Central"}}, nil
}

const src = `[clock]
url = "http://admin:clock-secret@clock.local"
password = "other-secret"
[providers.town]
static_url = "https://example.org/g.zip"
headers = { "X-Key" = "header-secret" }
[providers.down]
static_url = "https://example.org/d.zip"
[[boards]]
name = "home"
system = "town"
stop = "S"
keep_canceled = true
[[boards]]
name = "work"
system = "down"
stop = "W"
`

func handler(t *testing.T, src string, provs map[string]transit.Provider, openErr error) (*httpapi.Server, *bytes.Buffer) {
	t.Helper()
	return handlerAt(t, src, provs, openErr, func() time.Time { return now })
}

func handlerAt(t *testing.T, src string, provs map[string]transit.Provider, openErr error, clock func() time.Time) (*httpapi.Server, *bytes.Buffer) {
	t.Helper()
	a := &app.App{Now: clock}
	var log bytes.Buffer
	st := state(t, src, provs)
	st.OpenErr = openErr
	return httpapi.New(httpapi.Config{App: a, Log: slog.New(slog.NewTextHandler(&log, nil))}, st), &log
}

func state(t *testing.T, src string, provs map[string]transit.Provider) httpapi.State {
	t.Helper()
	file, err := config.Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	saved := app.Saved{Providers: provs}
	for _, b := range file.Boards() {
		b.PerRow = 3
		if len(b.Stops) == 0 {
			b.Stops = []config.Stop{b.Stop}
		}
		first := b.Stops[0]
		fb := app.StopsBoard(first.System, provs[first.System], []string{first.ID}, first.Filter(), time.Hour)
		fb.Name = b.Name
		if f := first.Fallback; f != nil {
			fb.Stops[0].Fallback = &app.StopsBoard(f.System, provs[f.System], []string{f.ID}, first.FallbackFilter(), time.Hour).Stops[0]
		}
		saved.Boards = append(saved.Boards, app.SavedBoard{Config: b, Fetch: fb})
	}
	return httpapi.State{File: file, Saved: saved}
}

func get(t *testing.T, h http.Handler, path string) (int, string, string) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return w.Code, w.Header().Get("Content-Type"), w.Body.String()
}

func parsed(t *testing.T, body string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("%v in %s", err, body)
	}
	return v
}

func TestDepartures(t *testing.T) {
	h, log := handler(t, src, map[string]transit.Provider{"town": town{}, "down": town{errors.New("dial header-secret: refused")}}, nil)
	code, typ, body := get(t, h, "/api/v1/departures")
	if code != http.StatusOK || typ != "application/json" {
		t.Fatalf("%d %s: %s", code, typ, body)
	}
	want := parsed(t, `{
		"at": "2026-12-31T11:45:00Z", "configured": true, "long_waits": "time",
		"boards": [
			{"name": "home", "title": "S", "sources": [{"system": "town", "title": "town", "via": "schedule", "credit": {"text": "Data from town. License not stated: ask the agency before reusing it."}, "used": true}], "stops": ["town:S"], "clock": "11:45 UTC", "as_of": "2026-12-31T11:45:00Z", "window_minutes": 60, "rows": [
				{"line": {"name": "1", "color": "#D82233", "mode": "metro"}, "headsign": "<b>Harbor</b>", "departures": [
					{"at": "2026-12-31T11:49:00Z", "live": true}, {"at": "2026-12-31T11:54:00Z", "live": false},
					{"at": "2026-12-31T12:00:00Z", "live": false, "canceled": true}]}]},
			{"name": "work", "title": "W", "sources": [{"system": "down", "title": "down", "via": "schedule", "credit": {"text": "Data from down. License not stated: ask the agency before reusing it."}}], "stops": ["down:W"], "window_minutes": 60, "rows": [], "error": "These departures could not be loaded. The log says why."}],
		"credits": [
			{"text": "Data from town. License not stated: ask the agency before reusing it."},
			{"text": "Data from down. License not stated: ask the agency before reusing it."}],
		"notice": "Urbanist Timetable is not affiliated with or endorsed by these agencies. Times can be late, wrong or missing."}`)
	if diff := cmp.Diff(want, parsed(t, body)); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
	if !strings.Contains(log.String(), "refused") {
		t.Errorf("the log does not say why: %s", log)
	}
}

// zonedTown is a town whose stops keep UTC, as the server here does.
type zonedTown struct{ town }

func (zonedTown) StopTimezone(context.Context, string, time.Time) (*time.Location, bool) {
	return time.UTC, true
}

func TestClockNamesTheServersOwnZone(t *testing.T) {
	h, _ := handler(t, src, map[string]transit.Provider{"town": zonedTown{}, "down": town{}}, nil)
	if _, _, body := get(t, h, "/api/v1/departures?board=home"); !strings.Contains(body, `"clock":"11:45 UTC"`) {
		t.Errorf("body %s", body)
	}
}

func TestOneBoard(t *testing.T) {
	h, _ := handler(t, src, map[string]transit.Provider{"town": town{}, "down": town{}}, nil)
	_, _, body := get(t, h, "/api/v1/departures?board=home")
	if strings.Contains(body, "work") || !strings.Contains(body, `"home"`) {
		t.Errorf("body %s", body)
	}
}

func TestErrorsSayWhatToDo(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"an unknown stop": {transit.ErrUnknownStop, "The agency does not know this stop."},
		"missing keys":    {&config.MissingEnvError{Names: []string{"TOWN_KEY"}}, "TOWN_KEY is not set where Urbanist Timetable runs."},
		"no answer":       {context.DeadlineExceeded, "The agency did not answer in time."},
		"unreachable":     {&net.OpError{Op: "dial", Err: errors.New("connection refused to header-secret")}, "The agency's server could not be reached."},
		"refused":         {&transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://rt.example.org/feed"}, "rt.example.org"},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := handler(t, src, map[string]transit.Provider{"town": town{tc.err}, "down": town{}}, nil)
			if _, _, body := get(t, h, "/api/v1/departures?board=home"); !strings.Contains(body, tc.want) {
				t.Errorf("body %s, want %q", body, tc.want)
			}
		})
	}
}

func TestWithoutBoards(t *testing.T) {
	h, _ := handler(t, "", nil, app.ErrNoBoards)
	code, _, body := get(t, h, "/api/v1/departures")
	if code != http.StatusOK || !strings.Contains(body, `"boards":[]`) || !strings.Contains(body, `"configured":false`) {
		t.Errorf("%d %s", code, body)
	}
	h, log := handler(t, "", nil, errors.New("config: boards[0]: header-secret"))
	_, _, body = get(t, h, "/api/v1/departures")
	if !strings.Contains(body, "The configuration file has a mistake") || strings.Contains(body, "secret") {
		t.Errorf("body %s", body)
	}
	if !strings.Contains(log.String(), "boards[0]") {
		t.Errorf("log %s", log)
	}
}

func TestSystems(t *testing.T) {
	h, _ := handler(t, src, map[string]transit.Provider{"town": town{}, "down": town{}}, nil)
	for path, want := range map[string]string{
		"/healthz":                                  "ok",
		"/api/v1/systems":                           `"id":"bart"`,
		"/api/v1/systems/bart":                      `"agency":"BART"`,
		"/api/v1/systems/town/stops?q=central":      `{"stops":[{"id":"S","name":"Central"}],"more":0}`,
		"/api/v1/systems/town/stops?q=nowhere":      `{"stops":[],"more":0}`,
		"/api/v1/systems/town/departures?stop=S":    `"title":"S"`,
		"/api/v1/systems/town/departures?stop=S&x=": `"credits":[{"text":"Data from town.`,
	} {
		if code, _, body := get(t, h, path); code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%s: %d %s, want %s", path, code, body, want)
		}
	}
}

func TestProblems(t *testing.T) {
	h, _ := handler(t, src, map[string]transit.Provider{"town": town{}, "down": town{}}, nil)
	for path, want := range map[string]int{
		"/api/v1/departures?board=tram":                  http.StatusNotFound,
		"/api/v1/nothing":                                http.StatusNotFound,
		"/api/v1/systems/atlantis":                       http.StatusNotFound,
		"/api/v1/systems/atlantis/stops?q=central":       http.StatusNotFound,
		"/api/v1/systems/gtfsrt/departures?stop=1":       http.StatusNotFound,
		"/api/v1/systems/town/departures":                http.StatusBadRequest,
		"/api/v1/systems/town/stops?q=c":                 http.StatusBadRequest,
		"/api/v1/agencies?q=+":                           http.StatusBadRequest,
		"/api/v1/agencies?q=" + strings.Repeat("a", 101): http.StatusBadRequest,
	} {
		code, typ, body := get(t, h, path)
		var p struct {
			Title, Detail string
			Status        int
		}
		if code != want || typ != "application/problem+json" || json.Unmarshal([]byte(body), &p) != nil || p.Status != want || p.Detail == "" {
			t.Errorf("%s: %d %s %s, want %d", path, code, typ, body, want)
		}
	}
}

func TestNoSecrets(t *testing.T) {
	leak := errors.New("get https://x/?key=header-secret with clock-secret and other-secret")
	h, _ := handler(t, src, map[string]transit.Provider{"town": town{leak}, "down": town{&transit.PartialError{Err: leak}}}, nil)
	for _, path := range []string{
		"/api/v1/departures", "/api/v1/status", "/api/v1/systems", "/api/v1/systems/town", "/api/v1/systems/town/stops?q=central", "/api/v1/systems/town/departures?stop=S",
		"/api/v1/systems/" + url.PathEscape("header-secret"), "/api/v1/departures?board=x",
	} {
		if _, _, body := get(t, h, path); strings.Contains(body, "-secret") && !strings.Contains(path, "-secret") {
			t.Errorf("%s: %s", path, body)
		}
	}
}

// A search costs a request against a quota, so repeating it must not.
func TestAgencySearchIsShared(t *testing.T) {
	var calls atomic.Int32
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if down.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("id,data_type,entity_type,location.country_code,location.municipality,provider,is_official,name,note,static_reference,urls.direct_download,status\nmdb-1,gtfs,,US,Exampleville,Example Transit,,,,,https://example.org/g.zip,active\n"))
	}))
	defer srv.Close()
	file, err := config.Decode(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := &app.App{Now: func() time.Time { return now }, Dir: &directory.Directory{MobilityDBURL: srv.URL, HTTP: srv.Client()}}
	h := httpapi.New(httpapi.Config{App: a, Log: slog.New(slog.DiscardHandler)}, httpapi.State{File: file, OpenErr: app.ErrNoBoards})
	for _, q := range []string{"example", "Example", "+example+"} {
		if code, _, body := get(t, h, "/api/v1/agencies?q="+q); code != http.StatusOK || !strings.Contains(body, `"id":"mdb-1"`) || !strings.Contains(body, `"transitland":false`) {
			t.Errorf("%s: %d %s", q, code, body)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("%d requests for one search, want 1", calls.Load())
	}
	down.Store(true)
	for range 2 {
		if _, _, body := get(t, h, "/api/v1/agencies?q=bart"); !strings.Contains(body, `"id":"bart"`) || !strings.Contains(body, "problems") {
			t.Errorf("with the directory down: %s", body)
		}
	}
	if calls.Load() < 3 {
		t.Error("an incomplete search was kept")
	}
}

// The other tests put their own providers in; this one reads the file as serve
// does.
func TestOpenedFromAFile(t *testing.T) {
	file, err := config.Decode([]byte("[providers.demo]\n[[providers.demo.lines]]\nid = \"azul\"\nheadway = \"6m\"\n" + src))
	if err != nil {
		t.Fatal(err)
	}
	a := &app.App{Now: func() time.Time { return now }}
	saved, err := a.OpenSaved(file, app.Saved{})
	if err != nil {
		t.Fatal(err)
	}
	h := httpapi.New(httpapi.Config{App: a, Log: slog.New(slog.DiscardHandler)}, httpapi.State{File: file, Saved: saved})
	if _, _, body := get(t, h, "/api/v1/systems/demo/departures?stop=s1"); !strings.Contains(body, "azul") {
		t.Errorf("body %s", body)
	}
	var body struct{ Credits []app.Credit }
	if _, _, b := get(t, h, "/api/v1/systems/town"); json.Unmarshal([]byte(b), &body) != nil || len(body.Credits) != 1 {
		t.Errorf("credits %v", body.Credits)
	}
	for _, b := range saved.Boards {
		if len(b.Config.Stops) != 1 {
			t.Errorf("%s has %d stops, want its own", b.Config.Name, len(b.Config.Stops))
		}
	}
}

// slow answers after a minute, as a first schedule download can.
type slow struct{}

func (slow) Departures(ctx context.Context, q transit.Query) ([]transit.Departure, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Minute):
		return town{}.Departures(ctx, q)
	}
}

func TestSlowBoardDoesNotHoldBackTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := handler(t, src, map[string]transit.Provider{"town": town{}, "down": slow{}}, nil)
		start := time.Now()
		_, _, body := get(t, h, "/api/v1/departures")
		if waited := time.Since(start); waited > 3*time.Second {
			t.Errorf("waited %v", waited)
		}
		if !strings.Contains(body, "Harbor") || !strings.Contains(body, `"name":"work","title":"W","stops":["down:W"],"window_minutes":60,"rows":[],"loading":true`) {
			t.Errorf("body %s", body)
		}
		time.Sleep(time.Minute)
		if _, _, body := get(t, h, "/api/v1/departures"); strings.Contains(body, "loading") {
			t.Errorf("later: %s", body)
		}
	})
}

// hanging answers at once the first time, and later after 9 seconds, as a stop
// does when its own source hangs and its fallback answers.
type hanging struct{ calls *atomic.Int32 }

func (p hanging) Departures(ctx context.Context, q transit.Query) ([]transit.Departure, error) {
	if p.calls.Add(1) > 1 {
		time.Sleep(9 * time.Second)
	}
	return town{}.Departures(ctx, q)
}

func TestSlowBoardKeepsItsLastTimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := handlerAt(t, src, map[string]transit.Provider{"town": town{}, "down": hanging{new(atomic.Int32)}}, nil, time.Now)
		var body string
		ask := func() (work string, waited time.Duration) {
			t.Helper()
			start := time.Now()
			_, _, body = get(t, h, "/api/v1/departures")
			_, work, _ = strings.Cut(body, `"name":"work"`)
			return work, time.Since(start)
		}
		if work, _ := ask(); !strings.Contains(work, "Harbor") || strings.Contains(work, "refreshing") {
			t.Errorf("at first: %s", work)
		}
		time.Sleep(time.Minute)
		if work, waited := ask(); !strings.Contains(work, "Harbor") || !strings.Contains(work, `"refreshing":true`) || waited > 3*time.Second {
			t.Errorf("while it hangs, after %v: %s", waited, work)
		}
		var a dates
		if err := json.Unmarshal([]byte(body), &a); err != nil || a.Boards[1].AsOf == nil || a.At.Sub(*a.Boards[1].AsOf) < time.Minute {
			t.Errorf("its times are not said to be old, %v: %s", err, body)
		}
		time.Sleep(8 * time.Second)
		if work, _ := ask(); !strings.Contains(work, "Harbor") || strings.Contains(work, "refreshing") {
			t.Errorf("once it answered: %s", work)
		}
		time.Sleep(11 * time.Minute)
		if work, _ := ask(); strings.Contains(work, "Harbor") || !strings.Contains(work, `"loading":true`) {
			t.Errorf("with times too old to show: %s", work)
		}
		time.Sleep(time.Minute)
	})
}

// dates is what an answer says about when its times were known.
type dates struct {
	At     time.Time
	Boards []struct {
		AsOf *time.Time `json:"as_of"`
	}
}

// dated gives a live departure for each of its times, zero for one that is not
// known, and one from the timetable.
type dated struct {
	town
	asOf []time.Time
}

func (p dated) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	line := transit.Line{ID: "1", Mode: transit.ModeMetro}
	out := []transit.Departure{{StopID: q.StopID, Line: line, Scheduled: q.Now.Add(time.Minute), Status: transit.StatusScheduled}}
	for i, asOf := range p.asOf {
		at := q.Now.Add(time.Duration(i+2) * time.Minute)
		out = append(out, transit.Departure{StopID: q.StopID, Line: line, Scheduled: at, Predicted: &at, AsOf: asOf, Status: transit.StatusScheduled})
	}
	return out, nil
}

func TestBoardsSayHowOldTheirLiveTimesAre(t *testing.T) {
	old := now.Add(-5 * time.Minute)
	for name, tt := range map[string]struct {
		asOf []time.Time
		want *time.Time
	}{
		"the oldest":                   {[]time.Time{now.Add(-20 * time.Second), old}, &old},
		"unknown":                      {[]time.Time{{}}, &now},
		"one unknown, one old":         {[]time.Time{{}, old}, &old},
		"ahead of the server":          {[]time.Time{now.Add(2 * time.Minute)}, &now},
		"timetabled":                   {nil, nil},
		"an old one that is not shown": {[]time.Time{now, now, old}, &now},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := handler(t, src, map[string]transit.Provider{"town": dated{asOf: tt.asOf}, "down": town{}}, nil)
			_, _, body := get(t, h, "/api/v1/departures?board=home")
			var a dates
			if err := json.Unmarshal([]byte(body), &a); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, a.Boards[0].AsOf); diff != "" {
				t.Errorf("as_of (-want +got):\n%s\n%s", diff, body)
			}
		})
	}
}

func TestStopSearchSaysWhyASavedSystemIsClosed(t *testing.T) {
	file, err := config.Decode([]byte(`
[providers.keyed]
type = "transitland"
feed = "f-x"
api_key = "${TT_UNSET_KEY}"
[providers.broken]
static_url = "ftp://example.org/header-secret.zip"
[[boards]]
name = "a"
system = "keyed"
stop = "1"
[[boards]]
name = "b"
system = "broken"
stop = "1"
`))
	if err != nil {
		t.Fatal(err)
	}
	a := &app.App{Now: func() time.Time { return now }}
	saved, err := a.OpenSaved(file, app.Saved{})
	if err != nil {
		t.Fatal(err)
	}
	h := httpapi.New(httpapi.Config{App: a, Log: slog.New(slog.DiscardHandler)}, httpapi.State{File: file, Saved: saved})
	for id, want := range map[string]string{"keyed": "TT_UNSET_KEY is not set", "broken": "The log says why"} {
		if code, _, body := get(t, h, "/api/v1/systems/"+id+"/stops?q=central"); code == http.StatusOK || !strings.Contains(body, want) || strings.Contains(body, "secret") {
			t.Errorf("%s: %d %s, want %q", id, code, body, want)
		}
	}
}

func TestDeparturesSayHowTheyAreObtained(t *testing.T) {
	src := `[providers.ferry]
type = "transitland"
feed = "f-ferry"
api_key = "secret-key"
[providers.timetable]
static_url = "https://example.org/g.zip"
[[boards]]
name = "pier"
[[boards.stops]]
system = "ferry"
stop = "1"
fallback = { system = "timetable", stop = "A" }
[[boards.stops]]
system = "ferry"
stop = "2"
`
	h, _ := handler(t, src, map[string]transit.Provider{"ferry": town{}, "timetable": town{}}, nil)
	_, _, body := get(t, h, "/api/v1/departures")
	want := `"sources":[{"system":"ferry","title":"ferry","via":"transitland","credit":{"text":"Data from ferry, through Transitland.","url":"https://www.transit.land/terms","label":"Transitland terms"},"used":true},` +
		`{"system":"timetable","title":"timetable","via":"schedule","credit":{"text":"Data from timetable. License not stated: ask the agency before reusing it."},"fallback":true}]`
	if !strings.Contains(body, want) || strings.Contains(body, "secret-key") {
		t.Errorf("body %s", body)
	}
	h, _ = handler(t, src, map[string]transit.Provider{"ferry": town{err: errors.New("down")}, "timetable": town{}}, nil)
	_, _, body = get(t, h, "/api/v1/departures")
	if strings.Count(body, `"used":true`) != 1 || !strings.Contains(body, `"fallback":true,"used":true`) {
		t.Errorf("with the fallback: %s", body)
	}
	if _, _, body := get(t, h, "/api/v1/systems/ferry"); !strings.Contains(body, `"via":"transitland"`) {
		t.Errorf("system %s", body)
	}
}

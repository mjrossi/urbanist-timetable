package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// counted is a town that counts its requests.
type counted struct {
	town
	calls atomic.Int32
}

func (p *counted) Departures(ctx context.Context, q transit.Query) ([]transit.Departure, error) {
	p.calls.Add(1)
	return p.town.Departures(ctx, q)
}

const tram = "[[boards]]\nname = \"tram\"\nsystem = \"town\"\nstop = \"T\"\n"

type answer struct {
	Configured  bool
	Error       string
	NoticeError string `json:"notice_error"`
	Boards      []struct{ Name string }
}

func departures(t *testing.T, h http.Handler) (a answer, names string) {
	t.Helper()
	code, _, body := get(t, h, "/api/v1/departures")
	if err := json.Unmarshal([]byte(body), &a); code != http.StatusOK || err != nil {
		t.Fatalf("%d %s", code, body)
	}
	all := make([]string, len(a.Boards))
	for i, b := range a.Boards {
		all[i] = b.Name
	}
	return a, strings.Join(all, " ")
}

func TestSetBoards(t *testing.T) {
	home, down := &counted{}, &counted{}
	provs := map[string]transit.Provider{"town": home, "down": down}
	s, _ := handler(t, src, provs, nil)
	departures(t, s)
	s.Set(state(t, src+tram, provs))
	if _, names := departures(t, s); names != "home work tram" {
		t.Errorf("boards %q", names)
	}
	if home.calls.Load() != 2 || down.calls.Load() != 1 {
		t.Errorf("%d and %d requests, want 2 and 1: unchanged boards are not asked for again", home.calls.Load(), down.calls.Load())
	}
	// The same name at another stop is another board.
	s.Set(state(t, strings.Replace(src, `stop = "W"`, `stop = "V"`, 1), provs))
	if _, _, body := get(t, s, "/api/v1/departures"); !strings.Contains(body, `"title":"V"`) || strings.Contains(body, "tram") {
		t.Errorf("body %s", body)
	}
	s.Set(httpapi.State{File: state(t, "", nil).File, OpenErr: app.ErrNoBoards})
	if a, _ := departures(t, s); a.Configured || a.NoticeError != "" {
		t.Errorf("without boards: %+v", a)
	}
}

func TestSetAMistake(t *testing.T) {
	bad := httpapi.State{File: &config.File{}, OpenErr: errors.New("config: line 3: header-secret")}
	gone := httpapi.State{File: &config.File{}, OpenErr: fs.ErrNotExist}
	provs := map[string]transit.Provider{"town": &counted{}, "down": town{}}
	good := state(t, src, provs)
	s, log := handler(t, src, provs, nil)
	departures(t, s)
	for _, tt := range []struct {
		st   httpapi.State
		want string
	}{{bad, "has a mistake"}, {gone, "is gone"}, {bad, "has a mistake"}} {
		s.Set(tt.st)
		if a, names := departures(t, s); names != "home work" || !strings.Contains(a.NoticeError, tt.want) || a.Error != "" || strings.Contains(a.NoticeError, "secret") {
			t.Errorf("%s: %q, %+v", tt.want, names, a)
		}
	}
	if !strings.Contains(log.String(), "line 3") {
		t.Errorf("the log does not say why: %s", log)
	}
	s.Set(good)
	if a, _ := departures(t, s); a.NoticeError != "" {
		t.Errorf("fixed, but %+v", a)
	}
	if n := provs["town"].(*counted).calls.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}

	// Without boards to keep, the page tells only the problem.
	s, _ = handler(t, "", nil, app.ErrNoBoards)
	s.Set(bad)
	if a, _ := departures(t, s); a.Error == "" || a.NoticeError != "" {
		t.Errorf("a first file with a mistake: %+v", a)
	}
	s.Set(gone)
	if a, _ := departures(t, s); a.Configured || a.Error != "" {
		t.Errorf("no file: %+v", a)
	}
}

// A request under way is answered from the configuration it started with.
func TestSetDuringARequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provs := map[string]transit.Provider{"town": town{}, "down": slow{}}
		s, _ := handler(t, src, provs, nil)
		go func() { time.Sleep(time.Second); s.Set(state(t, tram, provs)) }()
		if _, names := departures(t, s); names != "home work" {
			t.Errorf("boards %q", names)
		}
		if _, names := departures(t, s); names != "tram" {
			t.Errorf("boards %q after the change", names)
		}
		time.Sleep(time.Minute)
	})
}

// A section can lose its live feeds, and with them the key it lacked, and still
// read the same provider.
func TestSetForgetsOldNotes(t *testing.T) {
	provs := map[string]transit.Provider{"town": town{}, "down": town{}}
	before := state(t, src, provs)
	before.Saved.Notes = []app.ScheduleOnly{{System: "town", Vars: []string{"TT_UNSET"}}}
	s := httpapi.New(httpapi.Config{App: &app.App{Now: func() time.Time { return now }}, Log: slog.New(slog.DiscardHandler)}, before)
	if _, _, body := get(t, s, "/api/v1/departures"); !strings.Contains(body, "TT_UNSET") {
		t.Fatal(body)
	}
	s.Set(state(t, src, provs))
	if _, _, body := get(t, s, "/api/v1/departures"); strings.Contains(body, "TT_UNSET") {
		t.Errorf("still says what was missing: %s", body)
	}
}

func TestSetKeepsSearchedSystems(t *testing.T) {
	const demo = "[providers.unsaved]\ntype = \"demo\"\n[[providers.unsaved.lines]]\nid = \"azul\"\nheadway = \"6m\"\n"
	provs := map[string]transit.Provider{"town": town{}, "down": town{}}
	s, _ := handler(t, demo+src, provs, nil)
	path := "/api/v1/systems/unsaved/departures?stop=1"
	if _, _, body := get(t, s, path); !strings.Contains(body, "azul") {
		t.Fatal(body)
	}
	s.Set(state(t, strings.Replace(demo, "azul", "verde", 1)+src, provs))
	if _, _, body := get(t, s, path); !strings.Contains(body, "verde") {
		t.Errorf("a changed section still answers as before: %s", body)
	}
}

func TestSetWhileAnswering(t *testing.T) {
	provs := map[string]transit.Provider{"town": town{}, "down": town{}}
	s, _ := handler(t, src, provs, nil)
	states := []httpapi.State{state(t, src+tram, provs), state(t, src, provs), {File: &config.File{}, OpenErr: errors.New("bad")}}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 50 {
				if i == 0 {
					s.Set(states[j%len(states)])
					continue
				}
				for _, path := range []string{"/api/v1/departures", "/api/v1/status", "/api/v1/systems/town/stops?q=central"} {
					if code, _, body := get(t, s, path); code != http.StatusOK {
						t.Errorf("%s: %d %s", path, code, body)
					}
				}
			}
		})
	}
	wg.Wait()
}

func TestStatus(t *testing.T) {
	quota := []config.QuotaUse{{Providers: []string{"town"}, Requests: 1200, Quota: 1000}}
	for name, tt := range map[string]struct {
		clock app.ClockState
		want  string
	}{
		"off":         {app.ClockState{}, `{"state": "off", "sent": false}`},
		"running":     {app.ClockState{Running: true, Sent: true}, `{"state": "running", "sent": true}`},
		"at first":    {app.ClockState{Running: true}, `{"state": "running", "sent": false}`},
		"failing":     {app.ClockState{Running: true, Failing: true}, `{"state": "failing", "sent": false, "error": "The clock does not take what it is sent. Check its address, and that it is on. The log says why."}`},
		"not started": {app.ClockState{Unset: []string{"CLOCK_KEY"}}, `{"state": "not started", "sent": false, "unset": ["CLOCK_KEY"], "error": "CLOCK_KEY is not set where Urbanist Timetable runs."}`},
		"kept":        {app.ClockState{Running: true, Failing: true, Failed: true}, `{"state": "kept", "sent": false, "error": "The clock cannot use the configuration. The log says why."}`},
	} {
		t.Run(name, func(t *testing.T) {
			tt.clock.Quota = quota
			a := &app.App{Now: func() time.Time { return now }}
			s := httpapi.New(httpapi.Config{App: a, Log: slog.New(slog.DiscardHandler), Clock: func() app.ClockState { return tt.clock }},
				state(t, src+"[providers.keyed]\nstatic_url = \"https://example.org/${TT_UNSET}\"\n", map[string]transit.Provider{}))
			_, _, body := get(t, s, "/api/v1/status")
			want := parsed(t, `{"configuration": {"loaded_at": "2026-12-31T11:45:00Z", "unset": ["TT_UNSET"]}, "clock": `+tt.want+`,
				"quota": [{"systems": ["town"], "requests_per_month": 1200, "quota": 1000, "over": true}]}`)
			if diff := cmp.Diff(want, parsed(t, body)); diff != "" {
				t.Errorf("status (-want +got):\n%s", diff)
			}
		})
	}
	running := httpapi.Config{App: &app.App{Now: func() time.Time { return now }}, Log: slog.New(slog.DiscardHandler), Clock: func() app.ClockState { return app.ClockState{Running: true} }}
	r := httpapi.New(running, state(t, src, map[string]transit.Provider{"town": town{}, "down": town{}}))
	r.Set(httpapi.State{File: &config.File{}, OpenErr: errors.New("bad")})
	if _, _, body := get(t, r, "/api/v1/status"); !strings.Contains(body, `"state":"kept"`) {
		t.Errorf("a running clock after a mistake: %s", body)
	}
	s, _ := handler(t, src, map[string]transit.Provider{"town": town{}, "down": town{}}, nil)
	s.Set(httpapi.State{File: &config.File{}, OpenErr: errors.New("header-secret")})
	if _, _, body := get(t, s, "/api/v1/status"); !strings.Contains(body, "The configuration file has a mistake") || strings.Contains(body, "secret") || !strings.Contains(body, `"state":"off"`) {
		t.Errorf("after a mistake: %s", body)
	}
}

// The same board of a section that was opened again has other departures.
func TestSetWithAnotherProvider(t *testing.T) {
	withFallback := strings.Replace(src, "stop = \"S\"\n", "stop = \"S\"\nfallback = { system = \"down\", stop = \"F\" }\n", 1)
	for name, tt := range map[string]struct{ src, changed string }{
		"of its stop": {src, "town"}, "of its fallback": {withFallback, "down"},
	} {
		t.Run(name, func(t *testing.T) {
			provs := map[string]transit.Provider{"town": &counted{}, "down": &counted{}}
			s, _ := handler(t, tt.src, provs, nil)
			ask := func() { get(t, s, "/api/v1/departures?board=home") }
			calls := func() int32 { return provs["town"].(*counted).calls.Load() }
			ask()
			s.Set(state(t, tt.src, provs))
			ask()
			if n := calls(); n != 1 {
				t.Fatalf("%d requests for the same board, want 1", n)
			}
			provs = maps.Clone(provs)
			before := calls()
			if tt.changed == "town" {
				before = 0
			}
			provs[tt.changed] = &counted{}
			s.Set(state(t, tt.src, provs))
			ask()
			if n := calls() - before; n != 1 {
				t.Errorf("%d requests after the change, want 1", n)
			}
		})
	}
}

// flaky fails like a network does: from another port each time.
type flaky struct{ n atomic.Int32 }

func (f *flaky) Departures(context.Context, transit.Query) ([]transit.Departure, error) {
	return nil, fmt.Errorf("read tcp 192.0.2.7:%d->198.51.100.1:443: connection reset by peer", 50000+f.n.Add(1))
}

// An open page asks again and again, which must not repeat what is wrong.
func TestLastingProblemsAreLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		s := httpapi.New(httpapi.Config{App: &app.App{Now: time.Now}, Log: slog.New(slog.NewTextHandler(&log, nil))},
			state(t, src, map[string]transit.Provider{"town": &flaky{}, "down": town{}}))
		for range 3 {
			get(t, s, "/api/v1/departures")
			time.Sleep(time.Minute)
		}
		if n := strings.Count(log.String(), "board not loaded"); n != 1 {
			t.Errorf("logged %d times, want once:\n%s", n, log.String())
		}
		s.Set(state(t, src, map[string]transit.Provider{"town": town{}, "down": town{}}))
		for range 2 {
			get(t, s, "/api/v1/departures")
			time.Sleep(time.Minute)
		}
		if n := strings.Count(log.String(), "board complete again"); n != 1 {
			t.Errorf("the end is logged %d times, want once:\n%s", n, log.String())
		}
	})
}

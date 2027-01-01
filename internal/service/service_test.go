package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func parse(t *testing.T, src string) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(src), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

const demoBoard = `
[providers.demo]
[[providers.demo.lines]]
id = "azul"
headsign = "Reboleira"
headway = "6m"
[[boards]]
name = "metro"
system = "demo"
stop = "s1"
`

func TestRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var once sync.Once
	pushed := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		once.Do(func() { pushed <- r.URL.Path; cancel() })
	}))
	defer srv.Close()

	state := filepath.Join(t.TempDir(), "state.json")
	var log bytes.Buffer
	hidden := "[[boards]]\nname = \"hidden\"\nsystem = \"demo\"\nstop = \"s2\"\nclock.show = false\n"
	c, err := New(parse(t, "[clock]\nurl = \""+srv.URL+"\"\n"+demoBoard+hidden), nil, &app.App{}, Options{
		State: state, Version: "1.2.3", Log: slog.New(slog.NewTextHandler(&log, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
	select {
	case path := <-pushed:
		if !strings.Contains(path, "metro") {
			t.Errorf("pushed to %s, want the board's app", path)
		}
	default:
		t.Error("nothing was pushed")
	}
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	if !strings.Contains(lines[0], "version=1.2.3") || !strings.Contains(lines[len(lines)-1], "msg=stopped") {
		t.Errorf("log starts %q and ends %q", lines[0], lines[len(lines)-1])
	}
	if b, err := os.ReadFile(state); err != nil || !strings.Contains(string(b), `"metro"`) || strings.Contains(string(b), "hidden") {
		t.Errorf("state file %q, %v; want the name of the board on the clock", b, err)
	}
}

func TestNewErrors(t *testing.T) {
	const unknownType = "[providers.x]\ntype = \"nowhere\"\n[[boards]]\nname = \"a\"\nsystem = \"x\"\nstop = \"1\"\n"
	tests := map[string]struct{ src, want string }{
		"the clock is checked first": {"[clock]\nurl = \"ftp://clock.local\"\n" + unknownType, "clock url"},
		"unknown provider type":      {"[clock]\nurl = \"http://clock.local\"\n" + unknownType, "providers.x"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := New(parse(t, tt.src), nil, &app.App{}, Options{Log: slog.New(slog.DiscardHandler)})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q in it", err, tt.want)
			}
		})
	}
}

// A bare host must identify its clock too.
func TestCleanupIdentifiesTheClock(t *testing.T) {
	for _, u := range []string{"192.168.1.50", "http://192.168.1.50/"} {
		clock, err := awtrix.NewClient(u)
		if err != nil {
			t.Fatal(err)
		}
		if got := newCleanup(&config.Config{}, "", clock, nil).Clock; got != "192.168.1.50" {
			t.Errorf("%q: clock = %q", u, got)
		}
	}
}

func TestCleanupFollowsQuietHours(t *testing.T) {
	clock, err := awtrix.NewClient("192.168.1.50")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Clock: config.Clock{QuietHours: "23:00-06:00"}}
	c := newCleanup(cfg, "", clock, nil)
	if night := time.Date(2026, 11, 24, 0, 30, 0, 0, cfg.Location()); c.Quiet == nil || !c.Quiet(night) {
		t.Error("cleanup is not paused in quiet hours")
	}
}

// counting is a provider that counts its requests.
type counting struct{ calls atomic.Int32 }

func (c *counting) Departures(context.Context, transit.Query) ([]transit.Departure, error) {
	c.calls.Add(1)
	return nil, nil
}

func TestNewWithoutAKey(t *testing.T) {
	f, err := config.Decode([]byte("[clock]\nurl = \"http://c\"\n" + demoBoard + "[[boards]]\nname = \"bus\"\nsystem = \"cta\"\nstop = \"1\"\n[[boards]]\nname = \"lisbon\"\nsystem = \"metro-lisboa\"\nstop = \"1\"\n[providers.spare]\ntype = \"gtfsrt\"\nstatic_url = \"https://example.org/${SPARE_KEY}\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, missing, err := f.ConfigForClock(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(cfg, missing, &app.App{}, Options{Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.runners) != 3 {
		t.Errorf("%d boards run, want 3", len(c.runners))
	}
	if got := slices.Sorted(maps.Keys(c.missing)); !slices.Equal(got, []string{"cta", "metro-lisboa"}) {
		t.Errorf("missing keys are told for %v, want only what the boards read", got)
	}
	// CTA's schedule needs no key; Metro de Lisboa has nothing without one.
	_, err = c.provs["metro-lisboa"].Departures(t.Context(), transit.Query{StopID: "1"})
	if err == nil || !strings.Contains(err.Error(), "METRO_LISBOA_CLIENT_ID") {
		t.Errorf("metro-lisboa: %v, want its variables named", err)
	}
}

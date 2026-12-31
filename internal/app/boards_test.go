package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func decode(t *testing.T, src string) *config.File {
	t.Helper()
	file, err := config.Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

const (
	demoBoards = `
[providers.demo]
[[providers.demo.lines]]
id = "azul"
headway = "6m"
[[boards]]
name = "metro"
system = "demo"
stop = "s1"
per_row = 2
[[boards]]
name = "bus"
system = "demo"
stop = "s2"
fallback = { system = "demo", stop = "s3" }
`
	// townBlock needs a key for live times, but not for its schedule.
	townBlock = `
[providers.town]
static_url = "http://127.0.0.1:1/gtfs.zip"
realtime_urls = ["http://127.0.0.1:1/rt?key=${TT_UNSET}"]
`
	townBoard = `
[[boards]]
name = "town"
system = "town"
stop = "1"
`
)

func TestBoards(t *testing.T) {
	src := townBlock + demoBoards + townBoard
	townNote := []ScheduleOnly{{System: "town", Vars: []string{"TT_UNSET"}}}
	tests := map[string]struct {
		src     string
		names   []string
		want    []string
		notes   []ScheduleOnly
		wantErr error
	}{
		"all":                       {src, nil, []string{"metro", "bus", "town"}, townNote, nil},
		"one, whatever others lack": {src, []string{"metro"}, []string{"metro"}, nil, nil},
		"none by that name":         {src, []string{"tram"}, nil, nil, &UnknownBoardError{Name: "tram", Names: []string{"metro", "bus", "town"}}},
		"several, as asked for":     {src, []string{"bus", "metro"}, []string{"bus", "metro"}, nil, nil},
		"an empty name":             {src, []string{""}, nil, nil, &UnknownBoardError{Names: []string{"metro", "bus", "town"}}},
		"no boards":                 {"", nil, nil, nil, ErrNoBoards},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			boards, notes, err := (&App{}).Boards(decode(t, tt.src), tt.names)
			var unknown *UnknownBoardError
			switch {
			case errors.As(err, &unknown):
				if diff := cmp.Diff(tt.wantErr, error(unknown)); diff != "" {
					t.Errorf("error (-want +got):\n%s", diff)
				}
			case !errors.Is(err, tt.wantErr):
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			var got []string
			for _, b := range boards {
				got = append(got, b.Fetch.Name)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("boards (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.notes, notes); diff != "" {
				t.Errorf("notes (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBoardsSaysWhatToFetch(t *testing.T) {
	boards, _, err := (&App{}).Boards(decode(t, demoBoards), nil)
	if err != nil {
		t.Fatal(err)
	}
	metro, bus := boards[0], boards[1]
	if metro.Config.PerRow != 2 || metro.Fetch.Window != config.DefaultWindow || metro.Fetch.Stops[0].StopID != "s1" {
		t.Errorf("metro = %+v", metro.Fetch)
	}
	if diff := cmp.Diff(map[string]string{"demo:s3": "demo"}, bus.Fetch.FallbackBlocks); diff != "" {
		t.Errorf("fallback blocks (-want +got):\n%s", diff)
	}
}

// The note explains departures that a later error does not.
func TestBoardsKeepsNotesWithAnError(t *testing.T) {
	src := townBlock + "[providers.x]\ntype = \"nowhere\"\n" + townBoard + "[[boards]]\nname = \"x\"\nsystem = \"x\"\nstop = \"1\"\n"
	_, notes, err := (&App{}).Boards(decode(t, src), nil)
	if err == nil {
		t.Error("an unknown provider type is no error")
	}
	if diff := cmp.Diff([]ScheduleOnly{{System: "town", Vars: []string{"TT_UNSET"}}}, notes); diff != "" {
		t.Errorf("notes (-want +got):\n%s", diff)
	}
}

func TestOpenSaved(t *testing.T) {
	src := townBlock + demoBoards + "[providers.broken]\nstatic_url = \"ftp://127.0.0.1/gtfs.zip\"\n" + townBoard +
		"[[boards]]\nname = \"broken\"\nsystem = \"broken\"\nstop = \"1\"\n"
	saved, err := (&App{}).OpenSaved(decode(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Boards) != 4 {
		t.Fatalf("%d boards, want 4", len(saved.Boards))
	}
	for _, b := range saved.Boards {
		for i, s := range b.Fetch.Stops {
			if s.Provider != saved.Providers[b.Fetch.Sources[i]] {
				t.Errorf("%s does not read the shared provider", b.Fetch.Name)
			}
		}
	}
	if diff := cmp.Diff([]ScheduleOnly{{System: "town", Vars: []string{"TT_UNSET"}}}, saved.Notes); diff != "" {
		t.Errorf("notes (-want +got):\n%s", diff)
	}
	if _, err := saved.Providers["broken"].Departures(t.Context(), transit.Query{}); err == nil || !strings.Contains(err.Error(), "static_url") {
		t.Errorf("a source that cannot be opened answers %v, want its mistake", err)
	}
	if _, _, err := (&App{}).Boards(decode(t, src), nil); err == nil {
		t.Error("Boards hides a source that cannot be opened")
	}
}

func TestOpenSavedWithoutBoards(t *testing.T) {
	if _, err := (&App{}).OpenSaved(decode(t, "")); !errors.Is(err, ErrNoBoards) {
		t.Errorf("err = %v, want ErrNoBoards", err)
	}
}

func TestSchedulerBoardUsesBoardTimezone(t *testing.T) {
	src := `[clock]
url = "http://clock.local"
timezone = "Europe/Lisbon"
quiet_hours = "23:00-06:00"
[providers.demo]
[[providers.demo.lines]]
id = "azul"
headway = "6m"
[[boards]]
name = "lisbon"
system = "demo"
stop = "s1"
clock = { active_hours = "07:00-09:00" }
[[boards]]
name = "tokyo"
system = "demo"
stop = "s1"
clock = { timezone = "Asia/Tokyo", active_hours = "07:00-09:00" }
`
	cfg, err := config.Parse([]byte(src), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	provs := map[string]transit.Provider{"demo": nil}
	// 08:00 in Lisbon is 17:00 in Tokyo, so only the Lisbon board is active.
	instant := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		board, zone string
		active      bool
	}{
		{"lisbon", "Europe/Lisbon", true},
		{"tokyo", "Asia/Tokyo", false},
	}
	for i, tt := range tests {
		sb, err := SchedulerBoard(cfg, cfg.Boards[i], provs)
		if err != nil {
			t.Fatal(err)
		}
		if sb.Name != tt.board || sb.Location.String() != tt.zone {
			t.Errorf("board %s: location = %s, want %s", sb.Name, sb.Location, tt.zone)
		}
		if got := sb.Active(instant.In(sb.Location)); got != tt.active {
			t.Errorf("board %s: active = %v, want %v", sb.Name, got, tt.active)
		}
		// 00:30 in Lisbon is 09:30 in Tokyo.
		night := time.Date(2026, 11, 24, 0, 30, 0, 0, time.UTC)
		if sb.Quiet(instant.In(sb.Location)) || !sb.Quiet(night.In(sb.Location)) {
			t.Errorf("board %s: quiet hours do not follow the top-level time zone", sb.Name)
		}
	}
}

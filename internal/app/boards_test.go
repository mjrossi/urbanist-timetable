package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/source"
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

// The note explains departures that an error does not, whichever section comes
// first.
func TestBoardsKeepsNotesWithAnError(t *testing.T) {
	for _, bad := range []string{"a", "x"} {
		src := townBlock + "[providers." + bad + "]\ntype = \"nowhere\"\n" + townBoard + "[[boards]]\nname = \"x\"\nsystem = \"" + bad + "\"\nstop = \"1\"\n"
		_, notes, err := (&App{}).Boards(decode(t, src), nil)
		if err == nil {
			t.Error("an unknown provider type is no error")
		}
		if diff := cmp.Diff([]ScheduleOnly{{System: "town", Vars: []string{"TT_UNSET"}}}, notes); diff != "" {
			t.Errorf("notes beside %s (-want +got):\n%s", bad, diff)
		}
	}
}

func TestOpenSaved(t *testing.T) {
	src := townBlock + demoBoards + "[providers.broken]\nstatic_url = \"ftp://127.0.0.1/gtfs.zip\"\n" + townBoard +
		"[[boards]]\nname = \"broken\"\nsystem = \"broken\"\nstop = \"1\"\n"
	saved, err := (&App{}).OpenSaved(decode(t, src), Saved{})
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
	if _, err := (&App{}).OpenSaved(decode(t, ""), Saved{}); !errors.Is(err, ErrNoBoards) {
		t.Errorf("err = %v, want ErrNoBoards", err)
	}
}

func TestOpenSavedKeepsUnchangedProviders(t *testing.T) {
	section := func(name, settings string) string { return "[providers." + name + "]\n" + settings + "\n" }
	board := func(name, system string) string {
		return "[[boards]]\nname = \"" + name + "\"\nsystem = \"" + system + "\"\nstop = \"1\"\n"
	}
	const (
		url   = `static_url = "https://example.org/a.zip"`
		other = `static_url = "https://example.org/b.zip"`
		bad   = `static_url = "ftp://example.org/a.zip"`
		keyed = "type = \"gtfsrt\"\nstatic_url = \"https://example.org/${TT_UNSET}\""
	)
	tests := map[string]struct {
		before, after, name string
		want                bool
	}{
		"a board is added":        {section("a", url) + board("x", "a"), section("a", url) + board("x", "a") + board("y", "a"), "a", true},
		"another section changed": {section("a", url) + section("b", url) + board("x", "a") + board("y", "b"), section("a", url) + section("b", other) + board("x", "a") + board("y", "b"), "a", true},
		"its address changed":     {section("a", url) + board("x", "a"), section("a", other) + board("x", "a"), "a", false},
		"only its credit changed": {section("a", url) + board("x", "a"), section("a", url+"\ncredit = \"Data: Example\"\nlicense = \"CC-BY-4.0\"") + board("x", "a"), "a", true},
		"it was fixed":            {section("a", bad) + board("x", "a"), section("a", url) + board("x", "a"), "a", false},
		"its key is still unset":  {section("a", keyed) + board("x", "a"), section("a", keyed) + board("x", "a") + board("y", "a"), "a", true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			before, err := (&App{}).OpenSaved(decode(t, tt.before), Saved{})
			if err != nil {
				t.Fatal(err)
			}
			after, err := (&App{}).OpenSaved(decode(t, tt.after), before)
			if err != nil {
				t.Fatal(err)
			}
			if got := before.Providers[tt.name] == after.Providers[tt.name]; got != tt.want {
				t.Errorf("kept = %t, want %t", got, tt.want)
			}
			if after.Boards[0].Fetch.Stops[0].Provider != after.Providers[tt.name] {
				t.Error("the board does not read the provider")
			}
		})
	}

	t.Run("a section is renamed", func(t *testing.T) {
		before, _ := (&App{}).OpenSaved(decode(t, section("a", url)+board("x", "a")), Saved{})
		after, err := (&App{}).OpenSaved(decode(t, section("b", url)+board("x", "b")), before)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := after.Providers["a"]; ok || after.Providers["b"] == before.Providers["a"] {
			t.Error("the section's old provider is still used")
		}
	})
	t.Run("a schedule without live times is still noted", func(t *testing.T) {
		src := townBlock + townBoard
		before, _ := (&App{}).OpenSaved(decode(t, src), Saved{})
		after, err := (&App{}).OpenSaved(decode(t, src), before)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(before.Notes, after.Notes); diff != "" || len(after.Notes) == 0 {
			t.Errorf("notes (-want +got):\n%s", diff)
		}
	})
}

// Undoing a mistake brings back what the section had loaded.
func TestOpenSavedRemembersAWorkingProvider(t *testing.T) {
	section := func(settings string) string {
		return "[providers.a]\n" + settings + "\n[[boards]]\nname = \"x\"\nsystem = \"a\"\nstop = \"1\"\n"
	}
	good := section(`static_url = "https://example.org/a.zip"`)
	for name, mistake := range map[string]string{
		"a bad address":  section(`static_url = "ftp://example.org/a.zip"`),
		"an unset key":   section("type = \"gtfsrt\"\nstatic_url = \"https://example.org/${TT_UNSET}\""),
		"schedule alone": section("static_url = \"https://example.org/a.zip\"\nrealtime_urls = [\"https://example.org/${TT_UNSET}\"]"),
	} {
		for pooled, a := range map[string]*App{"": {}, ", pooled": {Pool: &source.Pool{}}} {
			t.Run(name+pooled, func(t *testing.T) {
				before, err := a.OpenSaved(decode(t, good), Saved{})
				if err != nil {
					t.Fatal(err)
				}
				saved := before
				for range 2 {
					if saved, err = a.OpenSaved(decode(t, mistake), saved); err != nil {
						t.Fatal(err)
					}
				}
				if _, broken := saved.Broken["a"]; broken != (name == "a bad address") {
					t.Errorf("broken = %v", saved.Broken)
				}
				after, err := a.OpenSaved(decode(t, good), saved)
				if err != nil {
					t.Fatal(err)
				}
				if after.Providers["a"] != before.Providers["a"] {
					t.Error("the provider was opened again")
				}
				if len(after.Notes) != 0 || len(after.Broken) != 0 {
					t.Errorf("notes %v and broken %v remain", after.Notes, after.Broken)
				}
			})
		}
	}
}

const (
	bartBoard = "[[boards]]\nname = \"b\"\nsystem = \"bart\"\nstop = \"EMBR\"\n"
	mbtaBoard = "[[boards]]\nname = \"m\"\nsystem = \"mbta\"\nstop = \"place-pktrm\"\n"
)

// pooled is the provider of the system called id that others get from a's pool.
func pooled(t *testing.T, a *App, id string) transit.Provider {
	t.Helper()
	held, release := a.Holding()
	defer release()
	p, _, err := held.OpenSource(t.Context(), &config.File{}, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConfigurationsShareSystems(t *testing.T) {
	a := &App{Pool: &source.Pool{}}
	open := func(src string, prev Saved) Saved {
		t.Helper()
		s, err := a.OpenSaved(decode(t, src), prev)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	one, two := open(bartBoard, Saved{}), open(bartBoard+mbtaBoard, Saved{})
	bart := one.Providers["bart"]
	if two.Providers["bart"] != bart || pooled(t, a, "bart") != bart {
		t.Fatal("the same system was opened twice")
	}
	one = open(mbtaBoard, one)
	if one.Providers["mbta"] != two.Providers["mbta"] || pooled(t, a, "bart") != bart {
		t.Error("a change in one configuration touched the other's systems")
	}
	two = open("[providers.b]\nsystem = \"bart\"\n"+strings.Replace(bartBoard, "\"bart\"", "\"b\"", 1)+mbtaBoard, two)
	if two.Providers["b"] != bart {
		t.Error("the system was opened again under another name")
	}
	two.Close()
	if pooled(t, a, "bart") == bart {
		t.Error("bart is open, and nothing holds it")
	}
	if pooled(t, a, "mbta") != one.Providers["mbta"] {
		t.Error("mbta was let go while a configuration reads it")
	}
	one.Close()
	if pooled(t, a, "mbta") == one.Providers["mbta"] {
		t.Error("mbta is open, and nothing holds it")
	}
}

// Undoing a mistake finds the system in the pool, and closing lets go of it.
func TestSavedHoldsWhatItRemembers(t *testing.T) {
	a := &App{Pool: &source.Pool{}}
	good := "[providers.a]\nsystem = \"bart\"\n" + strings.Replace(bartBoard, `"bart"`, `"a"`, 1)
	bad := strings.Replace(good, "\n", "\nstatic_url = \"ftp://example.org/a.zip\"\n", 1)
	saved, err := a.OpenSaved(decode(t, good), Saved{})
	if err != nil {
		t.Fatal(err)
	}
	bart := saved.Providers["a"]
	for range 2 {
		if saved, err = a.OpenSaved(decode(t, bad), saved); err != nil || saved.Broken["a"] == nil {
			t.Fatalf("err %v, broken %v", err, saved.Broken)
		}
		if pooled(t, a, "bart") != bart {
			t.Fatal("let go during the mistake")
		}
	}
	saved.Close()
	if pooled(t, a, "bart") == bart {
		t.Error("bart is open, and nothing holds it")
	}
}

// Only OpenSaved gives something that can be closed.
func TestOpeningOnceHoldsNothing(t *testing.T) {
	a := &App{Pool: &source.Pool{}}
	boards, _, err := a.Boards(decode(t, bartBoard), nil)
	if err != nil {
		t.Fatal(err)
	}
	if pooled(t, a, "bart") == boards[0].Fetch.Stops[0].Provider {
		t.Error("bart stays open for good")
	}
}

func TestOpenSavedErrorKeepsPrev(t *testing.T) {
	a := &App{Pool: &source.Pool{}}
	prev, err := a.OpenSaved(decode(t, bartBoard), Saved{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.OpenSaved(decode(t, bartBoard+"per_row = -1\n"), prev); err == nil {
		t.Fatal("no error")
	}
	if pooled(t, a, "bart") != prev.Providers["bart"] {
		t.Error("the boards that stay lost their system")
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

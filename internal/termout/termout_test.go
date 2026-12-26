package termout_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

var update = flag.Bool("update", false, "rewrite golden files")

var at = time.Date(2026, 11, 25, 22, 31, 0, 0, time.FixedZone("EST", -5*3600))

var (
	one   = transit.Line{ID: "1", ShortName: "1", Color: "#D82233", Mode: transit.ModeMetro}
	two   = transit.Line{ID: "2", ShortName: "2", Color: "#D82233", Mode: transit.ModeMetro}
	three = transit.Line{ID: "3", ShortName: "3", Color: "#D82233", Mode: transit.ModeMetro}
	bus   = transit.Line{ID: "735", ShortName: "735", Mode: transit.ModeBus}
	// One line under two route IDs, as Carris publishes them.
	variantA = transit.Line{ID: "103_4", ShortName: "727", Mode: transit.ModeBus}
	variantB = transit.Line{ID: "103_5", ShortName: "727", Mode: transit.ModeBus}
)

// dep departs in m minutes. Live departures carry a prediction.
func dep(l transit.Line, headsign string, m int, live bool) transit.Departure {
	t := at.Add(time.Duration(m) * time.Minute)
	d := transit.Departure{Line: l, Headsign: headsign, StopID: "127N", Scheduled: t, Status: transit.StatusScheduled}
	if live {
		d.Predicted = &t
	}
	return d
}

func directed(d transit.Departure, dir string) transit.Departure {
	d.Direction = dir
	return d
}

func board(deps ...transit.Departure) termout.Board {
	return termout.Board{Source: "mta-subway", Title: "Times Sq-42 St", At: at, Window: 90 * time.Minute, Departures: deps}
}

var live = board(
	dep(one, "Van Cortlandt Park-242 St", 2, true), dep(two, "Wakefield-241 St", 4, true),
	dep(three, "Harlem-148 St", 6, true), dep(one, "Van Cortlandt Park-242 St", 9, true),
	dep(two, "Wakefield-241 St", 14, true), dep(one, "Van Cortlandt Park-242 St", 16, true),
	dep(three, "Harlem-148 St", 18, true),
)

// wide mixes names whose characters take no column, one or two.
var wide = board(
	dep(transit.Line{ID: "a", ShortName: "山手", Color: "#80C241", Mode: transit.ModeRail}, "東京", 2, true),
	dep(one, "Sa\u0303o Sebastia\u0303o", 4, true), dep(one, "Reboleira", 12, true),
)

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Errorf("%s mismatch (-want +got):\n%s", name, diff)
	}
}

func TestText(t *testing.T) {
	canceled := dep(bus, "Cais do Sodré", 12, false)
	canceled.Status = transit.StatusCanceled
	tests := map[string]struct {
		b    termout.Board
		opts termout.Options
	}{
		"live":          {live, termout.Options{PerRow: 3}},
		"schedule_only": {board(dep(bus, "Cais do Sodré", 3, false), dep(bus, "Cais do Sodré", 15, true)), termout.Options{}},
		"canceled":      {board(dep(bus, "Cais do Sodré", 3, true), canceled), termout.Options{}},
		"color":         {board(dep(one, "Van Cortlandt Park-242 St", 2, true), dep(bus, "Cais do Sodré", 5, true)), termout.Options{Color: true}},
		"limit":         {live, termout.Options{Limit: 1, PerRow: 2}},
		"accents":       {board(dep(bus, "São Sebastião", 1, true), dep(bus, "Reboleira", 4, true)), termout.Options{}},
		"wide":          {wide, termout.Options{}},
		"wide_color":    {wide, termout.Options{Color: true}},
		"empty":         {board(), termout.Options{}},
		"empty_next":    {withNext(board(), at.Add(7*time.Hour+11*time.Minute)), termout.Options{}},
		"directions": {board(
			directed(dep(bus, "Circular", 2, true), "0"), directed(dep(bus, "Circular", 5, true), "1"),
			directed(dep(two, "Wakefield-241 St", 4, true), "0"),
		), termout.Options{}},
		"split_line": {board(
			directed(dep(variantA, "Caselas", 1, true), "0"), directed(dep(variantB, "Caselas", 13, true), "0"),
			directed(dep(variantB, "Circular", 5, true), "0"), directed(dep(variantA, "Circular", 8, true), "1"),
		), termout.Options{}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := termout.Text(&out, tt.b, tt.opts); err != nil {
				t.Fatal(err)
			}
			golden(t, name, out.Bytes())
		})
	}
}

func withNext(b termout.Board, next time.Time) termout.Board {
	b.Next = next
	return b
}

func TestJSON(t *testing.T) {
	b := board(dep(bus, "Cais do Sodré", 3, false), directed(dep(one, "Van Cortlandt Park-242 St", 2, true), "0"))
	b.Partial = true
	var out bytes.Buffer
	if err := termout.JSON(&out, b); err != nil {
		t.Fatal(err)
	}
	golden(t, "json", out.Bytes())

	out.Reset()
	if err := termout.JSON(&out, withNext(board(), at.Add(7*time.Hour))); err != nil {
		t.Fatal(err)
	}
	golden(t, "json_next", out.Bytes())

	out.Reset()
	if err := termout.JSON(&out, board()); err != nil {
		t.Fatal(err)
	}
	var v struct{ Departures []any }
	if err := json.Unmarshal(out.Bytes(), &v); err != nil || v.Departures == nil {
		t.Errorf("empty board: %s, %v; want departures to be []", out.String(), err)
	}
}

func TestControlCharactersAreRemoved(t *testing.T) {
	b := termout.Board{Title: "A\x1b[2J", At: at, Window: time.Hour, Departures: []transit.Departure{{
		Line: transit.Line{ID: "1", ShortName: "1\n"}, Headsign: "B\x1b]0;x\x07\u009bC", Scheduled: at.Add(time.Minute), Status: transit.StatusScheduled,
	}}}
	var out bytes.Buffer
	if err := termout.Text(&out, b, termout.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, r := range out.String() {
		if unicode.IsControl(r) && r != '\n' {
			t.Errorf("control character %U in %q", r, out.String())
		}
	}
}

func TestCleanRemovesControlAndFormatCharacters(t *testing.T) {
	if got := termout.Clean("a\x1b]0;x\x07b\u202ec\u009bd\ne"); got != "a]0;xbcde" {
		t.Errorf("Clean = %q", got)
	}
}

func TestPartialBoardSaysSo(t *testing.T) {
	b := board(dep(bus, "Cais do Sodré", 3, true))
	b.Partial = true
	var out bytes.Buffer
	if err := termout.Text(&out, b, termout.Options{}); err != nil {
		t.Fatal(err)
	}
	golden(t, "partial", out.Bytes())
	out.Reset()
	empty := board()
	empty.Partial = true
	if err := termout.Text(&out, empty, termout.Options{}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte("Some data is missing")) {
		t.Errorf("empty partial board: %q", out.String())
	}
}

var (
	forbidden = &transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://feeds.example.org/rt/trips", Hint: "check the key and headers the source needs"}
	busy      = &transit.Problem{Status: 503, Title: "Service Unavailable", Instance: "https://other.example.org/rt", Retryable: true}
	moved     = &transit.Problem{Status: 404, Title: "Not Found", Instance: "https://cdn.example.net/rt", Requested: "https://feeds.example.org/rt"}
)

func TestFooterExplainsProblems(t *testing.T) {
	const (
		partial     = "Some data could not be loaded.\n"
		forbiddenOK = "feeds.example.org refused access (403 Forbidden). Check the key and headers the source needs.\n"
	)
	for name, tc := range map[string]struct {
		partial   bool
		fallbacks []string
		problems  []error
		want      string
	}{
		"none":        {partial: true, want: "Some data is missing: see the warning.\n"},
		"other error": {partial: true, problems: []error{errors.New("timeout")}, want: "Some data is missing: see the warning.\n"},
		"problem": {
			partial:  true,
			problems: []error{&transit.PartialError{Err: fmt.Errorf("gtfsrt: GET x: %w", forbidden)}},
			want:     partial + forbiddenOK,
		},
		"repeated and mixed": {
			partial: true,
			problems: []error{
				fmt.Errorf("stop A: %w", forbidden),
				fmt.Errorf("stop B: %w", forbidden),
				errors.New("timeout"),
				&transit.PartialError{Err: errors.Join(errors.New("decode"), busy)},
			},
			want: partial + forbiddenOK + "other.example.org is unavailable (503 Service Unavailable).\n",
		},
		"same sentence at different paths": {
			partial: true,
			problems: []error{
				fmt.Errorf("stop A: %w", forbidden),
				fmt.Errorf("stop B: %w", &transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://feeds.example.org/rt/alerts", Hint: forbidden.Hint}),
			},
			want: partial + forbiddenOK,
		},
		"fallback only": {
			fallbacks: []string{"sched:BC"},
			problems:  []error{fmt.Errorf("gtfsrt: GET x: %w", forbidden)},
			want:      "Stop source unavailable; showing sched:BC.\n" + forbiddenOK,
		},
		"control characters": {
			partial:  true,
			problems: []error{&transit.Problem{Status: 500, Title: "Internal Server Error", Instance: "https://x.example/", Detail: "\x1b[2Jboom\u202e"}},
			want:     partial + "x.example answered 500 Internal Server Error: [2Jboom.\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, rows := range [][]transit.Departure{nil, {dep(bus, "Cais do Sodré", 3, false)}} {
				b := board(rows...)
				b.Partial, b.Fallbacks, b.Problems = tc.partial, tc.fallbacks, tc.problems
				var out bytes.Buffer
				if err := termout.Text(&out, b, termout.Options{}); err != nil {
					t.Fatal(err)
				}
				if !strings.HasSuffix(out.String(), "\n"+tc.want) {
					t.Errorf("%d rows: output ends %q, want %q", len(rows), out.String(), tc.want)
				}
			}
		})
	}
}

func TestJSONProblems(t *testing.T) {
	b := board(dep(bus, "Cais do Sodré", 3, false))
	b.Partial = true
	b.Problems = []error{
		fmt.Errorf("stop A: %w", forbidden),
		fmt.Errorf("stop B: %w", &transit.PartialError{Err: errors.Join(forbidden, busy, errors.New("timeout"))}),
		moved,
	}
	var out bytes.Buffer
	if err := termout.JSON(&out, b); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Partial  bool             `json:"partial"`
		Problems []map[string]any `json:"problems"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"title": "Forbidden", "status": 403.0, "instance": "https://feeds.example.org/rt/trips", "hint": "check the key and headers the source needs", "retryable": false},
		{"title": "Service Unavailable", "status": 503.0, "instance": "https://other.example.org/rt", "retryable": true},
		{"title": "Not Found", "status": 404.0, "instance": "https://cdn.example.net/rt", "requested": "https://feeds.example.org/rt", "retryable": false},
	}
	if !got.Partial {
		t.Error("partial = false, want true")
	}
	if diff := cmp.Diff(want, got.Problems); diff != "" {
		t.Errorf("problems (-want +got):\n%s", diff)
	}

	out.Reset()
	if err := termout.JSON(&out, board()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "problems") {
		t.Errorf("board without problems: %s", out.String())
	}
}

func TestFallbackNote(t *testing.T) {
	const note = "Stop source unavailable; showing sched:BC.\n"
	b := board(dep(bus, "Cais do Sodré", 3, false))
	var text, js bytes.Buffer
	if err := termout.Text(&text, b, termout.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := termout.JSON(&js, b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text.String(), "Stop source unavailable") || strings.Contains(js.String(), "fallbacks") {
		t.Errorf("board without fallbacks: %q %q", text.String(), js.String())
	}
	b.Fallbacks = []string{"sched:BC"}
	text.Reset()
	js.Reset()
	if err := termout.Text(&text, b, termout.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := termout.JSON(&js, b); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(text.String(), note) {
		t.Errorf("text %q, want it to end with %q", text.String(), note)
	}
	var v struct{ Fallbacks []string }
	if err := json.Unmarshal(js.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"sched:BC"}, v.Fallbacks); diff != "" {
		t.Errorf("json fallbacks (-want +got):\n%s", diff)
	}
}

func TestTable(t *testing.T) {
	var b bytes.Buffer
	termout.Table(&b, [][]string{{"mdb-53", "BART", "realtime"}, {"tld-716", "Metro de Lisboa\a", "schedule"}, {"x", "", ""}})
	want := "mdb-53   BART             realtime\ntld-716  Metro de Lisboa  schedule\nx\n"
	if b.String() != want {
		t.Errorf("got\n%q\nwant\n%q", b.String(), want)
	}
}

func TestTableAlignsByColumn(t *testing.T) {
	names := map[string]int{
		"plain": 5, "Caf\u00e9": 4, "Cafe\u0301": 4, "東京": 4, "서울역": 6, "ＡＢ": 4, "ｶﾅ": 2, "🚇": 2, "⚡": 2, "♿": 2, "🟠": 2, "\u1109\u1165\u110b\u116e\u11af": 4, "ไทย": 3, "กี่": 1, "": 0,
	}
	for name, width := range names {
		var out bytes.Buffer
		termout.Table(&out, [][]string{{name, "x"}, {strings.Repeat("-", 10), "x"}})
		want := name + strings.Repeat(" ", 10-width+2) + "x\n"
		if got, _, _ := strings.Cut(out.String(), "\n"); got+"\n" != want {
			t.Errorf("%q: row %q, want %q", name, got+"\n", want)
		}
	}
}

func TestStopsWithLines(t *testing.T) {
	c, e := transit.Line{ID: "r-c", ShortName: "C"}, transit.Line{ID: "r-e", ShortName: "E"}
	stops := []transit.Stop{{ID: "431", Name: "3rd Ave & Pike St"}, {ID: "433", Name: "3rd Ave & Pike St"}, {ID: "9", Name: "Pike Place"}}
	var b bytes.Buffer
	termout.Stops(&b, stops, true, map[string][]transit.StopLine{
		"431": {{Line: c, Headsigns: []string{"Downtown"}}, {Line: e}},
		"433": {{Line: transit.Line{ID: "27", ShortName: "27"}, Headsigns: []string{"Goleta", "Isla Vista", "UCSB", "Zoo"}}},
		"9":   {{Line: c}, {Line: e}},
	})
	want := "  1  431  3rd Ave & Pike St  C to Downtown; E\n" +
		"  2  433  3rd Ave & Pike St  27 to Goleta or Isla Vista or 2 more\n" +
		"  3  9    Pike Place         C, E\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestStopsWithManyLines(t *testing.T) {
	var many []transit.StopLine
	for i := 1; i <= 10; i++ {
		n := strconv.Itoa(i)
		many = append(many, transit.StopLine{Line: transit.Line{ID: n, ShortName: n}, Headsigns: []string{"X" + n}})
	}
	var b bytes.Buffer
	termout.Stops(&b, []transit.Stop{{ID: "1", Name: "Hub"}}, false, map[string][]transit.StopLine{"1": many})
	want := "1  Hub  1 to X1; 2 to X2; 3 to X3; 4 to X4; 5 to X5; 6 to X6; 7 to X7; 8 to X8 and 2 more lines\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// Some agencies start headsigns with the line's name, as SBMTD's "27 Isla
// Vista, UCSB" does; the name is not said twice.
func TestStopsHeadsignRepeatsLine(t *testing.T) {
	var b bytes.Buffer
	termout.Stops(&b, []transit.Stop{{ID: "16", Name: "Seville"}}, false, map[string][]transit.StopLine{
		"16": {
			{Line: transit.Line{ID: "2", ShortName: "2"}, Headsigns: []string{"27th Street"}},
			{Line: transit.Line{ID: "27", ShortName: "27"}, Headsigns: []string{"27 Isla Vista, UCSB"}},
		},
	})
	want := "16  Seville  2 to 27th Street; 27 to Isla Vista, UCSB\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// Headsigns that differ only by a repeated line name are one destination,
// and stay in order once it is dropped; commas inside headsigns are not
// mistaken for a list.
func TestStopsHeadsignsAfterLineName(t *testing.T) {
	var b bytes.Buffer
	termout.Stops(&b, []transit.Stop{{ID: "15", Name: "Seville"}}, false, map[string][]transit.StopLine{
		"15": {{Line: transit.Line{ID: "27", ShortName: "27"}, Headsigns: []string{"27 Isla Vista", "27 Camino Real Mkt, Isla Vista", "Isla Vista"}}},
	})
	want := "15  Seville  27 to Camino Real Mkt, Isla Vista or Isla Vista\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestLongWaits(t *testing.T) {
	late := dep(one, "Van Cortlandt Park-242 St", 102, false)
	canceled := dep(one, "Van Cortlandt Park-242 St", 120, true)
	canceled.Status = transit.StatusCanceled
	b := board(dep(one, "Van Cortlandt Park-242 St", 59, true), dep(two, "Wakefield-241 St", 60, true), late, canceled, dep(two, "Wakefield-241 St", 24*60, true))
	b.ShowZone = true
	tests := map[string]struct {
		opts termout.Options
		want string
	}{
		"time": {termout.Options{}, `Times Sq-42 St                              22:31 EST
1  Van Cortlandt Park-242 St     59 Thu 00:13* 00:31x
2  Wakefield-241 St           23:31  Thu 22:31
* = schedule only
x = canceled
`},
		"minutes": {termout.Options{MinutesOnly: true}, `Times Sq-42 St                   22:31 EST
1  Van Cortlandt Park-242 St  59 102* 120x
2  Wakefield-241 St           60 1440
* = schedule only
x = canceled
`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := termout.Text(&out, b, tt.opts); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, out.String()); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

// A clock time must not read as a shorter wait than it is.
func TestLongWaitsAcrossClockChanges(t *testing.T) {
	tests := map[string]struct {
		zone, at string
		wait     time.Duration
		want     string
	}{
		"in the repeated hour": {"America/New_York", "2026-11-01T01:30:00-04:00", 75 * time.Minute, "75"},
		"after it":             {"America/New_York", "2026-11-01T01:30:00-04:00", 3 * time.Hour, "03:30"},
		"a day of 23 hours":    {"America/New_York", "2026-03-07T23:00:00-05:00", 23*time.Hour + 30*time.Minute, "Sun 23:30"},
		"a week or more":       {"Asia/Kolkata", "2026-11-25T08:00:00+05:30", 8 * 24 * time.Hour, "Dec 3 08:00"},
		"midnight that is not": {"America/Santiago", "2026-09-05T23:30:00-04:00", 90 * time.Minute, "Sun 02:00"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			loc, err := time.LoadLocation(tt.zone)
			if err != nil {
				t.Fatal(err)
			}
			now, err := time.Parse(time.RFC3339, tt.at)
			if err != nil {
				t.Fatal(err)
			}
			b := board(dep(one, "A", 0, false))
			b.At = now.In(loc)
			b.Departures[0].Scheduled = now.Add(tt.wait)
			var out bytes.Buffer
			if err := termout.Text(&out, b, termout.Options{}); err != nil || !strings.Contains(out.String(), "A  "+tt.want+"*") {
				t.Errorf("err %v, want %s in:\n%s", err, tt.want, out.String())
			}
		})
	}
}

// In Santiago, 2026-09-06 begins at 01:00.
func TestTomorrowWithoutAMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	b := termout.Board{At: time.Date(2026, 9, 5, 0, 30, 0, 0, loc), Next: time.Date(2026, 9, 6, 1, 0, 0, 0, loc)}
	var out bytes.Buffer
	if err := termout.Text(&out, b, termout.Options{}); err != nil || !strings.Contains(out.String(), "next at 01:00 tomorrow") {
		t.Errorf("err %v, text:\n%s", err, out.String())
	}
}

// Departures can come in another zone than the board's.
func TestTimesAreInTheBoardsZone(t *testing.T) {
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatal(err)
	}
	// The night summer time begins: 01:00 becomes 02:00.
	b := board(dep(one, "A", 0, true))
	b.At = time.Date(2026, 3, 28, 23, 50, 0, 0, lisbon)
	d := &b.Departures[0]
	d.Scheduled = b.At.Add(70 * time.Minute).UTC()
	d.Predicted = &d.Scheduled
	var out bytes.Buffer
	if err := termout.Text(&out, b, termout.Options{}); err != nil || !strings.Contains(out.String(), "A  Sun 02:00") {
		t.Errorf("err %v, text:\n%s", err, out.String())
	}
	out.Reset()
	if err := termout.JSON(&out, b); err != nil || strings.Count(out.String(), `"2026-03-29T02:00:00+01:00"`) != 2 {
		t.Errorf("err %v, JSON:\n%s", err, out.String())
	}
	out.Reset()
	if err := termout.JSON(&out, withNext(b, b.At.Add(70*time.Minute).UTC())); err != nil || !strings.Contains(out.String(), `"next": "2026-03-29T02:00:00+01:00"`) {
		t.Errorf("err %v, JSON:\n%s", err, out.String())
	}
	for next, want := range map[time.Time]string{
		b.At.Add(5 * time.Minute).UTC(): "next at 23:55\n",
		b.At.Add(7 * time.Hour).UTC():   "next at 07:50 tomorrow\n",
		b.At.Add(24 * time.Hour).UTC():  "next at 00:50 on Monday\n",
	} {
		out.Reset()
		if err := termout.Text(&out, withNext(termout.Board{At: b.At}, next), termout.Options{}); err != nil || !strings.Contains(out.String(), want) {
			t.Errorf("err %v, want %q in:\n%s", err, want, out.String())
		}
	}
}

func TestNumberedStopsAlignPastNine(t *testing.T) {
	var stops []transit.Stop
	for i := 1; i <= 10; i++ {
		stops = append(stops, transit.Stop{ID: "S" + strconv.Itoa(i), Name: "Hub"})
	}
	var b bytes.Buffer
	termout.Stops(&b, stops, true, nil)
	want := strings.Index(b.String(), "Hub")
	for l := range strings.Lines(b.String()) {
		if got := strings.Index(l, "Hub"); got != want {
			t.Errorf("name at column %d, want %d: %q", got, want, l)
		}
	}
}

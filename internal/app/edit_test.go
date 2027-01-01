package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

const editSrc = `# mine
[clock]
url = "http://clock.local"

# the way to work
[[boards]]
name = "harvard" # beside
system = "mbta"
stop = "place-harsq"  # Harvard
clock = { layout = "rows" }

[[boards]]
name = "both"
system = "mbta"
[[boards.stops]]
stop = "1"
[[boards.stops]]
stop = "2"
`

func editable(t *testing.T, src string) File {
	t.Helper()
	return File{File: decode(t, src), Path: "config.toml", Text: src, Exists: true}
}

// replaced is src with pairs of texts exchanged.
func replaced(t *testing.T, src string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if strings.Count(src, pairs[i]) != 1 {
			t.Fatalf("%q is there %d times", pairs[i], strings.Count(src, pairs[i]))
		}
		src = strings.Replace(src, pairs[i], pairs[i+1], 1)
	}
	return src
}

func TestChangeBoard(t *testing.T) {
	tests := map[string]struct {
		change BoardChange
		want   []string
	}{
		"nothing":    {BoardChange{Name: "harvard"}, nil},
		"one value":  {BoardChange{Name: "harvard", Values: Values{"per_row": 2.0}}, []string{"clock = { layout = \"rows\" }\n", "per_row = 2\nclock = { layout = \"rows\" }\n"}},
		"taken out":  {BoardChange{Name: "harvard", Values: Values{"clock.layout": nil}}, []string{"clock = { layout = \"rows\" }\n", ""}},
		"off clock":  {BoardChange{Name: "harvard", Values: Values{"clock.show": false}}, []string{"{ layout = \"rows\" }", "{ show = false, layout = \"rows\" }"}},
		"a new name": {BoardChange{Name: "harvard", NewName: "work"}, []string{`"harvard" # beside`, `"work" # beside`}},
		"together": {
			BoardChange{Name: "harvard", NewName: "work", Values: Values{"clock.layout": "grid", "lines": []any{"Red"}}},
			[]string{`"harvard" # beside`, `"work" # beside`, `"rows"`, `"grid"`, "# Harvard\n", "# Harvard\nlines = [\"Red\"]\n"},
		},
		"values that need each other": {
			BoardChange{Name: "both", Values: Values{"clock.group": "train", "clock.layout": "rows"}},
			[]string{"name = \"both\"\nsystem = \"mbta\"\n", "name = \"both\"\nsystem = \"mbta\"\nclock = { layout = \"rows\", group = \"train\" }\n"},
		},
		"a listed stop": {
			BoardChange{Name: "both", Stops: map[int]Values{1: {"walk_time": "4m"}}},
			[]string{"stop = \"2\"\n", "stop = \"2\"\nwalk_time = \"4m\"\n"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := ChangeBoard(editable(t, editSrc), tt.change)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(replaced(t, editSrc, tt.want...), got.Text); diff != "" {
				t.Errorf("file (-want +got):\n%s", diff)
			}
			want := tt.change.Name
			if tt.change.NewName != "" {
				want = tt.change.NewName
			}
			if got.Board != want {
				t.Errorf("board %q, want %q", got.Board, want)
			}
		})
	}
}

func TestChangeBoardRefuses(t *testing.T) {
	tests := map[string]struct {
		change BoardChange
		// key is the setting at fault.
		key string
	}{
		"not a value":           {BoardChange{Values: Values{"per_row": "three"}}, "per_row"},
		"one of two":            {BoardChange{Values: Values{"per_row": 2.0, "clock.active_hours": "25-1"}}, "clock.active_hours"},
		"not with the others":   {BoardChange{Values: Values{"clock.layout": "grid", "clock.group": "train"}}, "clock.group"},
		"not with what is set":  {BoardChange{Values: Values{"clock.remove_after": "20s"}}, "clock.remove_after"},
		"no such setting":       {BoardChange{Values: Values{"nothing": "x"}}, "nothing"},
		"a setting of the file": {BoardChange{Values: Values{"clock.quiet_hours": "23:00-06:00"}}, "clock.quiet_hours"},
		"a stop":                {BoardChange{Values: Values{"stop": "x"}}, "stop"},
		"a system":              {BoardChange{Values: Values{"system": "bart"}}, "system"},
		"a fallback":            {BoardChange{Values: Values{"fallback.stop": "x"}}, "fallback.stop"},
		"a taken name":          {BoardChange{NewName: "both"}, "name"},
		"a name with a quote":   {BoardChange{NewName: `a"b`}, "name"},
		"a name of a line":      {BoardChange{NewName: "a\n[clock]"}, "name"},
		"too long a name":       {BoardChange{NewName: strings.Repeat("a", 33)}, "name"},
		"a stop that is not listed": {
			BoardChange{Stops: map[int]Values{0: {"walk_time": "4m"}}}, "stops.0.walk_time",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tt.change.Name = "harvard"
			got, err := ChangeBoard(editable(t, editSrc), tt.change)
			var bad *SettingError
			if !errors.As(err, &bad) || bad.Key != tt.key || bad.Reason == "" || got.Text != "" {
				t.Errorf("got %q, %v; want an error for %s", got.Text, err, tt.key)
			}
		})
	}
	var unknown *UnknownBoardError
	if _, err := ChangeBoard(editable(t, editSrc), BoardChange{Name: "x"}); !errors.As(err, &unknown) {
		t.Errorf("no such board: %v", err)
	}
	// A setting of one stop of several must say which.
	var bad *SettingError
	if _, err := ChangeBoard(editable(t, editSrc), BoardChange{Name: "both", Values: Values{"lines": []any{"1"}}}); !errors.As(err, &bad) {
		t.Errorf("no stop named: %v", err)
	}
	inline := `boards = [{ name = "a", system = "mbta", stop = "1" }]`
	if _, err := ChangeBoard(editable(t, inline), BoardChange{Name: "a", Values: Values{"per_row": 2.0}}); !errors.Is(err, configedit.ErrOneLine) {
		t.Errorf("boards on one line: %v", err)
	}
	if _, err := RemoveBoard(editable(t, inline), "a", false); !errors.Is(err, configedit.ErrOneLine) {
		t.Errorf("removing one of boards on one line: %v", err)
	}
}

func TestChangeSettings(t *testing.T) {
	got, err := ChangeSettings(editable(t, editSrc), Values{"clock.quiet_hours": "23:30-06:30", "clock.url": "http://192.0.2.7"})
	if err != nil {
		t.Fatal(err)
	}
	want := replaced(t, editSrc, "url = \"http://clock.local\"\n", "url = \"http://192.0.2.7\"\nquiet_hours = \"23:30-06:30\"\n")
	if diff := cmp.Diff(want, got.Text); diff != "" {
		t.Errorf("file (-want +got):\n%s", diff)
	}
	if got, err = ChangeSettings(editable(t, ""), Values{"clock.url": "clock.local"}); err != nil || !strings.Contains(got.Text, `"clock.local"`) {
		t.Errorf("the first clock: %q, %v", got.Text, err)
	}
}

// Whoever can open the page can change the clock's address, so nothing secret
// may be sent there.
func TestSecretsCannotBeSentToAnotherClock(t *testing.T) {
	clock := func(more string) string { return "[clock]\nurl = \"http://clock.local\"\n" + more }
	tests := map[string]struct {
		src   string
		key   string
		value any
	}{
		"a password":             {clock(""), "clock.password", "${TRANSITLAND_API_KEY}"},
		"a password by name":     {clock(""), "clock.password", "TRANSITLAND_API_KEY"},
		"a user name":            {clock(""), "clock.username", "${TRANSITLAND_API_KEY}"},
		"no password":            {clock("password = \"${P}\"\n"), "clock.password", nil},
		"an address of a key":    {clock(""), "clock.url", "http://192.0.2.7/${TRANSITLAND_API_KEY}"},
		"a host of a key":        {clock(""), "clock.url", "http://${TRANSITLAND_API_KEY}.example.org"},
		"a login":                {clock(""), "clock.url", "http://a:b@192.0.2.7"},
		"a query":                {clock(""), "clock.url", "http://192.0.2.7/?key=1"},
		"a file":                 {clock(""), "clock.url", "file:///etc/passwd"},
		"beside a user name":     {clock("username = \"me\"\n"), "clock.url", "http://192.0.2.7"},
		"beside a password":      {clock("password = \"${P}\"\n"), "clock.url", "http://192.0.2.7"},
		"instead of a login":     {strings.Replace(clock(""), "//", "//me:x@", 1), "clock.url", "http://192.0.2.7"},
		"instead of a variable":  {strings.Replace(clock(""), "clock.local", "${HOST}", 1), "clock.url", "http://192.0.2.7"},
		"taken out with a login": {clock("username = \"me\"\n"), "clock.url", nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := ChangeSettings(editable(t, tt.src), Values{tt.key: tt.value})
			var bad *SettingError
			if !errors.As(err, &bad) || bad.Key != tt.key || got.Text != "" {
				t.Errorf("got %q, %v; want it refused", got.Text, err)
			}
			if err != nil && strings.Contains(err.Error(), "me:x") {
				t.Errorf("the error tells what is in the file: %v", err)
			}
		})
	}
}

func TestAddBoard(t *testing.T) {
	bart := NewBoard{System: directory.System{ID: "bart"}, Block: directory.Block{Type: "gtfsrt", System: "bart"}, Stop: transit.Stop{ID: "EMBR", Name: "Embarcadero"}}
	with := func(change func(*NewBoard)) NewBoard {
		b := bart
		change(&b)
		return b
	}
	tests := map[string]struct {
		src   string
		board NewBoard
		added string
		name  string
	}{
		"plain":       {editSrc, bart, "\n[[boards]]\nname = \"embarcadero\"\nsystem = \"bart\"\nstop = \"EMBR\"  # Embarcadero\n", "embarcadero"},
		"first":       {"", bart, "[[boards]]\nname = \"embarcadero\"\nsystem = \"bart\"\nstop = \"EMBR\"  # Embarcadero\n", "embarcadero"},
		"its name":    {editSrc, with(func(b *NewBoard) { b.Name = "home" }), "\n[[boards]]\nname = \"home\"\nsystem = \"bart\"\nstop = \"EMBR\"  # Embarcadero\n", "home"},
		"no name yet": {editSrc, with(func(b *NewBoard) { b.Stop.Name = "Both" }), "\n[[boards]]\nname = \"both-2\"\nsystem = \"bart\"\nstop = \"EMBR\"  # Both\n", "both-2"},
		"everything": {
			editSrc, with(func(b *NewBoard) {
				b.Values = Values{"lines": []any{"Yellow", `"x"`}, "clock.layout": "rows", "clock.show": false}
			}),
			"\n[[boards]]\nname = \"embarcadero\"\nsystem = \"bart\"\nstop = \"EMBR\"  # Embarcadero\nlines = [\"Yellow\", \"\\\"x\\\"\"]\nclock = { show = false, layout = \"rows\" }\n", "embarcadero",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := AddBoard(editable(t, tt.src), tt.board)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.src+tt.added, got.Text); diff != "" || got.Board != tt.name {
				t.Errorf("board %q; file (-want +got):\n%s", got.Board, diff)
			}
		})
	}
	for key, b := range map[string]NewBoard{
		"name":         with(func(b *NewBoard) { b.Name = "both" }),
		"clock.layout": with(func(b *NewBoard) { b.Values = Values{"clock.layout": "columns"} }),
		"lines":        with(func(b *NewBoard) { b.Values = Values{"lines": []any{"a\nb"}} }),
	} {
		var bad *SettingError
		if _, err := AddBoard(editable(t, editSrc), b); !errors.As(err, &bad) || bad.Key != key {
			t.Errorf("err = %v, want one for %s", err, key)
		}
	}
}

func TestRemoveBoard(t *testing.T) {
	src := townBlock + demoBoards + townBoard
	got, err := RemoveBoard(editable(t, src), "town", false)
	if err != nil || strings.Contains(got.Text, `name = "town"`) || !strings.Contains(got.Text, "[providers.town]") || !cmp.Equal(got.Unused, []string{"town"}) {
		t.Errorf("err = %v, unused %v, file\n%s", err, got.Unused, got.Text)
	}
	if got, err = RemoveBoard(editable(t, src), "town", true); err != nil || strings.Contains(got.Text, "[providers.town]") {
		t.Errorf("with its section: %v, file\n%s", err, got.Text)
	}
	var unknown *UnknownBoardError
	if _, err = RemoveBoard(editable(t, src), "tram", false); !errors.As(err, &unknown) {
		t.Errorf("no such board: %v", err)
	}
	if got, err = RemoveBoard(editable(t, "# mine\n[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"1\"\n"), "a", false); err != nil {
		t.Errorf("the last board: %q, %v", got.Text, err)
	}
}

func TestLineEndingsStay(t *testing.T) {
	src := strings.ReplaceAll(editSrc, "\n", "\r\n")
	got, err := ChangeBoard(editable(t, src), BoardChange{Name: "harvard", Values: Values{"per_row": 2.0}})
	if err != nil || strings.Count(got.Text, "\n") != strings.Count(got.Text, "\r\n") {
		t.Errorf("err = %v, file %q", err, got.Text)
	}
}

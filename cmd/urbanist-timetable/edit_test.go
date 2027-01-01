package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

const editFileText = `# Mine.
[clock]
url = "http://clock.local"
password = "hunter2"

[[boards]]
name = "harvard"
system = "mbta"
stop = "place-harsq"  # Harvard
lines = ["Red"]

[[boards]]
name = "times-sq"
system = "mta-subway"

[[boards.stops]]
stop = "127N"

[[boards.stops]]
stop = "R16N"
`

// runEdit gives answers to `config edit` on a file holding src.
func runEdit(t *testing.T, src, board, answers string) (file, out string, err error) {
	t.Helper()
	path := tempConfig(t, src)
	read, err := (&app.App{ConfigPath: path}).ReadForChange()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, prompts bytes.Buffer
	e := editor{
		prompter: prompter{in: bufio.NewReader(strings.NewReader(answers)), out: &prompts},
		read:     read,
		src:      src,
		open: func(_ context.Context, _ *config.File, system string) (transit.Provider, []string, error) {
			if system == "cta" {
				return nil, []string{"CTA_API_KEY"}, nil
			}
			return fakeSource{stops: []transit.Stop{{ID: "70061", Name: "Alewife"}, {ID: "EMBR", Name: "Embarcadero"}, {ID: "place-harsq", Name: "Harvard"}}}, nil, nil
		},
	}
	err = e.save(t.Context(), &stdout, board, false)
	out = prompts.String() + stdout.String()
	if strings.Contains(out, "hunter2") {
		t.Errorf("shows a secret:\n%s", out)
	}
	return readFile(t, path), out, err
}

func TestConfigEdit(t *testing.T) {
	change := func(old, changed string) string {
		if !strings.Contains(editFileText, old) {
			t.Fatalf("no %q in the file", old)
		}
		return strings.Replace(editFileText, old, changed, 1)
	}
	tests := map[string]struct {
		board, answers string
		want           string
		says           []string
	}{
		"asks for the board": {
			answers: "9\nharverd\nharvard\nwindow\n60m\n\ny\n",
			want:    change("lines = [\"Red\"]\n", "lines = [\"Red\"]\nwindow = \"60m\"\n"),
			says: []string{
				"  1  harvard", "  2  times-sq", "  3  The whole file, and the clock",
				"Give a number from 1 to 3, or a board's name.",
				`window = "90m" (default)`, "How far ahead to look for departures.", `Now window = "60m"`, `+ window = "60m"`, "Saved ",
			},
		},
		"two changes and one save": {
			board: "harvard", answers: "clock.layout\nROWS\nper_row\n2\n\ny\n",
			want: change("lines = [\"Red\"]\n", "lines = [\"Red\"]\nper_row = 2\nclock = { layout = \"rows\" }\n"),
			says: []string{`+ per_row = 2`, `+ clock = { layout = "rows" }`},
		},
		"a wrong answer is asked again": {
			board: "harvard", answers: "active_hours\n25:00-1\n06:00-20:00\nclock.layout\ncolumns\n\npoll_interval\n5s\n30\n30s\n\ny\n",
			want: change("lines = [\"Red\"]\n", "lines = [\"Red\"]\nclock = { active_hours = \"06:00-20:00\", poll_interval = \"30s\" }\n"),
			says: []string{"25:00", "give one of departure, rows, grid", "at least 15s", "with its unit"},
		},
		"Enter keeps and - takes out": {
			board: "harvard", answers: "lines\n\nlines\n-\n\ny\n", want: change("lines = [\"Red\"]\n", ""),
			says: []string{"Lines in the next 90 minutes: 1, 2.", "Now lines (not set)"},
		},
		"by number, and again": {
			board: "harvard", answers: "99\n?\n1\n\nnothing\ntimezone\n\n\n", want: editFileText, says: []string{"  1  system = \"mbta\"", "Give a number from 1 to", `no setting "nothing"`, "Nothing changed."},
		},
		"lines not there now": {
			board: "harvard", answers: "lines\n1, 7\n\ny\n", want: change(`["Red"]`, `["1", "7"]`), says: []string{"nothing on 7 in the next"},
		},
		"another stop": {
			board: "harvard", answers: "stop\nale\n1\n\ny\n", want: change("\"place-harsq\"  # Harvard", "\"70061\"  # Alewife"), says: []string{"lines still apply"},
		},
		"keeps the stop": {board: "harvard", answers: "stop\n\n\n", want: editFileText},
		"another system": {
			board: "harvard", answers: "system\nmdb-54\nbart\nemb\n1\n\ny\n", want: change("system = \"mbta\"\nstop = \"place-harsq\"  # Harvard", "system = \"bart\"\nstop = \"EMBR\"  # Embarcadero"),
			says: []string{`called "mdb-54"`, "config add"},
		},
		"a system without its key": {
			board: "harvard", answers: "system\ncta\n40380\n\ny\n", want: change("system = \"mbta\"\nstop = \"place-harsq\"  # Harvard", "system = \"cta\"\nstop = \"40380\""),
			says: []string{"cta needs CTA_API_KEY"},
		},
		"a fallback": {
			board: "harvard", answers: "fallback.stop\nmbta\nale\n1\nfallback.lines\nRed\n\ny\n",
			want: change("lines = [\"Red\"]\n", "lines = [\"Red\"]\nfallback = { system = \"mbta\", stop = \"70061\", lines = [\"Red\"] }\n"),
		},
		"half a fallback": {board: "harvard", answers: "fallback.system\nmbta\n\nfallback.lines\nRed\n\n\n", want: editFileText, says: []string{"fallback: system and stop are required"}},
		"one of two stops": {
			board: "times-sq", answers: "3\n2\nmin_lead\n4m\n\ny\n", want: editFileText + "min_lead = \"4m\"\n",
			says: []string{"  1  127N", "  2  R16N", "Stop 2 of 2"},
		},
		"the whole file": {
			answers: "3\nlong_waits\nminutes\npassword\nhunter2\nCLOCK_PASSWORD\nclock.url\nnot a url\nhttp://me:hunter2@c\n\n\ny\n",
			want:    strings.Replace(change("# Mine.\n", "long_waits = \"minutes\"\n\n# Mine.\n"), `"hunter2"`, `"${CLOCK_PASSWORD}"`, 1),
			says:    []string{"name of the variable", `Now clock.password = "${CLOCK_PASSWORD}"`, "Set CLOCK_PASSWORD in the environment"},
		},
		"no at the end":    {board: "harvard", answers: "per_row\n2\n\nn\n", want: editFileText, says: []string{"Nothing was saved."}},
		"the input ends":   {board: "harvard", answers: "per_row\n2\n", want: editFileText},
		"changed and back": {board: "harvard", answers: "per_row\n2\nper_row\n-\n\n", want: editFileText, says: []string{"Nothing changed."}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			file, out, err := runEdit(t, editFileText, tt.board, tt.answers)
			if ended := name == "the input ends"; ended != errors.Is(err, errInputEnded) || !ended && err != nil {
				t.Fatalf("err = %v; output:\n%s", err, out)
			}
			if diff := cmp.Diff(tt.want, file); diff != "" {
				t.Errorf("file (-want +got):\n%s\noutput:\n%s", diff, out)
			}
			for _, s := range tt.says {
				if !strings.Contains(out, s) {
					t.Errorf("output lacks %q:\n%s", s, out)
				}
			}
			if n := strings.Count(out, "Save this to "); n > 1 {
				t.Errorf("asked to save %d times", n)
			}
		})
	}
}

func TestConfigEditKeepsANoteBesideAStop(t *testing.T) {
	src := strings.Replace(editFileText, "# Harvard", "# Back exit!", 1)
	file, out, err := runEdit(t, src, "harvard", "stop\nale\n1\n\ny\n")
	want := strings.Replace(src, "stop = \"place-harsq\"  # Back exit!", "# Back exit!\nstop = \"70061\"  # Alewife", 1)
	if diff := cmp.Diff(want, file); err != nil || diff != "" {
		t.Errorf("err %v, file (-want +got):\n%s\noutput:\n%s", err, diff, out)
	}
}

// The menu's numbers come before boards that are named with one.
func TestConfigEditPicksByNumberFirst(t *testing.T) {
	src := strings.Replace(harvardBoard, "\"harvard\"", "\"2\"", 1) + "\n" + harvardBoard
	file, out, err := runEdit(t, src, "", "2\nper_row\n2\n\ny\n")
	if err != nil || file != src+"per_row = 2\n" {
		t.Errorf("err %v, file:\n%s\noutput:\n%s", err, file, out)
	}
}

func TestConfigEditSaysFirstWhatItCannotChange(t *testing.T) {
	src := "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstops = [{ stop = \"1\" }, { stop = \"2\" }]\n"
	file, out, err := runEdit(t, src, "a", "1\nmin_lead\nper_row\n2\n\ny\n")
	if err != nil || file != src+"per_row = 2\n" || !strings.Contains(out, "Not changed: the file has its boards or stops on one line") {
		t.Errorf("err %v, file:\n%s\noutput:\n%s", err, file, out)
	}
}

func TestConfigEditRenames(t *testing.T) {
	file, out, err := runEdit(t, editFileText, "harvard", "name\ntimes-sq\nmy board\nhome\n\ny\n")
	want := strings.Replace(editFileText, `name = "harvard"`, `name = "home"`, 1)
	if diff := cmp.Diff(want, file); err != nil || diff != "" || !strings.Contains(out, "already exists") || !strings.Contains(out, `Now name = "home"`) {
		t.Errorf("err %v, file (-want +got):\n%s\noutput:\n%s", err, diff, out)
	}
}

func TestConfigEditWithoutAClockLeavesItsSettingsOut(t *testing.T) {
	file, out, err := runEdit(t, harvardBoard, "harvard", "clock.layout\nrows\n\ny\n")
	if err != nil || file != harvardBoard+"clock = { layout = \"rows\" }\n" || strings.Contains(out, "clock.font") {
		t.Errorf("err %v, file:\n%s\noutput:\n%s", err, file, out)
	}
}

func TestConfigEditWithoutBoards(t *testing.T) {
	src := "[providers.town]\nstatic_url = \"https://town.example/gtfs.zip\"\n"
	file, out, err := runEdit(t, src, "", "long_waits\nminutes\n\ny\n")
	if err != nil || file != "long_waits = \"minutes\"\n\n"+src {
		t.Errorf("err %v, file:\n%s", err, file)
	}
	if !strings.Contains(out, "[providers.town] is changed in ") {
		t.Errorf("output:\n%s", out)
	}
}

func TestConfigEditStdout(t *testing.T) {
	path := tempConfig(t, harvardBoard)
	read, err := (&app.App{ConfigPath: path}).ReadForChange()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, prompts bytes.Buffer
	e := editor{prompter: prompter{in: bufio.NewReader(strings.NewReader("per_row\n2\n\n")), out: &prompts}, read: read, src: harvardBoard}
	if err := e.save(t.Context(), &stdout, "harvard", true); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(harvardBoard+"per_row = 2\n", stdout.String()); diff != "" {
		t.Errorf("stdout (-want +got):\n%s", diff)
	}
	if readFile(t, path) != harvardBoard {
		t.Error("the file changed")
	}
}

const harvardBoard = "[[boards]]\nname = \"harvard\"\nsystem = \"mbta\"\nstop = \"place-harsq\"\n"

func TestConfigEditErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		src, want, hint string
		args            []string
	}{
		"without a terminal": {src: harvardBoard, args: []string{"harvard"}, want: "needs a terminal", hint: "--help"},
		"two boards":         {src: harvardBoard, args: []string{"harvard", "b"}, want: "takes one board", hint: "--help"},
		"unknown":            {src: harvardBoard, args: []string{"harverd"}, want: `did you mean "harvard"?`, hint: "--help"},
		"the old format":     {src: "timezone = \"UTC\"\n" + harvardBoard, want: configedit.ErrOldFormat.Error(), hint: "config tidy"},
		"a mistake":          {src: harvardBoard + "per_row = -1\n", want: "per_row must not be negative"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := runConfig(t, tempConfig(t, tt.src), append([]string{"edit"}, tt.args...)...)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(hint(err), tt.hint) {
				t.Errorf("err = %v, hint %q", err, hint(err))
			}
		})
	}
}

func TestConfigEditWithoutAFile(t *testing.T) {
	dir := t.TempDir()
	missing, link := filepath.Join(dir, "config.toml"), filepath.Join(dir, "link.toml")
	if err := os.Symlink(filepath.Join(dir, "gone.toml"), link); err != nil {
		t.Skip(err)
	}
	for _, path := range []string{missing, link} {
		_, _, err := runConfig(t, path, "edit")
		var none *noConfigError
		if !errors.As(err, &none) {
			t.Errorf("%s: err = %v, want no configuration", filepath.Base(path), err)
		}
	}
}

package configedit_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

func tidyFixtures(tb testing.TB) map[string][2]string {
	tb.Helper()
	paths, err := filepath.Glob("testdata/tidy/*.in.toml")
	if err != nil || len(paths) == 0 {
		tb.Fatalf("no fixtures: %v", err)
	}
	out := map[string][2]string{}
	for _, in := range paths {
		var pair [2]string
		for i, p := range []string{in, strings.Replace(in, ".in.", ".out.", 1)} {
			b, err := os.ReadFile(p)
			if err != nil {
				tb.Fatal(err)
			}
			pair[i] = string(b)
		}
		out[strings.TrimSuffix(filepath.Base(in), ".in.toml")] = pair
	}
	return out
}

// checkTidied fails unless out means what in does and is itself tidy.
func checkTidied(t *testing.T, in, out string) {
	t.Helper()
	a, err := config.Decode([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	b, err := config.Decode([]byte(out))
	if err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if err := configedit.SameMeaning(a, b); err != nil {
		t.Errorf("%v:\n%s", err, out)
	}
	if again, err := configedit.Tidy(out); err != nil || again != out {
		t.Errorf("a second run changes it (%v; -first +second):\n%s", err, cmp.Diff(out, again))
	}
}

func TestTidy(t *testing.T) {
	for name, pair := range tidyFixtures(t) {
		t.Run(name, func(t *testing.T) {
			out, err := configedit.Tidy(pair[0])
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(pair[1], out); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
			checkTidied(t, pair[0], out)
			for l := range strings.Lines(pair[0]) {
				if _, comment, ok := strings.Cut(l, "# "); ok && !strings.Contains(out, "# "+comment) {
					t.Errorf("lost comment %q", comment)
				}
			}
		})
	}
}

func TestTidyKeepsLineEndings(t *testing.T) {
	pair := tidyFixtures(t)["comments"]
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	out, err := configedit.Tidy(crlf(pair[0]))
	if diff := cmp.Diff(crlf(pair[1]), out); err != nil || diff != "" {
		t.Errorf("err %v (-want +got):\n%s", err, diff)
	}
	const text = "[[boards]]\r\nname = \"a\"\r\nsystem = \"bart\"\r\nstop = \"EMBR\"\r\n\r\n[boards.clock]\r\nempty_text = \"\"\"a\r\nb\"\"\"\r\n"
	if _, err := configedit.Tidy(text); err != nil {
		t.Errorf("several lines of text: %v", err)
	}
	out, err = configedit.Tidy(strings.TrimSuffix(pair[0], "\n"))
	if diff := cmp.Diff(pair[1], out); err != nil || diff != "" {
		t.Errorf("without a final newline: err %v (-want +got):\n%s", err, diff)
	}
}

func TestTidyUnusualFiles(t *testing.T) {
	tests := map[string]struct{ in, want string }{
		"empty":         {"", ""},
		"comments only": {"# nothing yet\n", "# nothing yet\n"},
		"stops in one list": {
			"[providers.b]\nsystem = \"bart\"\n[[boards]]\nname = \"a\"\nstops = [{ system = \"b\", stop = \"EMBR\", fallback = { system = \"b\", stop = \"MONT\" } }]\n",
			"[[boards]]\nname = \"a\"\nstops = [{ system = \"bart\", stop = \"EMBR\", fallback = { system = \"bart\", stop = \"MONT\" } }]\n",
		},
		"dotted clock settings": {
			"[[boards]]\nname = \"a\"\nsystem = \"bart\"\nstop = \"EMBR\"\nclock.active_hours = \"07:00-09:00\"\nclock.layout = \"rows\"\nclock.labels.\"A b\" = \"A\"\n",
			"[[boards]]\nname = \"a\"\nsystem = \"bart\"\nstop = \"EMBR\"\n\n[boards.clock]\nactive_hours = \"07:00-09:00\"\nlayout = \"rows\"\nlabels.\"A b\" = \"A\"\n",
		},
		"a section header in a string": {
			"[[boards]]\nname = \"a\"\nsystem = \"bart\"\nstop = \"EMBR\"\n[boards.clock]\nempty_text = \"\"\"\n[providers.bart]\n# no comment\"\"\"\n",
			"[[boards]]\nname = \"a\"\nsystem = \"bart\"\nstop = \"EMBR\"\n\n[boards.clock]\nempty_text = \"\"\"\n[providers.bart]\n# no comment\"\"\"\n",
		},
		"keys in capitals": {
			"[Providers.Bart]\nsystem = \"bart\"\n[Clock]\nTimezone = \"UTC\"\n[[Boards]]\nName = \"a\"\n[[Boards.Stops]]\nSystem = \"Bart\"\nstop = \"EMBR\"\n",
			"[Clock]\nTimezone = \"UTC\"\n\n[[Boards]]\nName = \"a\"\nSystem = \"bart\"\nstop = \"EMBR\"\n",
		},
		"a system on the board and the stop": {
			"[[boards]]\nname = \"a\"\nsystem = \"bart\"\n\n[[boards.stops]]\nsystem = \"mbta\"\nstop = \"x\"\n",
			"[[boards]]\nname = \"a\"\nsystem = \"bart\"\n\n[[boards.stops]]\nsystem = \"mbta\"\nstop = \"x\"\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, err := configedit.Tidy(tt.in)
			if diff := cmp.Diff(tt.want, out); err != nil || diff != "" {
				t.Fatalf("err %v (-want +got):\n%s", err, diff)
			}
			checkTidied(t, tt.in, out)
		})
	}
}

func TestTidyRefuses(t *testing.T) {
	tests := map[string]struct{ in, want string }{
		"a broken file":      {"long_waits = \n", "config: "},
		"an unknown key":     {"brightness = 1\n", "brightness"},
		"an invalid setting": {"[clock]\ntimezone = \"Mars/Olympus\"\n", "clock.timezone"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, err := configedit.Tidy(tt.in)
			if err == nil || !strings.Contains(err.Error(), tt.want) || out != "" {
				t.Errorf("out %q, err = %v, want %q", out, err, tt.want)
			}
		})
	}
}

func FuzzTidy(f *testing.F) {
	for _, pair := range tidyFixtures(f) {
		f.Add(pair[0])
		f.Add(pair[1])
	}
	b, err := os.ReadFile("../../config.example.toml")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(string(b))
	f.Fuzz(func(t *testing.T, in string) {
		out, err := configedit.Tidy(in)
		if err != nil {
			return // it refused, so nothing is damaged
		}
		checkTidied(t, in, out)
	})
}

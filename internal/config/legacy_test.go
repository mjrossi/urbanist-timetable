package config_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/mjrossi/urbanist-timetable/internal/config"
)

func TestOldFormatMeansTheSame(t *testing.T) {
	load := func(name string, old bool) *config.Config {
		t.Helper()
		f, err := config.Read(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if f.Old() != old {
			t.Errorf("%s: Old() = %v", name, f.Old())
		}
		c, err := f.Config(noEnv)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	was, now := load("old.toml", true), load("new.toml", false)
	if diff := cmp.Diff(now, was, cmpopts.IgnoreUnexported(config.Config{}, config.Board{})); diff != "" {
		t.Errorf("(-new +old):\n%s", diff)
	}
	for i := range now.Boards {
		if a, b := was.Boards[i].Location(), now.Boards[i].Location(); a.String() != b.String() || a == time.Local {
			t.Errorf("board %d: zone %s, want %s", i, a, b)
		}
	}
}

func TestOldFormatMistakes(t *testing.T) {
	const board = "[[boards]]\nname = \"a\"\n"
	tests := map[string]struct{ src, want string }{
		"timezone twice":      {"timezone = \"UTC\"\n[clock]\ntimezone = \"UTC\"\n", "config: timezone: set it only in [clock]"},
		"quiet hours twice":   {"quiet_hours = \"23:00-06:00\"\n[clock]\nquiet_hours = \"23:00-06:00\"\n", "config: quiet_hours: set it only in [clock]"},
		"active hours twice":  {board + "active_hours = \"07:00-09:00\"\nclock = { active_hours = \"07:00-09:00\" }\n", "config: boards[0] (a): active_hours: set it only in the board's clock"},
		"provider and system": {board + "[[boards.stops]]\nprovider = \"demo\"\nsystem = \"demo\"\nstop = \"x\"\n", "config: boards[0] (a): stops[0]: set only system"},
		"fallback with both":  {board + "[[boards.stops]]\nprovider = \"demo\"\nstop = \"x\"\nfallback = { provider = \"demo\", system = \"demo\", stop = \"y\" }\n", "config: boards[0] (a): stops[0]: fallback: set only system"},
		"a wrong type":        {board + "active_hours = 6\n", "config: line 3: boards.active_hours: give hours in quotes"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f, err := config.Decode([]byte(tt.src))
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
			if f.Old() {
				t.Error("a file with a mistake is not to be converted")
			}
		})
	}

	// Only the typo is a mistake, not the old keys around it.
	f, err := config.Decode([]byte("timezone = \"UTC\"\n" + board + "actve_hours = \"07:00-09:00\"\nmax_stale = \"5m\"\n"))
	if err == nil || strings.Count(err.Error(), "unknown setting") != 1 || !strings.Contains(err.Error(), "actve_hours") {
		t.Errorf("err = %v, want actve_hours alone", err)
	}
	if diff := cmp.Diff([]string{"a"}, f.BoardNames()); diff != "" {
		t.Errorf("boards beside a typo (-want +got):\n%s", diff)
	}
}

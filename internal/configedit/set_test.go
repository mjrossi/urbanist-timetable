package configedit_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

const harvard = "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"place-harsq\"  # Harvard\n"

const manyLines = "clock = {\n  layout = \"rows\", # keep me\n  # About the font.\n  font = \"big\", # big one\n  max_rows = 1 # one\n}\n"

func TestSet(t *testing.T) {
	const two = "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\n\n[[boards.stops]]\nstop = \"1\"\n\n[[boards.stops]]\nstop = \"2\"\n\n" + "[[boards]]\nname = \"b\"\nsystem = \"bart\"\nstop = \"EMBR\"\n"
	board := func(key, value string) configedit.Change {
		return configedit.Change{Board: 0, Stop: -1, Key: key, Value: value}
	}
	file := func(key, value string) configedit.Change {
		return configedit.Change{Board: -1, Stop: -1, Key: key, Value: value}
	}
	stop := func(i int, key, value string) configedit.Change {
		return configedit.Change{Board: 0, Stop: i, Key: key, Value: value}
	}
	tests := map[string]struct {
		src     string
		changes []configedit.Change
		want    string
	}{
		"new on the board":   {harvard, []configedit.Change{board("window", `"60m"`)}, harvard + "window = \"60m\"\n"},
		"in order":           {harvard + "window = \"60m\"\n", []configedit.Change{board("lines", `["Red"]`)}, harvard + "lines = [\"Red\"]\nwindow = \"60m\"\n"},
		"replaced":           {harvard + "# Mine.\nWindow = \"60m\" # long\n", []configedit.Change{board("window", `"2h"`)}, harvard + "# Mine.\nWindow = \"2h\" # long\n"},
		"unset":              {harvard + "# Mine.\nwindow = \"60m\" # long\nper_row = 2\n", []configedit.Change{board("window", "")}, harvard + "per_row = 2\n"},
		"unset what is not":  {harvard, []configedit.Change{board("window", "")}, harvard},
		"unset between gaps": {harvard + "\nwindow = \"60m\"\n\nper_row = 2\n", []configedit.Change{board("window", "")}, harvard + "\nper_row = 2\n"},
		"a list on many lines": {
			harvard + "lines = [\n  \"Red\", # one\n]\nper_row = 2\n", []configedit.Change{board("lines", `["Blue"]`)}, harvard + "lines = [\"Blue\"]\nper_row = 2\n",
		},
		"no final newline": {strings.TrimSuffix(harvard, "\n"), []configedit.Change{board("per_row", "2")}, harvard + "per_row = 2"},
		"indented":         {"  [[boards]]\n  name = \"a\"\n  system = \"mbta\"\n  stop = \"1\"\n", []configedit.Change{board("per_row", "2")}, "  [[boards]]\n  name = \"a\"\n  system = \"mbta\"\n  stop = \"1\"\n  per_row = 2\n"},

		"no clock yet":  {harvard, []configedit.Change{board("clock.layout", `"rows"`)}, harvard + "clock = { layout = \"rows\" }\n"},
		"a short clock": {harvard + "clock = { layout = \"rows\" } # c\n", []configedit.Change{board("clock.active_hours", `"06:00-20:00"`)}, harvard + "clock = { active_hours = \"06:00-20:00\", layout = \"rows\" } # c\n"},
		"in a short clock": {
			harvard + "clock = { layout = \"rows\" }\n", []configedit.Change{board("clock.layout", `"grid"`)}, harvard + "clock = { layout = \"grid\" }\n",
		},
		"a clock too long for its line": {
			harvard + "# c\nclock = { active_hours = \"06:00-20:00\", layout = \"rows\" } # d\nper_row = 2\n\n[providers.bart]\napi_key = \"${K}\"\n",
			[]configedit.Change{board("clock.max_rows", "2")},
			harvard + "per_row = 2\n\n[boards.clock]\n# c\n# d\nactive_hours = \"06:00-20:00\"\nlayout = \"rows\"\nmax_rows = 2\n\n[providers.bart]\napi_key = \"${K}\"\n",
		},
		"a clock section": {
			harvard + "\n[boards.clock]\nlayout = \"rows\"\n\n[providers.bart]\napi_key = \"${K}\"\n",
			[]configedit.Change{board("clock.font", `"big"`)},
			harvard + "\n[boards.clock]\nlayout = \"rows\"\nfont = \"big\"\n\n[providers.bart]\napi_key = \"${K}\"\n",
		},
		"a dotted clock": {harvard + "clock.layout = \"rows\"\n", []configedit.Change{board("clock.font", `"big"`)}, harvard + "clock.layout = \"rows\"\nclock.font = \"big\"\n"},
		"only labels": {
			harvard + "\n[boards.clock.labels]\n\"Alewife\" = \"Ale\"\n",
			[]configedit.Change{board("clock.layout", `"rows"`)},
			harvard + "\n[boards.clock]\nlayout = \"rows\"\n\n[boards.clock.labels]\n\"Alewife\" = \"Ale\"\n",
		},
		"new labels": {
			harvard + "\n[boards.clock]\nlayout = \"rows\"\n\n[boards.clock.labels]\n\"Alewife\" = \"Ale\"\n",
			[]configedit.Change{board("clock.labels", `{ Alewife = "A" }`)},
			harvard + "\n[boards.clock]\nlayout = \"rows\"\nlabels = { Alewife = \"A\" }\n",
		},
		"no labels":                {harvard + "\n[boards.clock.labels]\n\"Alewife\" = \"Ale\"\n", []configedit.Change{board("clock.labels", "")}, harvard},
		"out of a short clock":     {harvard + "clock = { layout = \"rows\", font = \"big\" }\n", []configedit.Change{board("clock.layout", "")}, harvard + "clock = { font = \"big\" }\n"},
		"the last of a clock":      {harvard + "clock = { layout = \"rows\" }\n", []configedit.Change{board("clock.layout", "")}, harvard},
		"the last of a section":    {harvard + "\n[boards.clock]\nlayout = \"rows\"\n", []configedit.Change{board("clock.layout", "")}, harvard},
		"the last beside comments": {harvard + "\n[boards.clock]\n# font = \"big\"\n\nlayout = \"rows\"\n", []configedit.Change{board("clock.layout", "")}, harvard + "\n[boards.clock]\n# font = \"big\"\n"},

		"another stop":            {harvard, []configedit.Change{{Stop: -1, Key: "stop", Value: `"70067"`, Comment: "Harvard, to Ashmont", Was: "Harvard"}}, strings.Replace(harvard, "\"place-harsq\"  # Harvard", "\"70067\"  # Harvard, to Ashmont", 1)},
		"a stop without its name": {harvard, []configedit.Change{{Stop: -1, Key: "stop", Value: `"70067"`, Was: "Harvard"}}, strings.Replace(harvard, "\"place-harsq\"  # Harvard", `"70067"`, 1)},
		"a stop with a note": {
			strings.Replace(harvard, "# Harvard", "# Back exit!", 1),
			[]configedit.Change{{Stop: -1, Key: "stop", Value: `"70067"`, Comment: "Alewife", Was: "Harvard"}},
			strings.Replace(harvard, "stop = \"place-harsq\"  # Harvard", "# Back exit!\nstop = \"70067\"  # Alewife", 1),
		},
		"the same stop": {harvard, []configedit.Change{board("stop", `"place-harsq"`)}, harvard},

		"another fallback stop": {
			harvard + "\n[boards.fallback]\nsystem = \"mbta\"\nstop = \"2\" # Park\n",
			[]configedit.Change{{Stop: -1, Key: "fallback.stop", Value: `"70061"`, Comment: "Alewife", Was: "Park"}},
			harvard + "\n[boards.fallback]\nsystem = \"mbta\"\nstop = \"70061\"  # Alewife\n",
		},
		"out of a clock on many lines": {
			harvard + manyLines, []configedit.Change{board("clock.font", "")}, harvard + "clock = {\n  layout = \"rows\", # keep me\n  max_rows = 1 # one\n}\n",
		},
		"the last of many lines": {
			harvard + manyLines, []configedit.Change{board("clock.max_rows", "")}, harvard + "clock = {\n  layout = \"rows\", # keep me\n  # About the font.\n  font = \"big\", # big one\n}\n",
		},
		"into a clock on many lines": {
			harvard + manyLines, []configedit.Change{board("clock.overflow", `"clip"`)}, harvard + "clock = {\n  layout = \"rows\", # keep me\n  # About the font.\n  font = \"big\", # big one\n  max_rows = 1, # one\n  overflow = \"clip\",\n}\n",
		},
		"out of a clock with a comment inside": {
			harvard + "clock = { layout = \"rows\", font = \"big\", # both\n}\n", []configedit.Change{board("clock.font", "")}, harvard + "\n[boards.clock]\n# both\nlayout = \"rows\"\n",
		},

		"a fallback":          {harvard, []configedit.Change{board("fallback.system", `"mbta"`), board("fallback.stop", `"70067"`)}, harvard + "fallback = { system = \"mbta\", stop = \"70067\" }\n"},
		"no fallback":         {harvard + "fallback = { system = \"mbta\", stop = \"70067\" }\n", []configedit.Change{board("fallback", "")}, harvard},
		"no fallback section": {harvard + "\n[boards.fallback]\n# mine\nsystem = \"mbta\"\nstop = \"70067\"\n", []configedit.Change{board("fallback", "")}, harvard},

		"the second stop":       {two, []configedit.Change{stop(1, "min_lead", `"4m"`)}, strings.Replace(two, "stop = \"2\"\n", "stop = \"2\"\nmin_lead = \"4m\"\n", 1)},
		"the first stop":        {two, []configedit.Change{stop(0, "fallback.system", `"mbta"`), stop(0, "fallback.stop", `"3"`)}, strings.Replace(two, "stop = \"1\"\n", "stop = \"1\"\nfallback = { system = \"mbta\", stop = \"3\" }\n", 1)},
		"a board beside stops":  {two, []configedit.Change{board("window", `"60m"`)}, strings.Replace(two, "system = \"mbta\"\n", "system = \"mbta\"\nwindow = \"60m\"\n", 1)},
		"the clock beside them": {two, []configedit.Change{board("clock.layout", `"rows"`)}, strings.Replace(two, "system = \"mbta\"\n", "system = \"mbta\"\nclock = { layout = \"rows\" }\n", 1)},
		"the second board":      {two, []configedit.Change{{Board: 1, Stop: -1, Key: "per_row", Value: "2"}}, two + "per_row = 2\n"},

		"the first for the file": {"# Mine.\n\n" + harvard, []configedit.Change{file("long_waits", `"minutes"`)}, "# Mine.\n\nlong_waits = \"minutes\"\n\n" + harvard},
		"another for the file":   {"# Mine.\nshow_timezone = true\n\n" + harvard, []configedit.Change{file("long_waits", `"minutes"`)}, "# Mine.\nshow_timezone = true\nlong_waits = \"minutes\"\n\n" + harvard},
		"for a file of comments": {"# Mine.\n", []configedit.Change{file("long_waits", `"minutes"`)}, "# Mine.\n\nlong_waits = \"minutes\"\n"},
		"no [clock] yet":         {"show_timezone = true\n\n" + harvard, []configedit.Change{file("clock.url", `"http://c"`)}, "show_timezone = true\n\n[clock]\nurl = \"http://c\"\n\n" + harvard},
		"in [clock]":             {harvard + "\n[clock]\nurl = \"http://c\"\nquiet_hours = \"23:00-06:00\"\n", []configedit.Change{file("clock.timezone", `"UTC"`)}, harvard + "\n[clock]\nurl = \"http://c\"\ntimezone = \"UTC\"\nquiet_hours = \"23:00-06:00\"\n"},
		"a clock on one line":    {"clock = { url = \"http://c\" }\n\n" + harvard, []configedit.Change{file("clock.timezone", `"UTC"`)}, "clock = { url = \"http://c\", timezone = \"UTC\" }\n\n" + harvard},
		"a password's variable":  {"[clock]\nurl = \"http://c\"\n", []configedit.Change{file("clock.password", `"${CLOCK_PASSWORD}"`)}, "[clock]\nurl = \"http://c\"\npassword = \"${CLOCK_PASSWORD}\"\n"},
	}
	for name, tt := range tests {
		for _, eol := range []string{"\n", "\r\n"} {
			t.Run(name, func(t *testing.T) {
				got, err := configedit.Set(strings.ReplaceAll(tt.src, "\n", eol), tt.changes...)
				if err != nil {
					t.Fatal(err)
				}
				if diff := cmp.Diff(strings.ReplaceAll(tt.want, "\n", eol), got); diff != "" {
					t.Errorf("file (-want +got):\n%s", diff)
				}
			})
		}
	}
}

// samples has a value for every setting.
var samples = map[string]string{
	"long_waits": `"minutes"`, "show_timezone": "true",
	"clock.url": `"http://other"`, "clock.username": `"me"`, "clock.password": `"${P}"`, "clock.timezone": `"Europe/Lisbon"`, "clock.quiet_hours": `"23:30-06:30"`,
	"system": `"bart"`, "stop": `"EMBR"`, "lines": `["Red", "Blue"]`, "headsigns": `["Alewife"]`, "directions": `["North"]`, "min_lead": `"4m"`, "keep_canceled": "true",
	"fallback.system": `"bart"`, "fallback.stop": `"MONT"`, "fallback.lines": `["1"]`, "fallback.headsigns": `["x"]`, "fallback.directions": `["y"]`,
	"window": `"60m"`, "per_row": "2", "clock.active_hours": `"06:30-23:30"`, "clock.show": "false", "clock.layout": `"rows"`, "clock.group": `"direction"`, "clock.max_rows": "1",
	"clock.labels": `{ "Santa Apolónia" = "Sta Apolónia" }`, "clock.overflow": `"clip"`, "clock.next_text": `"Soon"`, "clock.empty_text": `"None"`,
	"clock.font": `"big"`, "clock.name_font": `"big"`, "clock.duration": `"10s"`, "clock.poll_interval": `"30s"`, "clock.max_stale": `"5m"`, "clock.lifetime": `"5m"`,
}

// Every setting can be set and taken out again, however the file around it is
// written, and nothing else changes.
func TestSetEverySetting(t *testing.T) {
	const listed = "\n[[boards.stops]]\nstop = \"1\"\n\n[[boards.stops]]\nsystem = \"mbta\"\nstop = \"2\"\n"
	clocks := map[string]string{"none": "", "one line": "clock = { font = \"small\" }\n", "dotted": "clock.font = \"small\"\n", "many lines": "clock = {\n  # d\n  font = \"small\", # c\n}\n", "section": "\n[boards.clock] # c\n# d\nfont = \"small\"\n"}
	fallbacks := map[string]string{
		"one line": "fallback = { system = \"mbta\", stop = \"3\" }\n", "dotted": "fallback.system = \"mbta\"\nfallback.stop = \"3\"\n", "section": "\n[boards.fallback]\nsystem = \"mbta\"\nstop = \"3\"\n",
	}
	srcs := map[string]string{}
	for c, clock := range clocks {
		srcs["two stops, clock "+c] = "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\n" + clock + listed
		for f, fallback := range fallbacks {
			if f != "section" || c == "none" || c == "section" {
				srcs["fallback "+f+", clock "+c] = harvard + fallback + clock
			}
		}
	}
	for name, src := range srcs {
		t.Run(name, func(t *testing.T) {
			file, err := config.Decode([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range config.Settings() {
				c := configedit.Change{Board: 0, Stop: -1, Key: s.Key, Value: samples[s.Key]}
				switch {
				case c.Value == "":
					t.Errorf("no sample for %s", s.Key)
				case s.Scope == config.ScopeFile:
					c.Board = -1
				case s.Scope == config.ScopeStop && len(file.Boards()[0].Stops) > 0:
					if strings.HasPrefix(s.Key, "fallback.") {
						continue
					}
					c.Stop = 1
				}
				out, err := configedit.Set(src, c)
				if err != nil {
					t.Errorf("%s: %v", s.Key, err)
					continue
				}
				for _, comment := range []string{"# Harvard", "# c", "# d"} {
					if strings.Contains(src, comment) && !strings.Contains(out, comment) && s.Key != "stop" {
						t.Errorf("%s: lost %q in\n%s", s.Key, comment, out)
					}
				}
				changed, err := config.Decode([]byte(out))
				if err != nil {
					t.Fatal(err)
				}
				if got, _ := changed.Value(c.Board, c.Stop, c.Key); got != c.Value {
					t.Errorf("%s = %s, want %s in\n%s", c.Key, got, c.Value, out)
				}
				old, _ := file.Value(c.Board, c.Stop, c.Key)
				c.Value = old
				back, err := configedit.Set(out, c)
				if err != nil {
					t.Errorf("%s back: %v", s.Key, err)
					continue
				}
				again, err := config.Decode([]byte(back))
				if err != nil {
					t.Fatal(err)
				}
				if err := configedit.SameMeaning(file, again); err != nil {
					t.Errorf("%s back: %v in\n%s", s.Key, err, back)
				}
			}
		})
	}
}

func TestSetErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		src, key, value, want string
		board, stop           int
	}{
		"too often":              {src: harvard, stop: -1, key: "clock.poll_interval", value: `"5s"`, want: "clock.poll_interval must be at least 15s"},
		"no duration":            {src: harvard, stop: -1, key: "window", value: `"soon"`, want: "window"},
		"no stop":                {src: harvard, stop: -1, key: "stop", want: "stop is required"},
		"half a fallback":        {src: harvard, stop: -1, key: "fallback.system", value: `"bart"`, want: "fallback: stop is required"},
		"another setting inside": {src: harvard, stop: -1, key: "window", value: "\"60m\"\nper_row = 2", want: "per_row"},
		"no such setting":        {src: harvard, stop: -1, key: "name", value: `"b"`, want: "name"},
		"stops on one line": {
			src: "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstops = [{ stop = \"1\" }, { stop = \"2\" }]\n", stop: 1, key: "min_lead", value: `"4m"`, want: "[[boards.stops]]",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := configedit.Set(tt.src, configedit.Change{Board: tt.board, Stop: tt.stop, Key: tt.key, Value: tt.value})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
	if _, err := configedit.Set("timezone = \"UTC\"\n"+harvard, configedit.Change{Stop: -1, Key: "window", Value: `"60m"`}); !errors.Is(err, configedit.ErrOldFormat) {
		t.Errorf("old format: err = %v", err)
	}
	for _, secret := range [][2]string{{"clock.password", `"hunter2"`}, {"clock.url", `"http://me:hunter2@c"`}, {"clock.url", `"me:hunter2@c/x"`}, {"clock.url", `"me:hunter\u0032@c"`}} {
		_, err := configedit.Set(harvard, configedit.Change{Board: -1, Stop: -1, Key: secret[0], Value: secret[1]})
		if !errors.Is(err, configedit.ErrSecret) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: err = %v", secret, err)
		}
	}
}

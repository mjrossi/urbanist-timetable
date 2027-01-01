package configedit_test

import (
	"strings"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

func TestSameMeaning(t *testing.T) {
	const (
		metro     = "[providers.metro]\nsystem = \"metro-lisboa\"\nclient_id = \"${METRO_LISBOA_CLIENT_ID}\"\nclient_secret = \"${METRO_LISBOA_CLIENT_SECRET}\"\n"
		town      = "[providers.town]\nstatic_url = \"https://town.example/gtfs.zip\"\n"
		spare     = "[providers.spare]\nstatic_url = \"https://spare.example/gtfs.zip\"\n"
		metroStop = "[[boards]]\nname = \"m\"\nsystem = \"metro-lisboa\"\nstop = \"BC\"\n"
		townStop  = "[[boards]]\nname = \"t\"\nsystem = \"town\"\nstop = \"1\"\nlines = [\"7\"]\n"
		tflStop   = "[[boards]]\nname = \"l\"\nsystem = \"tfl\"\nstop = \"940GZZLUOXC\"\n"
	)
	tests := map[string]struct{ a, b, want string }{
		"itself":                       {metro + town + metroStop + townStop, metro + town + metroStop + townStop, ""},
		"a section for the usual":      {metro + metroStop, metroStop, ""},
		"named by section":             {metro + strings.Replace(metroStop, "metro-lisboa", "metro", 1), metroStop, ""},
		"an optional key left out":     {"[providers.tfl]\n" + tflStop, tflStop, ""},
		"sections in another order":    {town + spare + townStop, spare + town + townStop, ""},
		"another variable":             {strings.Replace(metro, "METRO_LISBOA_CLIENT_ID", "MINE", 1) + metroStop, metroStop, `board "m": stops.system differs`},
		"another stop":                 {town + townStop, town + strings.Replace(townStop, `"1"`, `"2"`, 1), `board "t": stops.stop differs`},
		"a line filter lost":           {town + townStop, town + strings.Replace(townStop, "lines = [\"7\"]\n", "", 1), `board "t": stops.lines differs`},
		"a fallback lost":              {town + townStop + "fallback = { system = \"bart\", stop = \"EMBR\" }\n", town + townStop, `board "t": stops.fallback differs`},
		"another fallback":             {town + townStop + "fallback = { system = \"bart\", stop = \"EMBR\" }\n", town + townStop + "fallback = { system = \"mbta\", stop = \"EMBR\" }\n", `board "t": stops.fallback.system differs`},
		"boards in another order":      {town + metroStop + townStop, town + townStop + metroStop, `board "m": name`},
		"a board lost":                 {town + metroStop + townStop, town + metroStop, "number of boards"},
		"a clock setting":              {town + townStop + "clock = { layout = \"rows\" }\n", town + townStop + "clock = { layout = \"grid\" }\n", `board "t": clock.layout`},
		"quiet hours":                  {"[clock]\nquiet_hours = \"23:00-06:00\"\n", "[clock]\nquiet_hours = \"22:00-06:00\"\n", "clock.quiet_hours"},
		"a file's setting":             {"long_waits = \"minutes\"\n", "", "long_waits"},
		"a setting that does nothing":  {"show_timezone = true\n", "", ""},
		"another feed":                 {town + townStop, strings.Replace(town, "gtfs.zip", "new.zip", 1) + townStop, `board "t": stops.system differs`},
		"an unused section lost":       {spare + town + townStop, town + townStop, `section "spare"`},
		"an unused section gained":     {town + townStop, spare + town + townStop, `section "spare"`},
		"an unused section, changed":   {spare, strings.Replace(spare, "gtfs.zip", "new.zip", 1), `section "spare"`},
		"an unused, redundant section": {metro + town + townStop, town + townStop, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var files [2]*config.File
			for i, src := range []string{tt.a, tt.b} {
				f, err := config.Decode([]byte(src))
				if err != nil {
					t.Fatal(err)
				}
				files[i] = f
			}
			err := configedit.SameMeaning(files[0], files[1])
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

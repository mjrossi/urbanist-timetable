package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func TestDocumentTakesTheFirstSystems(t *testing.T) {
	a := &App{Dir: &directory.Directory{}}
	text := configedit.Header
	for _, id := range []string{"mta-subway", "mta-bus-manhattan", "mta-bus-bronx", "mta-bus-brooklyn", "mta-bus-queens", "mta-bus-staten-island", "mta-bus-company", "mbta", "bart", "cta"} {
		sys, b, err := a.ResolveSystem(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		e, err := AddBoard(File{File: decode(t, text), Text: text}, NewBoard{System: sys, Block: b, Name: id, Stop: transit.Stop{ID: "1", Name: "One"}})
		if err != nil {
			t.Fatal(err)
		}
		if text = e.Text; CheckDocument(text) != nil {
			t.Errorf("with %s: %v", id, CheckDocument(text))
		}
	}
}

func TestCheckDocument(t *testing.T) {
	board := "[[boards]]\nname = \"b\"\nsystem = \"bart\"\nstop = \"1\"\n"
	many := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(strings.Replace(board, `"b"`, fmt.Sprintf(`"b%d"`, i), 1))
		}
		return b.String()
	}
	for name, tt := range map[string]struct{ text, key string }{
		"nothing":          {"", ""},
		"settings":         {"long_waits = \"time\"\nshow_timezone = true\n" + board + "window = \"2h\"\nper_row = 2\nlines = [\"A\"]\ndestinations = [\"Town\"]\nwalk_time = \"5m\"\n", ""},
		"several stops":    {"[[boards]]\nname = \"b\"\n[[boards.stops]]\nsystem = \"bart\"\nstop = \"1\"\ndirections = [\"0\"]\n[[boards.stops]]\nsystem = \"cta\"\nstop = \"2\"\n", ""},
		"not offered":      {strings.Replace(board, "bart", "tfl", 1), ""},
		"most boards":      {many(MaxBoards), ""},
		"section":          {"[providers.bart]\nstatic_url = \"https://example.org/x.zip\"\n" + board, "providers"},
		"empty section":    {"[providers.bart]\n" + board, "providers"},
		"no sections":      {"[providers]\n" + board, "providers"},
		"inline sections":  {"providers = {bart = {static_url = \"https://example.org/x.zip\"}}\n" + board, "providers"},
		"other case":       {"[Providers.bart]\nstatic_url = \"https://example.org/x.zip\"\n" + board, "providers"},
		"clock, case":      {board + "Clock.layout = \"rows\"\n", "clock"},
		"fallback, case":   {board + "FallBack = {system = \"cta\", stop = \"2\"}\n", "fallback"},
		"boards, case":     {strings.ReplaceAll(many(MaxBoards+1), "[[boards]]", "[[BOARDS]]"), "boards"},
		"clock":            {"[clock]\nurl = \"http://192.0.2.7\"\n" + board, "clock"},
		"clock's zone":     {"clock.timezone = \"Europe/Paris\"\n" + board, "clock"},
		"empty clock":      {"[clock]\n" + board, "clock"},
		"board on a clock": {board + "clock.layout = \"rows\"\n", "clock"},
		"board off it":     {board + "[boards.clock]\nshow = false\n", "clock"},
		"fallback":         {board + "fallback = {system = \"cta\", stop = \"2\"}\n", "fallback"},
		"stop's fallback":  {"[[boards]]\nname = \"b\"\n[[boards.stops]]\nsystem = \"bart\"\nstop = \"1\"\nfallback = {system = \"cta\", stop = \"2\"}\n", "fallback"},
		"variable":         {board + "destinations = [\"${HOME}\"]\n", "boards"},
		"escaped variable": {board + "destinations = [\"\\u0024{HOME}\"]\n", "boards"},
		"in a comment":     {board + "# ${HOME}\n", "boards"},
		"too many boards":  {many(MaxBoards + 1), "boards"},
		"too long":         {board + "#" + strings.Repeat("x", MaxDocument), "boards"},
		"not TOML":         {"[[boards", "boards"},
		"unknown setting":  {board + "secret = \"x\"\n", "boards"},
	} {
		t.Run(name, func(t *testing.T) {
			if tt.key == "" {
				if _, err := config.Decode([]byte(tt.text)); err != nil {
					t.Fatalf("the test's own text: %v", err)
				}
			}
			err := CheckDocument(tt.text)
			var bad *SettingError
			if errors.As(err, &bad); (err == nil) != (tt.key == "") || bad != nil && bad.Key != tt.key {
				t.Errorf("got %v, want key %q", err, tt.key)
			}
			if err != nil && bad == nil {
				t.Errorf("%T, want a *SettingError", err)
			}
		})
	}
}

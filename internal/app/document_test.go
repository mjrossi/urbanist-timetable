package app

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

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
		if text = e.Text; CheckDocument(text, "") != nil {
			t.Errorf("with %s: %v", id, CheckDocument(text, ""))
		}
	}
}

// Decoding a file is slow to find many unknown settings. Comparing the two holds
// on a busy machine too, where a limit in seconds does not.
func TestCheckDocumentIsQuick(t *testing.T) {
	var text strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&text, "k%d = 0\n", i)
	}
	fastest := func(do func() error) time.Duration {
		best := time.Hour
		for range 3 {
			start := time.Now()
			if do() == nil {
				t.Fatal("unknown settings were taken")
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	check := fastest(func() error { return CheckDocument(text.String(), "") })
	decode := fastest(func() error { _, err := config.Decode([]byte(text.String())); return err })
	if check >= decode {
		t.Errorf("took %s, and decoding %s", check, decode)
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
	var unknown strings.Builder
	for i := range 4000 {
		fmt.Fprintf(&unknown, "k%d = 0\n", i)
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
		"unknown setting":  {board + "secret = \"x\"\n", "secret"},
		"many unknown":     {board + unknown.String(), "k0"},
		"longest":          {board + "window = \"24h\"\nwalk_time = \"24h\"\nper_row = 20\nkeep_canceled = true\n", ""},
		"long window":      {board + "window = \"24h1m\"\n", "window"},
		"long walk":        {board + "walk_time = \"2500000h\"\n", "walk_time"},
		"stop's long walk": {"[[boards]]\nname = \"b\"\n[[boards.stops]]\nsystem = \"bart\"\nstop = \"1\"\nwalk_time = \"25h\"\n", "walk_time"},
		"wide rows":        {board + "per_row = 2000000000\n", "per_row"},
		"most stops":       {"[[boards]]\nname = \"b\"\nsystem = \"bart\"\nstops = [" + strings.Repeat("{stop = \"1\"},", MaxStops) + "]\n", ""},
		"too many stops":   {"[[boards]]\nname = \"b\"\nsystem = \"bart\"\nstops = [" + strings.Repeat("{stop = \"1\"},", MaxStops+1) + "]\n", "stops"},
		"one table":        {strings.Replace(board, "[[boards]]", "[boards]", 1), "boards"},
		"two spellings":    {board + strings.Replace(strings.Replace(board, "[[boards]]", "[[Boards]]", 1), `"b"`, `"c"`, 1), "boards"},
	} {
		t.Run(name, func(t *testing.T) {
			if tt.key == "" {
				if _, err := config.Decode([]byte(tt.text)); err != nil {
					t.Fatalf("the test's own text: %v", err)
				}
			}
			err := CheckDocument(tt.text, "")
			var bad *SettingError
			if errors.As(err, &bad); (err == nil) != (tt.key == "") || bad != nil && bad.Key != tt.key && (name != "many unknown" || bad.Key[0] != 'k') {
				t.Errorf("got %v, want key %q", err, tt.key)
			}
			if err != nil && bad == nil {
				t.Errorf("%T, want a *SettingError", err)
			}
		})
	}
}

// The document has every setting that a member can save. If it is refused, so are
// the boards of accounts that exist: they need a migration, and editing the
// document would only hide that. Settings that are new are added to it.
func TestSavedDocumentsStillWork(t *testing.T) {
	b, err := os.ReadFile("testdata/saved.toml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	file, err := config.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckDocument(text, ""); err != nil {
		t.Errorf("CheckDocument: %v", err)
	}
	if _, err := file.Config(func(string) (string, bool) { return "", false }); err != nil {
		t.Errorf("its values: %v", err)
	}
	keys := slices.Clone(boardKeys)
	for _, s := range config.Settings() {
		if !strings.HasPrefix(s.Key, "clock.") && !strings.HasPrefix(s.Key, "fallback.") {
			keys = append(keys, s.Key)
		}
	}
	for _, key := range keys {
		if !strings.Contains(text, "\n"+key+" = ") && !strings.HasPrefix(text, key+" = ") && !strings.Contains(text, "."+key+"]]") {
			t.Errorf("testdata/saved.toml lacks %s", key)
		}
	}
}

// Boards saved before a limit was lowered can still be changed, one at a time.
func TestLoweredLimit(t *testing.T) {
	boards := func(n int, more string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "[[boards]]\nname = \"b%d\"\nsystem = \"bart\"\nstop = \"1\"\n%s", i, more)
		}
		return b.String()
	}
	long := boards(2, "window = \"48h\"\n")
	for name, tt := range map[string]struct{ old, text, key string }{
		"one board less":     {boards(MaxBoards+3, ""), boards(MaxBoards+2, ""), ""},
		"another setting":    {boards(MaxBoards+3, ""), boards(MaxBoards+3, "per_row = 2\n"), ""},
		"one more":           {boards(MaxBoards+3, ""), boards(MaxBoards+4, ""), "boards"},
		"one window less":    {long, strings.Replace(long, "48h", "2h", 1), ""},
		"a longer window":    {long, strings.Replace(long, "48h", "72h", 1), "window"},
		"another limit":      {long, strings.Replace(long, "48h", "48h\"\nwalk_time = \"48h", 1), "walk_time"},
		"a clock stays":      {"[clock]\nurl = \"http://192.0.2.7\"\n" + long, "[clock]\nurl = \"http://192.0.2.7\"\n", "clock"},
		"a variable stays":   {"# ${X}\n" + long, "# ${X}\n", "boards"},
		"an unreadable text": {"[[boards", long, "window"},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckDocument(tt.text, tt.old)
			var bad *SettingError
			if tt.key == "" && err != nil || tt.key != "" && (!errors.As(err, &bad) || bad.Key != tt.key) {
				t.Errorf("%v, want a problem with %q", err, tt.key)
			}
		})
	}
}

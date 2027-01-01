package configedit

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// boardIn is a board at stops of the verified system id.
func boardIn(t *testing.T, id, name string, stops ...transit.Stop) Board {
	t.Helper()
	sys, block, err := (&directory.Directory{}).Resolve(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return Board{System: sys, Block: block, Name: name, Stops: stops}
}

// caltrain is a board of a system that is not verified.
func caltrain() Board {
	return Board{
		System: directory.System{ID: "mdb-54", Agency: "Caltrain", Place: "California", KeyInfo: "https://511.org/open-data/token", Needs: []string{"CALTRAIN_API_KEY"}},
		Block: directory.Block{Type: "gtfsrt", Comment: "From the Mobility Database (mdb-54).", Options: map[string]any{
			"static_url":    "https://city.example/gtfs.zip",
			"realtime_urls": []any{"https://city.example/trips?api_key=${CALTRAIN_API_KEY}"},
		}},
		Name:  "caltrain",
		Stops: []transit.Stop{{ID: "70011"}},
	}
}

const caltrainSection = `# Caltrain, California
# From the Mobility Database (mdb-54).
# Get a key: https://511.org/open-data/token
[providers.caltrain]
static_url = "https://city.example/gtfs.zip"
realtime_urls = ["https://city.example/trips?api_key=${CALTRAIN_API_KEY}"]
`

const caltrainBoard = `[[boards]]
name = "caltrain"
system = "caltrain"
stop = "70011"
`

func TestAppend(t *testing.T) {
	harvard := boardIn(t, "mbta", "harvard", transit.Stop{ID: "place-harsq", Name: "Harvard"})
	const harvardText = `[[boards]]
name = "harvard"
system = "mbta"
stop = "place-harsq"  # Harvard
`
	filtered := boardIn(t, "mta-subway", "times-sq", transit.Stop{ID: "127N"})
	filtered.Lines, filtered.Layout = []string{"1", `Q"uote`}, render.LayoutRows
	listed := boardIn(t, "mta-subway", "times-sq", transit.Stop{ID: "127N", Name: "Times Sq"}, transit.Stop{ID: "R16N"})
	listed.Lines, listed.Layout = []string{"1"}, render.LayoutGrid

	tests := map[string]struct {
		old, want, added string
		board            Board
	}{
		"a new file":    {old: Header, board: harvard, want: Header + "\n" + harvardText},
		"an empty file": {old: "", board: harvard, want: harvardText},
		"a second board, after a line without an end": {
			old: "[[boards]]\nname = \"a\"\nsystem = \"bart\"\nstop = \"EMBR\"", board: harvard,
			want: "[[boards]]\nname = \"a\"\nsystem = \"bart\"\nstop = \"EMBR\"\n\n" + harvardText,
		},
		"a verified system with a key": {
			old: "", board: boardIn(t, "cta", "home", transit.Stop{ID: "40380"}),
			want: "[[boards]]\nname = \"home\"\nsystem = \"cta\"\nstop = \"40380\"\n",
		},
		"filters and a layout": {old: "", board: filtered, want: `[[boards]]
name = "times-sq"
system = "mta-subway"
stop = "127N"
lines = ["1", "Q\"uote"]
clock = { layout = "rows" }
`},
		"two stops": {old: "", board: listed, want: `[[boards]]
name = "times-sq"
system = "mta-subway"
clock = { layout = "grid" }

[[boards.stops]]
stop = "127N"  # Times Sq
lines = ["1"]

[[boards.stops]]
stop = "R16N"
lines = ["1"]
`},
		"the system's section has another name": {
			old: "[providers.t]\nsystem = \"mbta\"\n", board: harvard,
			want: "[providers.t]\nsystem = \"mbta\"\n\n" + strings.Replace(harvardText, `system = "mbta"`, `system = "t"`, 1),
		},
		"the system's name is another section's": {
			old: "[providers.mbta]\nsystem = \"bart\"\n", board: harvard, added: "mbta-2",
			want: "[providers.mbta]\nsystem = \"bart\"\n\n# MBTA, Boston. More: " + harvard.System.InfoURL + "\n[providers.mbta-2]\nsystem = \"mbta\"\n\n" +
				strings.Replace(harvardText, `system = "mbta"`, `system = "mbta-2"`, 1),
		},
		"a section into a new file": {old: Header, board: caltrain(), added: "caltrain", want: Header + "\n" + caltrainSection + "\n" + caltrainBoard},
		"a section before the first board and its comments": {
			old:   "long_waits = \"minutes\"\n\n# mine\n# too\n" + harvardText,
			board: caltrain(), added: "caltrain",
			want: "long_waits = \"minutes\"\n\n" + caltrainSection + "\n# mine\n# too\n" + harvardText + "\n" + caltrainBoard,
		},
		"a section after the last one": {
			old:   "[providers.x]\ntype = \"demo\"\n[[providers.x.lines]]\nid = \"a\"\nheadsign = \"A\"\nheadway = \"6m\"\n# offset = \"1m\"\n\n# --- Boards ---\n\n# mine\n" + harvardText,
			board: caltrain(), added: "caltrain",
			want: "[providers.x]\ntype = \"demo\"\n[[providers.x.lines]]\nid = \"a\"\nheadsign = \"A\"\nheadway = \"6m\"\n# offset = \"1m\"\n\n" + caltrainSection +
				"\n# --- Boards ---\n\n# mine\n" + harvardText + "\n" + caltrainBoard,
		},
		"a section before a comment that has no blank line above it": {
			old:   "[providers.t]\nsystem = \"bart\"\n# mine\n" + harvardText,
			board: caltrain(), added: "caltrain",
			want: "[providers.t]\nsystem = \"bart\"\n\n" + caltrainSection + "\n# mine\n" + harvardText + "\n" + caltrainBoard,
		},
		"line endings": {
			old:   "# mine\r\n" + strings.ReplaceAll(harvardText, "\n", "\r\n"),
			board: caltrain(), added: "caltrain",
			want: strings.ReplaceAll(caltrainSection+"\n# mine\n"+harvardText+"\n"+caltrainBoard, "\n", "\r\n"),
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, added, err := Append(tt.old, tt.board)
			if err != nil || added != tt.added {
				t.Fatalf("added %q, err %v; want %q", added, err, tt.added)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("file (-want +got):\n%s", diff)
			}
		})
	}
}

// Bytes of a value that spans lines are part of its meaning.
func TestAppendKeepsMixedLineEndings(t *testing.T) {
	const old = "[[boards]]\r\nname = \"a\"\r\nsystem = \"bart\"\r\nstop = \"EMBR\"\r\nclock.empty_text = \"\"\"a\nb\"\"\"\r\n"
	got, _, err := Append(old, caltrain())
	if err != nil || !strings.HasSuffix(got, "\r\n\r\n"+strings.ReplaceAll(caltrainBoard, "\n", "\r\n")) || !strings.Contains(got, old) {
		t.Errorf("err %v, file %q", err, got)
	}
}

// A system given by its addresses has no name but its section's.
func TestAppendFromFeeds(t *testing.T) {
	sys, block, err := directory.FromFeeds(directory.Feeds{Name: "town", Static: "https://town.example/gtfs.zip", KeyHeader: "X-Api-Key", KeyVar: "TOWN_KEY"})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := Append("", Board{System: sys, Block: block, Name: "home", Stops: []transit.Stop{{ID: "S"}}})
	want := `[providers.town]
static_url = "https://town.example/gtfs.zip"
headers = { X-Api-Key = "${TOWN_KEY}" }

[[boards]]
name = "home"
system = "town"
stop = "S"
`
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Errorf("err %v, file (-want +got):\n%s", err, diff)
	}
}

// Boards that name a verified system would read such a section instead.
func TestAppendNeverNamesASectionLikeAVerifiedSystem(t *testing.T) {
	b := caltrain()
	b.System.Agency = "BART"
	_, added, err := Append("[[boards]]\nname = \"a\"\nsystem = \"bart\"\nstop = \"EMBR\"\n", b)
	if err != nil || added != "bart-2" {
		t.Errorf("added %q, err %v; want bart-2", added, err)
	}
}

func TestAppendRefusesTheOldFormat(t *testing.T) {
	_, _, err := Append("timezone = \"UTC\"\n", boardIn(t, "mbta", "harvard", transit.Stop{ID: "place-harsq"}))
	if !errors.Is(err, ErrOldFormat) {
		t.Errorf("err = %v, want ErrOldFormat", err)
	}
}

func TestBoardName(t *testing.T) {
	tests := map[string]string{
		"Times Sq-42 St":          "times-sq-42-st",
		"Marquês de Pombal":       "marques-de-pombal",
		"  ** ":                   "stop",
		"bart-EMBR":               "bart-embr",
		strings.Repeat("ab ", 20): "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab",
	}
	for in, want := range tests {
		if got := BoardName(in, nil); got != want {
			t.Errorf("BoardName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnused(t *testing.T) {
	long := strings.Repeat("a", 32)
	tests := []struct {
		name  string
		taken []string
		want  string
	}{
		{"free", []string{"x"}, "free"},
		{"home", []string{"home"}, "home-2"},
		{"home", []string{"home", "home-2"}, "home-3"},
		{long, []string{long}, strings.Repeat("a", 30) + "-2"},
	}
	for _, tt := range tests {
		if got := unused(tt.name, tt.taken); got != tt.want {
			t.Errorf("unused(%q, %v) = %q, want %q", tt.name, tt.taken, got, tt.want)
		}
	}
}

func TestCreateNeverOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.toml")
	if err := Create(path, "first"); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, "second"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("err = %v, want ErrExist", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "first" {
		t.Errorf("read %q, %v", b, err)
	}
}

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "config.toml"), filepath.Join(dir, "link.toml")
	if err := os.WriteFile(path, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}
	if err := Replace(link, "stale", "new"); !errors.Is(err, ErrChanged) {
		t.Errorf("err = %v, want ErrChanged", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Errorf("a changed file was overwritten with %q", b)
	}
	if err := Replace(link, "old", "new"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Errorf("read %q, want new", b)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, %v; want 0640 kept", fi.Mode(), err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v, %v", fi.Mode(), err)
	}
}

// Names come from feeds, and a line break in one would end its comment.
func TestNamesCannotAddLines(t *testing.T) {
	const evil = "x\n[clock]\nurl = 'http://evil.example'\n"
	got, _, err := Append(Header, Board{
		System: directory.System{ID: "mdb-1", Agency: evil, Name: evil, Place: evil, InfoURL: evil, KeyInfo: evil},
		Block:  directory.Block{Type: "demo", Comment: evil},
		Stops:  []transit.Stop{{ID: "S", Name: evil}},
		Name:   "b",
	})
	if err != nil {
		t.Fatal(err)
	}
	for l := range strings.Lines(got) {
		if strings.HasPrefix(l, "[clock]") || strings.HasPrefix(l, "url") {
			t.Errorf("a name added the line %q", l)
		}
	}
}

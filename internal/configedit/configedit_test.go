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
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func TestAppendToANewFile(t *testing.T) {
	sys, block, err := (&directory.Directory{}).Resolve(t.Context(), "metro-lisboa")
	if err != nil {
		t.Fatal(err)
	}
	got, added, err := Append(Header, Board{
		System: sys, Block: block,
		Stops: []transit.Stop{{ID: "MP", Name: "Marquês de Pombal"}},
		Lines: []string{"Azul", `Q"uote`},
		Name:  "marques",
	})
	if err != nil || added != "metro-lisboa" {
		t.Fatalf("added %q, err %v", added, err)
	}
	want := Header + `
# Metro de Lisboa, Lisbon. More: ` + sys.InfoURL + `
[providers.metro-lisboa]
system = "metro-lisboa"
client_id = "${METRO_LISBOA_CLIENT_ID}"
client_secret = "${METRO_LISBOA_CLIENT_SECRET}"

# ` + "`urbanist-timetable departures` shows every board; `departures marques`" + `, this one.
[[boards]]
name = "marques"

[[boards.stops]]
provider = "metro-lisboa"
stop = "MP"  # Marquês de Pombal
lines = ["Azul", "Q\"uote"]
`
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Append mismatch (-want +got):\n%s", diff)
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
		System: directory.System{ID: "mdb-1", Agency: evil, Name: evil, Place: evil, InfoURL: evil},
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

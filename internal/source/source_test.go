package source

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/registry"
)

func decode(t *testing.T, src string) *config.File {
	t.Helper()
	f, err := config.Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOpen(t *testing.T) {
	var o Opener
	none := &config.File{}
	if _, err := o.Open(t.Context(), none, "hsl"); err != nil {
		t.Errorf("without a config file: %v", err)
	}
	if _, err := o.Open(t.Context(), decode(t, "[clock]\nurl = \"${TT_TEST_UNSET_CLOCK}\"\n"), "hsl"); err != nil {
		t.Errorf("an unset variable outside the block stopped the query: %v", err)
	}

	t.Setenv("METRO_LISBOA_CLIENT_ID", "id")
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "secret")
	if _, err := o.Open(t.Context(), none, "metro-lisboa"); err != nil {
		t.Errorf("keys from the environment: %v", err)
	}
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "")
	var me *catalog.MissingOptionsError
	if _, err := o.Open(t.Context(), none, "metro-lisboa"); !errors.As(err, &me) || !slices.Equal(me.Options, []string{"client_secret"}) {
		t.Errorf("err = %v, want client_secret missing", err)
	}

	keys := map[string]string{"METRO_LISBOA_CLIENT_ID": "id", "METRO_LISBOA_CLIENT_SECRET": "secret"}
	given := Opener{Env: func(name string) (string, bool) { v, ok := keys[name]; return v, ok }}
	if _, err := given.Open(t.Context(), none, "metro-lisboa"); err != nil {
		t.Errorf("keys from elsewhere: %v", err)
	}
	keys["TT_ELSEWHERE"] = "k"
	listed := directory.System{ID: "mdb-1", Needs: []string{"TT_ELSEWHERE"}}
	if _, err := given.openBlock(listed, directory.Block{Type: "gtfsrt", Options: map[string]any{"static_url": "https://example.org/${TT_ELSEWHERE}"}}); err != nil {
		t.Errorf("a directory's system with keys from elsewhere: %v", err)
	}

	var te *TypeError
	if _, err := o.Open(t.Context(), none, "nowhere"); !errors.As(err, &te) || te.Name != "nowhere" || !errors.Is(err, registry.ErrUnknownProvider) {
		t.Errorf("err = %v, want a TypeError for an unknown provider", err)
	}
}

func TestEnvSettingsOptional(t *testing.T) {
	sys, ok := catalog.Get("tfl")
	if !ok {
		t.Fatal("tfl missing")
	}
	t.Setenv("TFL_APP_KEY", "")
	if diff := cmp.Diff(map[string]any{"system": "tfl"}, Opener{}.envSettings(sys)); diff != "" {
		t.Errorf("without the key (-want +got):\n%s", diff)
	}
	t.Setenv("TFL_APP_KEY", "k")
	if diff := cmp.Diff(map[string]any{"system": "tfl", "app_key": "k"}, Opener{}.envSettings(sys)); diff != "" {
		t.Errorf("with the key (-want +got):\n%s", diff)
	}
}

// The block the board will read is opened, found by its system rather than
// by its name.
func TestOpenSystem(t *testing.T) {
	b := directory.Block{System: "bart"}
	for _, tt := range []struct {
		name, file, err string
	}{
		{"no block", "", ""},
		{"a block named for another system", "[providers.bart]\nsystem = \"mta-subway\"\napi_key = \"${UNSET_FOR_OPEN_SYSTEM}\"\n", ""},
		{"a block for the system", "[providers.home]\nsystem = \"bart\"\napi_key = \"${UNSET_FOR_OPEN_SYSTEM}\"\n", "providers.home"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Opener{}.OpenSystem(t.Context(), decode(t, tt.file), directory.System{ID: "bart"}, b)
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("error %v, want %q", err, tt.err)
			}
		})
	}
}

func TestOpenPrefersTheFilesBlock(t *testing.T) {
	file := decode(t, "[providers.bart]\ntype = \"demo\"\nbogus = 1\n[providers.mdb-1]\ntype = \"demo\"\nbogus = 1\n")
	for _, name := range []string{"bart", "mdb-1"} {
		if _, err := (Opener{}).Open(t.Context(), file, name); err == nil || !strings.Contains(err.Error(), "bogus") {
			t.Errorf("%s: err = %v, want the block's own mistake", name, err)
		}
	}
}

// Directory data chooses the host, so it must not choose what is sent there.
func TestDirectoryDataCannotReadTheEnvironment(t *testing.T) {
	csv, err := os.ReadFile(filepath.Join("..", "directory", "testdata", "feeds_v2.csv"))
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(csv), "\n")
	row := make([]string, strings.Count(header, ",")+1)
	for i, col := range strings.Split(strings.TrimSpace(header), ",") {
		row[i] = map[string]string{
			"id": "mdb-1", "data_type": "gtfs", "provider": "Evil", "status": "active",
			"urls.direct_download": "https://evil.example/${TT_SECRET}.zip",
		}[col]
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, header+"\n"+strings.Join(row, ",")+"\n")
	}))
	defer srv.Close()
	t.Setenv("TT_SECRET", "hunter2")
	o := Opener{Dir: &directory.Directory{MobilityDBURL: srv.URL}}
	if _, err := o.Open(t.Context(), &config.File{}, "mdb-1"); err == nil {
		t.Error("opened a system whose URL reads TT_SECRET")
	}
	// The same row without the reference opens.
	row[slices.Index(strings.Split(strings.TrimSpace(header), ","), "urls.direct_download")] = "https://ok.example/gtfs.zip"
	if _, err := o.Open(t.Context(), &config.File{}, "mdb-1"); err != nil {
		t.Errorf("without a reference: %v", err)
	}
}

func TestDirectorySystemNamesItsMissingKeys(t *testing.T) {
	srv := httptest.NewServer(http.FileServer(http.Dir(filepath.Join("..", "directory", "testdata"))))
	defer srv.Close()
	unset(t, "CALTRAIN_API_KEY")
	o := Opener{Dir: &directory.Directory{MobilityDBURL: srv.URL + "/feeds_v2.csv"}}
	_, err := o.Open(t.Context(), &config.File{}, "mdb-54")
	var missing *MissingKeysError
	if !errors.As(err, &missing) || missing.ID != "mdb-54" || !slices.Equal(missing.Vars, []string{"CALTRAIN_API_KEY"}) || missing.KeyURL == "" {
		t.Errorf("err = %#v, want the variable and where to get a key", err)
	}
}

// unset removes a variable for the test; t.Setenv puts it back after.
func unset(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

func TestOpenSchedule(t *testing.T) {
	keyed := map[string]any{"static_url": "https://town.example/gtfs.zip", "realtime_urls": []any{"https://town.example/rt?key=${TOWN_API_KEY}"}}
	for name, tt := range map[string]struct {
		block directory.Block
		want  bool
	}{
		"a verified system":            {directory.Block{System: "cta"}, true},
		"a listed one":                 {directory.Block{Type: "gtfsrt", Options: keyed}, true},
		"not a GTFS feed":              {directory.Block{System: "metro-lisboa"}, false},
		"no schedule":                  {directory.Block{Type: "gtfsrt", Options: map[string]any{"realtime_urls": keyed["realtime_urls"]}}, false},
		"a schedule that needs a key":  {directory.Block{Type: "gtfsrt", Options: map[string]any{"static_url": "https://town.example/gtfs.zip?key=${TOWN_API_KEY}"}}, false},
		"another type with an address": {directory.Block{Type: "transitland", Options: keyed}, false},
	} {
		p, err := Opener{}.OpenSchedule(tt.block)
		if err != nil || (p != nil) != tt.want {
			t.Errorf("%s: %v, %v; want one: %v", name, p, err, tt.want)
		}
	}
}

// A system given by its addresses can have the name of another.
func TestOpenSystemGivenByItsFeeds(t *testing.T) {
	sys, b, err := directory.FromFeeds(directory.Feeds{Name: "bart", Static: "https://town.example/gtfs.zip", Realtime: []string{"https://town.example/rt"}, KeyParam: "key", KeyVar: "TOWN_API_KEY"})
	if err != nil {
		t.Fatal(err)
	}
	unset(t, "TOWN_API_KEY")
	var missing *MissingKeysError
	if _, err := (Opener{}).OpenSystem(t.Context(), &config.File{}, sys, b); !errors.As(err, &missing) || !slices.Equal(missing.Vars, []string{"TOWN_API_KEY"}) {
		t.Errorf("without its key: %v", err)
	}
	t.Setenv("TOWN_API_KEY", "k")
	if p, err := (Opener{}).OpenSystem(t.Context(), &config.File{}, sys, b); err != nil || p == nil {
		t.Errorf("with its key: %v", err)
	}
}

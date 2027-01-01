package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/source"
)

// fakeDirectories serves the directory package's recorded Mobility Database
// list and no Transitland key.
func fakeDirectories(t *testing.T) {
	t.Helper()
	csv, err := os.ReadFile(filepath.Join("..", "..", "internal", "directory", "testdata", "feeds_v2.csv"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(csv) }))
	t.Cleanup(srv.Close)
	old := directoryURLs
	directoryURLs.mobilityDB = srv.URL
	t.Cleanup(func() { directoryURLs = old })
	t.Setenv(directory.TransitlandKeyVar, "")
	t.Setenv("TIMETABLE_CACHE", t.TempDir())
}

func TestAgenciesSearch(t *testing.T) {
	fakeDirectories(t)
	out, stderr, err := runCLIOut(t, demoConfig, "agencies", "mta")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	subway := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "mta-subway") })
	if subway < 1 || subway+1 >= len(lines) || !strings.HasPrefix(lines[0], "AGENCY") || !strings.HasPrefix(lines[subway], "MTA ") || !strings.Contains(lines[subway], "verified") || !strings.Contains(lines[subway+1], "mdb-507") {
		t.Errorf("output:\n%s\nwant the catalog's MTA systems first, then LIRR", out)
	}
	if strings.Contains(out, "mdb-516") {
		t.Errorf("the catalog's feed listed again:\n%s", out)
	}
	if !strings.Contains(stderr, directory.TransitlandKeyVar) {
		t.Errorf("stderr %q does not say how to add Transitland", stderr)
	}

	out, _, err = runCLIOut(t, demoConfig, "agencies", "--json", "caltrain")
	if err != nil {
		t.Fatal(err)
	}
	var got []directory.System
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 || got[0].Needs[0] != "CALTRAIN_API_KEY" {
		t.Errorf("JSON %s, err %v", out, err)
	}
}

func TestAgenciesSuggests(t *testing.T) {
	fakeDirectories(t)
	out, _, err := runCLIOut(t, demoConfig, "agencies", "caltrian")
	if err != nil || !strings.Contains(out, "no agencies found; did you mean \"caltrain\"?") {
		t.Errorf("err %v, output:\n%s", err, out)
	}
	if out, _, err = runCLIOut(t, demoConfig, "agencies", "--json", "caltrian"); err != nil || strings.TrimSpace(out) != "[]" {
		t.Errorf("--json: err %v, output:\n%s", err, out)
	}
}

// "search" was once a subcommand, and is a word like any other.
func TestAgenciesSearchesForEveryWord(t *testing.T) {
	fakeDirectories(t)
	if out, _, err := runCLIOut(t, demoConfig, "agencies", "search", "caltrain"); err != nil || strings.Contains(out, "mdb-") {
		t.Errorf("err %v, output:\n%s", err, out)
	}
}

func TestSystemsShowDirectory(t *testing.T) {
	fakeDirectories(t)
	out, _, err := runCLIOut(t, demoConfig, "systems", "mdb-54")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Providers map[string]map[string]any `toml:"providers"`
	}
	if err := toml.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("not TOML: %v\n%s", err, out)
	}
	block := cfg.Providers["mdb-54"]
	if block["static_url"] == nil || !strings.Contains(out, "${CALTRAIN_API_KEY}") || !strings.Contains(out, "# Needs CALTRAIN_API_KEY") {
		t.Errorf("block:\n%s", out)
	}
}

func TestDirectorySystemAsSource(t *testing.T) {
	fakeDirectories(t)
	dir := &directory.Directory{MobilityDBURL: directoryURLs.mobilityDB}
	if _, err := (source.Opener{Dir: dir}).Open(t.Context(), &config.File{}, "mdb-53"); err != nil {
		t.Errorf("mdb-53: %v", err)
	}
	t.Setenv("CALTRAIN_API_KEY", "")
	os.Unsetenv("CALTRAIN_API_KEY")
	_, err := (source.Opener{Dir: dir}).Open(t.Context(), &config.File{}, "mdb-54")
	if err == nil || !strings.Contains(err.Error(), "CALTRAIN_API_KEY") {
		t.Errorf("err = %v, want the key to set", err)
	}
}

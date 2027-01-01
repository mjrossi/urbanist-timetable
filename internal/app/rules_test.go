package app

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// offline is an App with rules, whose directories must not be asked.
func offline(t *testing.T, rules Rules) *App {
	t.Helper()
	return &App{Rules: rules, Dir: &directory.Directory{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		t.Errorf("asked %s", r.URL)
		return nil, errors.New("offline")
	})}}}
}

const ownBart = "[providers.bart]\nstatic_url = \"http://127.0.0.1:1/x.zip\"\n"

func refused(err error, id string) bool {
	var not *NotOfferedError
	return errors.As(err, &not) && not.ID == id
}

func TestRulesForSavedBoards(t *testing.T) {
	a := offline(t, Rules{Only: []string{"bart"}, NoSections: true})
	saved, err := a.OpenSaved(decode(t, bartBoard+mbtaBoard), Saved{})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Broken["bart"] != nil || !refused(saved.Broken["mbta"], "mbta") {
		t.Errorf("broken %v, want only mbta", saved.Broken)
	}
	if _, err := saved.Providers["mbta"].Departures(t.Context(), transit.Query{}); !refused(err, "mbta") {
		t.Errorf("mbta answers %v", err)
	}
	if _, _, err := a.Boards(decode(t, bartBoard+mbtaBoard), []string{"m"}); !refused(err, "mbta") {
		t.Errorf("Boards: %v", err)
	}
	saved, err = a.OpenSaved(decode(t, ownBart+bartBoard), Saved{})
	if err != nil || !refused(saved.Broken["bart"], "bart") {
		t.Errorf("a section of the file's own: %v, %v", saved.Broken, err)
	}
}

func TestRulesForOneSystem(t *testing.T) {
	a := offline(t, Rules{Only: []string{"bart"}, NoSections: true})
	none := &config.File{}
	for _, id := range []string{"mbta", "mdb-53", "f-9q9-bart"} {
		_, _, resolve := a.ResolveSystem(t.Context(), id)
		_, _, named := a.OpenNamed(t.Context(), none, id)
		_, _, looked := a.OpenNew(t.Context(), none, directory.System{ID: id}, directory.Block{Type: "gtfsrt", Options: map[string]any{"static_url": "http://127.0.0.1:1/x.zip"}})
		_, _, source := a.OpenSource(t.Context(), none, id)
		for way, err := range map[string]error{"ResolveSystem": resolve, "OpenNamed": named, "OpenNew": looked, "OpenSource": source} {
			if !refused(err, id) {
				t.Errorf("%s of %s: %v", way, id, err)
			}
		}
	}
	own := decode(t, ownBart)
	if _, _, err := a.OpenSource(t.Context(), own, "bart"); !refused(err, "bart") {
		t.Errorf("OpenSource of a section: %v", err)
	}
	if _, _, err := a.OpenNamed(t.Context(), own, "bart"); !refused(err, "bart") {
		t.Errorf("OpenNamed of a section: %v", err)
	}
	if _, _, err := a.OpenNew(t.Context(), none, directory.System{ID: "feed", Source: directory.SourceGiven}, directory.Block{Type: "gtfsrt", Options: map[string]any{"static_url": "http://127.0.0.1:1/x.zip"}}); !refused(err, "feed") {
		t.Errorf("OpenNew of given addresses: %v", err)
	}
	// The verified system, whatever the file has under its name.
	sys, b, err := a.ResolveSystem(t.Context(), "bart")
	if err != nil {
		t.Fatal(err)
	}
	named := decode(t, "[providers.home]\nsystem = \"bart\"\nstatic_url = \"ftp://x\"\n")
	if p, missing, err := a.OpenNew(t.Context(), named, sys, b); p == nil || missing != nil || err != nil {
		t.Errorf("bart: %v, missing %v, %v", p, missing, err)
	}
}

func TestRulesOneAtATime(t *testing.T) {
	only := offline(t, Rules{Only: []string{"bart"}})
	if _, _, err := only.OpenSource(t.Context(), decode(t, "[providers.own]\nstatic_url = \"http://127.0.0.1:1/x.zip\"\n"), "own"); err != nil {
		t.Errorf("Only refuses a section: %v", err)
	}
	if _, _, err := only.OpenSource(t.Context(), decode(t, "[providers.boston]\nsystem = \"mbta\"\n"), "boston"); !refused(err, "boston") {
		t.Errorf("a section gets around Only: %v", err)
	}
	sections := offline(t, Rules{NoSections: true})
	if _, _, err := sections.OpenSource(t.Context(), &config.File{}, "mbta"); err != nil {
		t.Errorf("NoSections refuses a verified system: %v", err)
	}
	list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "id,data_type,provider,urls.direct_download,status\nmdb-53,gtfs,Town,http://127.0.0.1:1/x.zip,active\n")
	}))
	t.Cleanup(list.Close)
	sections.Dir = &directory.Directory{MobilityDBURL: list.URL}
	if p, _, err := sections.OpenNamed(t.Context(), &config.File{}, "mdb-53"); p == nil || err != nil {
		t.Errorf("NoSections refuses a directory's system: %v", err)
	}
	if _, _, err := offline(t, Rules{Only: []string{}}).OpenSource(t.Context(), &config.File{}, "bart"); !refused(err, "bart") {
		t.Errorf("an empty list allows all: %v", err)
	}
}

func TestOffered(t *testing.T) {
	a := offline(t, Rules{Only: []string{"mbta", "hsl"}})
	all, err := a.Offered()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range all {
		ids = append(ids, s.ID)
	}
	if diff := cmp.Diff([]string{"hsl", "mbta"}, ids); diff != "" {
		t.Errorf("offered (-want +got):\n%s", diff)
	}
	if all, err := (&App{}).Offered(); err != nil || len(all) < 10 {
		t.Errorf("without rules: %d systems, %v", len(all), err)
	}
	for id, want := range map[string]UnknownSystemError{
		"mbtaa":   {ID: "mbtaa", Suggestion: "mbta"},
		"brat":    {ID: "brat"},
		"sf-bart": {ID: "sf-bart"},
	} {
		var got *UnknownSystemError
		if _, _, err := a.ResolveSystem(t.Context(), id); !errors.As(err, &got) || *got != want {
			t.Errorf("%s: %+v, want %+v", id, got, want)
		}
	}
}

// The section that was refused has the settings that bart has without one.
func TestRefusalEndsWithItsCause(t *testing.T) {
	a := offline(t, Rules{Only: []string{"bart"}, NoSections: true})
	saved, err := a.OpenSaved(decode(t, "[providers.bart]\nsystem = \"bart\"\n"+bartBoard), Saved{})
	if err != nil || !refused(saved.Broken["bart"], "bart") {
		t.Fatalf("broken %v, %v", saved.Broken, err)
	}
	if saved, err = a.OpenSaved(decode(t, bartBoard), saved); err != nil || len(saved.Broken) > 0 {
		t.Errorf("without the section: broken %v, %v", saved.Broken, err)
	}
}

func TestOpenBoardsRefusesRules(t *testing.T) {
	cfg, err := decode(t, bartBoard).Config(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []Rules{{Only: []string{"mbta"}}, {NoSections: true}} {
		if _, err := offline(t, r).OpenBoards(cfg, nil); err == nil {
			t.Errorf("%+v: opened without asking the rules", r)
		}
	}
}

func TestHoldingKeepsRulesAndKeys(t *testing.T) {
	a := offline(t, Rules{Only: []string{"bart"}})
	a.Pool = &source.Pool{}
	a.Env = func(string) (string, bool) { return "k", true }
	held, release := a.Holding()
	defer release()
	if _, _, err := held.OpenSource(t.Context(), &config.File{}, "mbta"); !refused(err, "mbta") {
		t.Errorf("mbta: %v", err)
	}
	if !held.IsSet("TT_UNSET") {
		t.Error("the keys are not the App's")
	}
}

func TestOnlyVerifiedSystemsCanBeListed(t *testing.T) {
	a := offline(t, Rules{Only: []string{"bart", "mdb-53"}})
	if _, _, err := a.ResolveSystem(t.Context(), "mdb-53"); !refused(err, "mdb-53") {
		t.Errorf("mdb-53: %v", err)
	}
}

func TestRefusedSectionsNameNoKeys(t *testing.T) {
	a := offline(t, Rules{NoSections: true})
	sys, b, err := a.ResolveSystem(t.Context(), "bart")
	if err != nil {
		t.Fatal(err)
	}
	file := decode(t, "[providers.x]\nsystem = \"bart\"\nstatic_url = \"https://example.org/${TT_UNSET}\"\n")
	if got := a.MissingFor(file, sys, b); len(got) > 0 {
		t.Errorf("bart lacks %v, which only the section needs", got)
	}
}

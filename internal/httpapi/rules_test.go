package httpapi_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const notOffered = "This system is not offered here."

const ruledBoards = `[[boards]]
name = "bay"
system = "bart"
stop = "W"

[[boards]]
name = "subway"
system = "mta-subway"
stop = "R20"
`

// ruled is a desk that offers bart and mbta alone, with the boards of src.
func ruled(t *testing.T, src string) *desk {
	t.Helper()
	d := &desk{t: t, path: filepath.Join(t.TempDir(), "config.toml")}
	d.write(src)
	a := &app.App{
		ConfigPath: d.path, Now: func() time.Time { return now },
		Rules: app.Rules{Only: []string{"bart", "mbta"}, NoSections: true},
		Dir: &directory.Directory{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			t.Errorf("asked %s", r.URL)
			return nil, errors.New("offline")
		})}},
	}
	file, err := a.ReadForChange()
	if err != nil {
		t.Fatal(err)
	}
	opened, err := a.OpenSaved(file.File, app.Saved{})
	if err != nil {
		t.Fatal(err)
	}
	provs := map[string]transit.Provider{}
	for name, p := range opened.Providers {
		if provs[name] = p; opened.Broken[name] == nil {
			provs[name] = town{}
		}
	}
	c := httpapi.Config{App: a, Log: slog.New(slog.NewTextHandler(&d.log, nil)), Save: func(app.File, string) error {
		t.Error("saved")
		return nil
	}}
	d.h = httpapi.New(c, state(t, src, provs))
	return d
}

func TestOnlyOfferedSystemsAreFound(t *testing.T) {
	d := ruled(t, ruledBoards)
	for path, want := range map[string][]string{
		"/systems":             {"bart", "mbta"},
		"/agencies?q=new+york": nil,
		"/agencies?q=boston":   {"mbta"},
	} {
		w := d.send(http.MethodGet, path, "", nil)
		var got []string
		list, _ := parsed(t, w.Body.String()).(map[string]any)["systems"].([]any)
		for _, s := range list {
			got = append(got, s.(map[string]any)["id"].(string))
		}
		if diff := cmp.Diff(want, got); w.Code != http.StatusOK || diff != "" {
			t.Errorf("%s: %d (-want +got):\n%s", path, w.Code, diff)
		}
	}
}

func TestOtherSystemsAreNotOffered(t *testing.T) {
	d := ruled(t, ruledBoards)
	for _, id := range []string{"mta-subway", "mta-bus-bronx", "mdb-53", "f-9q9-bart"} {
		for _, of := range []string{"", "/stops?q=ab", "/departures?stop=x"} {
			w := d.send(http.MethodGet, "/systems/"+id+of, "", nil)
			if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), notOffered) {
				t.Errorf("%s%s: %d %s", id, of, w.Code, w.Body)
			}
		}
	}
}

func TestBoardsOfOtherSystemsAreNotAdded(t *testing.T) {
	d := ruled(t, "[providers.bart]\nstatic_url = \"http://127.0.0.1:1/x.zip\"\n[providers.home]\nsystem = \"mta-subway\"\n"+ruledBoards)
	for _, id := range []string{"mta-subway", "mdb-53", "f-9q9-bart", "bart", "home"} {
		w := d.send(http.MethodPost, "/boards", `{"system": "`+id+`", "stop": "R20", "name": "x"}`, match(d.version()))
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), notOffered) {
			t.Errorf("%s: %d %s", id, w.Code, w.Body)
		}
	}
}

func TestABoardOfAnotherSystemSaysSo(t *testing.T) {
	d := ruled(t, ruledBoards)
	boards := parsed(t, d.send(http.MethodGet, "/departures", "", nil).Body.String()).(map[string]any)["boards"].([]any)
	got := map[string]any{}
	for _, b := range boards {
		got[b.(map[string]any)["name"].(string)] = b.(map[string]any)["error"]
	}
	if diff := cmp.Diff(map[string]any{"bay": nil, "subway": notOffered}, got); diff != "" {
		t.Errorf("errors (-want +got):\n%s", diff)
	}
}

// A section has the name of a system that is offered, and its own address.
func TestSectionsAreNotOffered(t *testing.T) {
	d := ruled(t, "[providers.bart]\nstatic_url = \"http://127.0.0.1:1/x.zip\"\n"+ruledBoards)
	for _, of := range []string{"", "/stops?q=ab", "/departures?stop=x"} {
		w := d.send(http.MethodGet, "/systems/bart"+of, "", nil)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), notOffered) || bytes.Contains(w.Body.Bytes(), []byte("127.0.0.1")) {
			t.Errorf("bart%s: %d %s", of, w.Code, w.Body)
		}
	}
}

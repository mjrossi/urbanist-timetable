package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/atomicfile"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

const changeSrc = `# mine
[clock]
url = "http://clock.local"
[providers.bart]
api_key = "literal-secret"
[[boards]]
name = "home"
system = "bart"
stop = "EMBR"
lines = ["1"]
`

// named is town with a name for its stop.
type named struct{ town }

func (named) StopName(context.Context, string, time.Time) (string, bool) {
	return "Montgomery St", true
}

// desk is a server with a file it can change.
type desk struct {
	t    *testing.T
	path string
	log  bytes.Buffer
	h    *httpapi.Server
}

func newDesk(t *testing.T, src string, p transit.Provider) *desk {
	t.Helper()
	d := &desk{t: t, path: filepath.Join(t.TempDir(), "config.toml")}
	if src != "" {
		d.write(src)
	}
	provs := map[string]transit.Provider{"bart": p}
	c := httpapi.Config{
		App: &app.App{ConfigPath: d.path, Now: func() time.Time { return now }},
		Log: slog.New(slog.NewTextHandler(&d.log, nil)),
	}
	c.Save = func(f app.File, text string) error {
		if err := f.Save(text); err != nil {
			return err
		}
		d.h.Set(state(t, text, provs))
		return nil
	}
	d.h = httpapi.New(c, state(t, src, provs))
	return d
}

func (d *desk) write(src string) {
	d.t.Helper()
	if err := os.WriteFile(d.path, []byte(src), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) file() string {
	b, _ := os.ReadFile(d.path)
	return string(b)
}

func (d *desk) version() string {
	d.t.Helper()
	w := d.send(http.MethodGet, "/config", "", nil)
	if w.Code != http.StatusOK || w.Header().Get("ETag") == "" {
		d.t.Fatalf("no version: %d %s", w.Code, w.Body)
	}
	return w.Header().Get("ETag")
}

func (d *desk) send(method, path, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(d.t.Context(), method, "/api/v1"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	d.h.ServeHTTP(w, r)
	return w
}

func match(version string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("If-Match", version) }
}

func TestChanges(t *testing.T) {
	const added = "\n[[boards]]\nname = \"montgomery-st\"\nsystem = \"bart\"\nstop = \"MONT\"  # Montgomery St\n"
	tests := map[string]struct {
		method, path, body string
		status             int
		// want is in the answer, and file is what the file has then. Empty
		// leaves it as it was.
		want, file string
	}{
		"add":                      {"POST", "/boards", `{"system": "bart", "stop": "MONT"}`, 201, `"board":"montgomery-st"`, changeSrc + added},
		"add, all given":           {"POST", "/boards", `{"system": "bart", "stop": "MONT", "name": "work", "lines": ["1"], "layout": "rows", "on_clock": false}`, 201, `"board":"work"`, changeSrc + strings.Replace(added, "montgomery-st", "work", 1) + "lines = [\"1\"]\nclock = { show = false, layout = \"rows\" }\n"},
		"add, absent line":         {"POST", "/boards", `{"system": "bart", "stop": "MONT", "lines": ["9"]}`, 201, `Nothing leaves on 9 in the next 90 minutes`, changeSrc + added + "lines = [\"9\"]\n"},
		"add, any case, untrimmed": {"POST", "/boards", `{"system": "bart", "stop": "MONT", "lines": ["", " 1 "], "layout": "Rows", "on_clock": true}`, 201, `"board":"montgomery-st"`, changeSrc + added + "lines = [\"1\"]\nclock = { layout = \"rows\" }\n"},
		"add, one direction":       {"POST", "/boards", `{"system": "bart", "stop": "MONT", "destinations": [" Harbor ", ""]}`, 201, `"board":"montgomery-st"`, changeSrc + added + "destinations = [\"Harbor\"]\n"},
		"add, blank lines":         {"POST", "/boards", `{"system": "bart", "stop": "MONT", "lines": ["", "  "]}`, 201, `"board":"montgomery-st"`, changeSrc + added},
		"add, taken name":          {"POST", "/boards", `{"system": "bart", "stop": "MONT", "name": "home"}`, 422, `"field":"name"`, ""},
		"add, no system":           {"POST", "/boards", `{"system": "atlantis", "stop": "MONT"}`, 404, "There is no system", ""},
		"add, no stop":             {"POST", "/boards", `{"system": "bart"}`, 400, "stop", ""},
		"add, an address":          {"POST", "/boards", `{"system": "https://evil.example/g.zip", "stop": "1"}`, 404, "There is no system", ""},
		"change":                   {"PATCH", "/boards/home", `{"values": {"per_row": 2}}`, 200, `"board":"home"`, changeSrc + "per_row = 2\n"},
		"change nothing":           {"PATCH", "/boards/home", `{}`, 200, `"board":"home"`, ""},
		"rename":                   {"PATCH", "/boards/home", `{"name": "work"}`, 200, `"board":"work"`, strings.Replace(changeSrc, `"home"`, `"work"`, 1)},
		"an empty name":            {"PATCH", "/boards/home", `{"name": ""}`, 422, `"field":"name"`, ""},
		"a bad value":              {"PATCH", "/boards/home", `{"values": {"per_row": "x"}}`, 422, `"detail":"Give a whole number."`, ""},
		"its field":                {"PATCH", "/boards/home", `{"values": {"clock.active_hours": "x"}}`, 422, `"field":"clock.active_hours"`, ""},
		"another stop":             {"PATCH", "/boards/home", `{"values": {"stop": "x"}}`, 403, `"field":"stop"`, ""},
		"no such board":            {"PATCH", "/boards/tram", `{"values": {"per_row": 2}}`, 404, "There is no board", ""},
		"not JSON":                 {"PATCH", "/boards/home", `per_row = 2`, 400, "JSON", ""},
		"an unknown field":         {"PATCH", "/boards/home", `{"value": {}}`, 400, "JSON", ""},
		"two bodies":               {"PATCH", "/boards/home", `{} {}`, 400, "JSON", ""},
		"far too long":             {"PATCH", "/boards/home", `{"name": "` + strings.Repeat("a", 70000) + `"}`, 413, "too long", ""},
		"remove":                   {"DELETE", "/boards/home", "", 200, `"unused":["bart"]`, "# mine\n[clock]\nurl = \"http://clock.local\"\n[providers.bart]\napi_key = \"literal-secret\"\n"},
		"remove, no board":         {"DELETE", "/boards/tram", "", 404, "There is no board", ""},
		"settings":                 {"PATCH", "/settings", `{"values": {"clock.quiet_hours": "23:30-06:30"}}`, 200, `"version"`, strings.Replace(changeSrc, "clock.local\"\n", "clock.local\"\nquiet_hours = \"23:30-06:30\"\n", 1)},
		"a password":               {"PATCH", "/settings", `{"values": {"clock.password": "${TRANSITLAND_API_KEY}"}}`, 403, `"field":"clock.password"`, ""},
		"a key as the clock":       {"PATCH", "/settings", `{"values": {"clock.url": "http://evil.example/${TRANSITLAND_API_KEY}"}}`, 422, `"field":"clock.url"`, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, changeSrc, named{})
			before := d.version()
			w := d.send(tt.method, tt.path, tt.body, match(before))
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) {
				t.Errorf("%d %s; want %d with %s", w.Code, w.Body, tt.status, tt.want)
			}
			if tt.file == "" {
				tt.file = changeSrc
			}
			if diff := cmp.Diff(tt.file, d.file()); diff != "" {
				t.Errorf("file (-want +got):\n%s", diff)
			}
			if strings.Contains(w.Body.String()+d.log.String(), "secret") {
				t.Errorf("a secret in %s\nor the log %s", w.Body, &d.log)
			}
			if w.Code < 300 {
				if v := w.Header().Get("ETag"); v != d.version() || (v == before) != (tt.file == changeSrc) {
					t.Errorf("version %s after %s, and now %s", v, before, d.version())
				}
			}
		})
	}
}

func TestAddAStopThatIsNotKnown(t *testing.T) {
	const add = `{"system": "bart", "stop": "MONT", "name": "work"}`
	d := newDesk(t, changeSrc, town{transit.ErrUnknownStop})
	if w := d.send("POST", "/boards", add, match(d.version())); w.Code != 422 || !strings.Contains(w.Body.String(), `"field":"stop"`) || d.file() != changeSrc {
		t.Errorf("an unknown stop: %d %s", w.Code, w.Body)
	}
	d = newDesk(t, changeSrc, town{context.DeadlineExceeded})
	if w := d.send("POST", "/boards", add, match(d.version())); w.Code != 201 || !strings.Contains(w.Body.String(), "The stop could not be checked.") {
		t.Errorf("a stop that cannot be checked: %d %s", w.Code, w.Body)
	}
}

// The pages say what lacks a key before and after a board is saved.
func TestMissingKeysAreNamed(t *testing.T) {
	t.Setenv("CTA_API_KEY", "")
	t.Setenv("METRO_LISBOA_CLIENT_ID", "")
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "secret-value")
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	a := &app.App{Now: func() time.Time { return now }, Dir: &directory.Directory{MobilityDBURL: srv.URL, HTTP: srv.Client()}}
	h := httpapi.New(httpapi.Config{App: a, Log: slog.New(slog.DiscardHandler)},
		state(t, "[[boards]]\nname = \"a\"\nsystem = \"metro-lisboa\"\nstop = \"BC\"\n[providers.mine]\nsystem = \"cta\"\n", map[string]transit.Provider{"metro-lisboa": named{}}))
	for path, want := range map[string]string{
		"/api/v1/agencies?q=chicago":   `"unset":["CTA_API_KEY"]`,
		"/api/v1/systems/cta":          `"schedule_without":true`,
		"/api/v1/systems/metro-lisboa": `"unset":["METRO_LISBOA_CLIENT_ID"]`,
		"/api/v1/systems/mine":         `"unset":["CTA_API_KEY"],"schedule_without":true,"info_url":"https://`,
		"/api/v1/status":               `"keys":[{"name":"METRO_LISBOA_CLIENT_ID","set":false,"url":"https://`,
	} {
		_, _, body := get(t, h, path)
		if !strings.Contains(body, want) || strings.Contains(body, "secret-value") {
			t.Errorf("%s: %s, want %s", path, body, want)
		}
	}
	if _, _, body := get(t, h, "/api/v1/systems/metro-lisboa"); strings.Contains(body, "schedule_without") {
		t.Errorf("metro-lisboa has no timetable without its key: %s", body)
	}
}

// The answer names the variables that the new board needs.
func TestAddNamesUnsetVariables(t *testing.T) {
	t.Setenv("CTA_API_KEY", "")
	d := newDesk(t, changeSrc, named{})
	d.h.Set(state(t, changeSrc, map[string]transit.Provider{"bart": named{}, "cta": named{}}))
	if w := d.send("POST", "/boards", `{"system": "cta", "stop": "40380", "name": "work"}`, match(d.version())); w.Code != 201 || !strings.Contains(w.Body.String(), `"unset":["CTA_API_KEY"]`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestChangesAreLoggedByName(t *testing.T) {
	d := newDesk(t, changeSrc, named{})
	d.send("PATCH", "/settings", `{"values": {"clock.quiet_hours": "23:30-06:30"}}`, match(d.version()))
	if log := d.log.String(); !strings.Contains(log, "clock.quiet_hours") || strings.Contains(log, "23:30") {
		t.Errorf("the log should name the setting without its value: %s", log)
	}
}

// A system that the file describes itself is in no directory.
func TestAddFromASection(t *testing.T) {
	src := "[providers.town]\nstatic_url = \"https://example.org/g.zip\"\n" + changeSrc
	d := newDesk(t, src, named{})
	d.h.Set(state(t, src, map[string]transit.Provider{"bart": named{}, "town": named{}}))
	w := d.send("POST", "/boards", `{"system": "town", "stop": "MONT"}`, match(d.version()))
	want := src + "\n[[boards]]\nname = \"montgomery-st\"\nsystem = \"town\"\nstop = \"MONT\"  # Montgomery St\n"
	if diff := cmp.Diff(want, d.file()); w.Code != http.StatusCreated || diff != "" {
		t.Errorf("%d %s, file (-want +got):\n%s", w.Code, w.Body, diff)
	}

	d.write(changeSrc)
	if w := d.send("POST", "/boards", `{"system": "town", "stop": "MONT"}`, match(d.version())); w.Code != 422 || !strings.Contains(w.Body.String(), `"field":"system"`) || d.file() != changeSrc {
		t.Errorf("after the section went: %d %s", w.Code, w.Body)
	}
}

func TestChangesNeedAVersion(t *testing.T) {
	writes := map[string][3]string{
		"add": {"POST", "/boards", `{"system": "bart", "stop": "MONT"}`}, "change": {"PATCH", "/boards/home", `{"values": {"per_row": 2}}`},
		"remove": {"DELETE", "/boards/home", ""}, "settings": {"PATCH", "/settings", `{"values": {"clock.quiet_hours": "23:30-06:30"}}`},
	}
	for name, req := range writes {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, changeSrc, named{})
			old := d.version()
			for what, tt := range map[string]struct {
				change func(*http.Request)
				status int
			}{
				"none":      {nil, 428},
				"any":       {match("*"), 412},
				"another's": {match(`"0"`), 412},
				"a form":    {func(r *http.Request) { r.Header.Set("Content-Type", "text/plain"); match(old)(r) }, 415},
			} {
				if name == "remove" && what == "a form" {
					continue
				}
				if w := d.send(req[0], req[1], req[2], tt.change); w.Code != tt.status || d.file() != changeSrc {
					t.Errorf("version: %s: %d %s, want %d and the file left alone", what, w.Code, w.Body, tt.status)
				}
			}
			edited := changeSrc + "# by hand\n"
			d.write(edited)
			if w := d.send(req[0], req[1], req[2], match(old)); w.Code != 412 || d.file() != edited {
				t.Errorf("after an edit by hand: %d %s", w.Code, w.Body)
			}
			if w := d.send(req[0], req[1], req[2], match("W/"+d.version())); w.Code >= 300 {
				t.Errorf("a version that a proxy made weak: %d %s", w.Code, w.Body)
			}
		})
	}
}

func TestChangesTakeTurns(t *testing.T) {
	d := newDesk(t, changeSrc, named{})
	version := d.version()
	codes := make([]int, 8)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			codes[i] = d.send("PATCH", "/boards/home", `{"values": {"per_row": `+string(rune('1'+i))+`}}`, match(version)).Code
		})
	}
	wg.Wait()
	won := map[int]int{}
	for i, c := range codes {
		won[c]++
		if c == 200 && !strings.Contains(d.file(), "per_row = "+string(rune('1'+i))+"\n") {
			t.Errorf("%d won, but the file has\n%s", i+1, d.file())
		}
	}
	if won[200] != 1 || won[412] != 7 {
		t.Errorf("answers %v, want one 200 and seven 412", won)
	}
}

func TestChangesThatCannotBeSaved(t *testing.T) {
	for name, tt := range map[string]struct {
		src, want string
	}{
		"a mistake":         {changeSrc + "[[boards]\n", "has a mistake"},
		"a wrong value":     {strings.Replace(changeSrc, `"home"`, `"literal secret"`, 1), "has a mistake"},
		"boards on a line":  {"boards = [{ name = \"home\", system = \"bart\", stop = \"1\" }]\n", "[[boards]]"},
		"beside a mistake ": {"clock = 3\n" + changeSrc, "has a mistake"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, changeSrc, named{})
			d.write(tt.src)
			version := `"0"`
			if w := d.send("GET", "/config", "", nil); w.Code == http.StatusOK {
				version = w.Header().Get("ETag")
			}
			w := d.send("PATCH", "/boards/home", `{"values": {"per_row": 2}}`, match(version))
			if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), tt.want) || strings.Contains(w.Body.String(), "secret") || d.file() != tt.src {
				t.Errorf("%d %s, want 409 with %q and the file left alone", w.Code, w.Body, tt.want)
			}
		})
	}

	t.Run("no write access", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root writes anywhere")
		}
		d := newDesk(t, changeSrc, named{})
		dir := filepath.Dir(d.path)
		if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a folder needs its x bit
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // so that it can be removed
		w := d.send("GET", "/config", "", nil)
		if !strings.Contains(w.Body.String(), `"writable":false`) || !strings.Contains(w.Body.String(), `"home"`) {
			t.Errorf("config %s", w.Body)
		}
		if w = d.send("PATCH", "/boards/home", `{"values": {"per_row": 2}}`, match(w.Header().Get("ETag"))); w.Code != 403 || strings.Contains(w.Body.String(), dir) {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	})

	t.Run("adding to boards on a line", func(t *testing.T) {
		d := newDesk(t, changeSrc, named{})
		d.write("boards = [{ name = \"home\", system = \"bart\", stop = \"1\" }]\n[providers.bart]\n")
		w := d.send("POST", "/boards", `{"system": "bart", "stop": "MONT"}`, match(d.version()))
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "[[boards]]") {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	})

	t.Run("a file mounted alone", func(t *testing.T) {
		c := httpapi.Config{App: &app.App{ConfigPath: filepath.Join(t.TempDir(), "config.toml"), Now: func() time.Time { return now }}, Log: slog.New(slog.DiscardHandler)}
		c.Save = func(app.File, string) error { return &app.NotSavedError{Err: atomicfile.ErrMounted} }
		d := &desk{t: t, h: httpapi.New(c, state(t, "", nil))}
		w := d.send("PATCH", "/settings", `{"values": {"clock.url": "192.0.2.7"}}`, match(d.version()))
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Mount its folder") {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	})

	t.Run("a server that only shows", func(t *testing.T) {
		h, _ := handler(t, src, map[string]transit.Provider{"town": town{}, "down": town{}}, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/boards/home", nil))
		if w.Code != http.StatusForbidden {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	})
}

// The first board makes the file.
func TestAddTheFirstBoard(t *testing.T) {
	d := newDesk(t, "", named{})
	w := d.send("GET", "/config", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"boards":[]`) || !strings.Contains(w.Body.String(), `"writable":true`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if entries, _ := os.ReadDir(filepath.Dir(d.path)); len(entries) != 0 {
		t.Errorf("reading left %v behind", entries)
	}
	if w = d.send("PATCH", "/settings", `{"values": {"clock.url": "192.0.2.7"}}`, match(d.version())); w.Code != 200 || !strings.Contains(d.file(), "[clock]\nurl = \"192.0.2.7\"") {
		t.Errorf("%d %s, file\n%s", w.Code, w.Body, d.file())
	}
}

func TestConfig(t *testing.T) {
	d := newDesk(t, `show_timezone = true
[clock]
url = "http://me:literal-secret@clock.local"
password = "literal-secret"
[providers.bart]
api_key = "literal-secret"
[providers.town]
static_url = "https://example.org/g.zip"
[[boards]]
name = "home"
system = "town"
stop = "EMBR"
lines = ["1", "2"]
clock = { labels = { "A b" = "A" }, show = false }
[[boards]]
name = "both"
system = "bart"
per_row = 2
[[boards.stops]]
stop = "1"
walk_time = "4m"
[[boards.stops]]
stop = "2"
`, named{})
	w := d.send("GET", "/config", "", nil)
	if strings.Contains(w.Body.String(), "literal-secret") {
		t.Errorf("a secret in %s", w.Body)
	}
	var got struct {
		Boards   any
		Values   any
		Settings []struct {
			Key, Scope, Kind, Help, Locked string
			Default                        any
			Choices                        []string
			ClockOnly                      bool `json:"clock_only"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := parsed(t, `[
		{"name": "home", "editable": true, "sections": ["town"], "values": {"lines": ["1", "2"], "clock.labels": {"A b": "A"}, "clock.show": false},
		 "stops": [{"system": "town", "system_title": "town", "stop": "EMBR"}]},
		{"name": "both", "editable": true, "sections": ["bart"], "values": {"per_row": 2},
		 "stops": [{"system": "bart", "system_title": "BART", "stop": "1", "values": {"walk_time": "4m"}}, {"system": "bart", "system_title": "BART", "stop": "2", "values": {}}]}]`)
	if diff := cmp.Diff(want, got.Boards); diff != "" {
		t.Errorf("boards (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(parsed(t, `{"clock.url": "http://(hidden)@clock.local"}`), got.Values); diff != "" {
		t.Errorf("values (-want +got):\n%s", diff)
	}
	seen := map[string]bool{}
	for _, s := range got.Settings {
		seen[s.Scope+" "+s.Key] = true
		switch s.Key {
		case "clock.password", "clock.username", "stop", "system", "fallback.stop":
			t.Errorf("%s is offered", s.Key)
		case "clock.url":
			if s.Locked == "" {
				t.Error("the clock's address is not locked beside a login")
			}
		case "clock.layout":
			if s.Default != "departure" || len(s.Choices) != 3 || !s.ClockOnly || s.Kind != "text" || s.Help == "" {
				t.Errorf("layout: %+v", s)
			}
		}
	}
	for _, key := range []string{"file clock.timezone", "board clock.timezone", "stop lines", "file clock.url"} {
		if !seen[key] {
			t.Errorf("no setting %s", key)
		}
	}
}

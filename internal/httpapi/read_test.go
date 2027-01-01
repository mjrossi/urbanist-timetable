package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

const hallBoard = "[[boards]]\nname = \"hall\"\nsystem = \"bart\"\nstop = \"W\"\n"

// elsewhere is a desk whose boards are in text, not in a file.
func elsewhere(t *testing.T, text *string, key []byte) *desk {
	t.Helper()
	// Anything that looks for a file finds this folder.
	t.Chdir(t.TempDir())
	d := &desk{t: t}
	provs := map[string]transit.Provider{"bart": town{}}
	d.h = httpapi.New(httpapi.Config{
		App: &app.App{Now: func() time.Time { return now }}, Log: slog.New(slog.NewTextHandler(&d.log, nil)), VersionKey: key,
		Read: func(context.Context) (app.File, error) {
			return app.File{File: state(t, *text, provs).File, Text: *text, Exists: true}, nil
		},
		Save: func(f app.File, changed string) error {
			if f.Text != *text {
				return errors.New("not what was read")
			}
			*text = changed
			d.h.Set(state(t, changed, provs))
			return nil
		},
	}, state(t, *text, provs))
	return d
}

func TestReadsFromElsewhere(t *testing.T) {
	text := hallBoard
	d := elsewhere(t, &text, nil)
	if w := d.send(http.MethodGet, "/config", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"writable":true`) || !strings.Contains(w.Body.String(), `"hall"`) {
		t.Errorf("config: %d %s", w.Code, w.Body)
	}
	if w := d.send(http.MethodPost, "/boards", `{"system": "bart", "stop": "W", "name": "desk"}`, match(d.version())); w.Code != http.StatusCreated {
		t.Errorf("add: %d %s", w.Code, w.Body)
	}
	if !strings.HasPrefix(text, hallBoard) || !strings.Contains(text, `"desk"`) {
		t.Errorf("text is now %q", text)
	}
	if files, err := os.ReadDir("."); err != nil || len(files) > 0 {
		t.Errorf("made %v, %v", files, err)
	}
}

func TestReadOnlyFolderDoesNotMatter(t *testing.T) {
	text := hallBoard
	d := elsewhere(t, &text, nil)
	if err := os.Chmod(".", 0o500); err != nil { //nolint:gosec // a folder needs to be searchable
		t.Fatal(err)
	}
	if w := d.send(http.MethodGet, "/config", "", nil); !strings.Contains(w.Body.String(), `"writable":true`) {
		t.Errorf("config: %d %s", w.Code, w.Body)
	}
}

func TestReadFails(t *testing.T) {
	var log bytes.Buffer
	a := &app.App{Now: func() time.Time { return now }}
	failing := func(context.Context) (app.File, error) { return app.File{}, errors.New("database is locked") }
	d := &desk{t: t, h: httpapi.New(httpapi.Config{
		App: a, Log: slog.New(slog.NewTextHandler(&log, nil)), Read: failing, Save: func(app.File, string) error { return nil },
	}, state(t, hallBoard, map[string]transit.Provider{"bart": town{}}))}
	for _, w := range []*httptest.ResponseRecorder{
		d.send(http.MethodGet, "/config", "", nil),
		d.send(http.MethodDelete, "/boards/hall", "", match(`"x"`)),
	} {
		if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "file") || strings.Contains(w.Body.String(), "locked") {
			t.Errorf("%d %s, want 503 without the cause", w.Code, w.Body)
		}
	}
	if n := strings.Count(log.String(), "database is locked"); n != 2 {
		t.Errorf("the cause is logged %d times, want 2", n)
	}
}

func TestVersionKey(t *testing.T) {
	for name, tt := range map[string]struct {
		key  []byte
		want int
	}{"the same key": {[]byte("a key for a test"), http.StatusOK}, "none": {nil, http.StatusPreconditionFailed}} {
		t.Run(name, func(t *testing.T) {
			text := hallBoard
			version := elsewhere(t, &text, tt.key).version()
			w := elsewhere(t, &text, tt.key).send(http.MethodPatch, "/boards/hall", `{"values": {"per_row": 2}}`, match(version))
			if w.Code != tt.want {
				t.Errorf("%d %s, want %d", w.Code, w.Body, tt.want)
			}
		})
	}
	text := hallBoard
	if a, b := elsewhere(t, &text, []byte("one")).version(), elsewhere(t, &text, []byte("two")).version(); a == b {
		t.Error("the version does not depend on the key")
	}
}

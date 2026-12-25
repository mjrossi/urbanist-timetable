package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// oldConfig is demoConfig in the format of v0.11 and earlier.
var oldConfig = strings.Replace(demoConfig, "system = \"demo\"\nstop = \"s1\"\n",
	"active_hours = \"00:00-23:59\"\n[[boards.stops]]\nprovider = \"demo\"\nstop = \"s1\"\n", 1)

const oldFormatNote = "is written for v0.11 or earlier"

func TestOldFormatStillWorksWithAWarning(t *testing.T) {
	for _, args := range [][]string{{"departures"}, {"clock", "preview"}, {"config", "validate"}} {
		out, stderr, err := runCLIOut(t, oldConfig, args...)
		if err != nil || out == "" {
			t.Errorf("%q: output %q, err %v", args, out, err)
		}
		if strings.Count(stderr, oldFormatNote) != 1 || !strings.Contains(stderr, "`urbanist-timetable config tidy`") {
			t.Errorf("%q: stderr %q, want one warning that names config tidy", args, stderr)
		}
		if _, stderr, _ := runCLIOut(t, demoConfig, args...); stderr != "" {
			t.Errorf("%q on a new file: stderr %q", args, stderr)
		}
	}
}

// A clock whose container updates itself must keep running on its old file.
func TestClockRunsOnAnOldFile(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var once sync.Once
	pushed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		once.Do(func() { close(pushed); cancel() })
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(strings.Replace(oldConfig, "http://clock.local", srv.URL, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newRootCommand()
	var out, log bytes.Buffer
	cmd.Writer, cmd.ErrWriter = &out, &log
	err := cmd.Run(ctx, []string{"urbanist-timetable", "--config", path, "--cache-dir", "off", "--log-format", "text", "clock", "run"})
	select {
	case <-pushed:
	default:
		t.Errorf("nothing was pushed to the clock; err %v", err)
	}
	var notes []string
	for l := range strings.Lines(log.String()) {
		if strings.Contains(l, oldFormatNote) {
			notes = append(notes, l)
		}
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "level=WARN") {
		t.Errorf("log lines about the format: %q, want one warning", notes)
	}
}

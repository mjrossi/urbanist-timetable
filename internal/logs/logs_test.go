package logs_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func TestNew(t *testing.T) {
	for name, tt := range map[string]struct {
		json bool
		want string
	}{
		"json": {true, `"msg":"x","board":"home","took":"1m30s","err":"fetch: no"}`},
		"text": {false, `msg=x board=home took=1m30s err="fetch: no"`},
	} {
		t.Run(name, func(t *testing.T) {
			var b bytes.Buffer
			log := logs.New(&b, tt.json, slog.LevelInfo)
			log.Debug("hidden")
			log.Info("x", logs.Board("home"), slog.Duration("took", 90*time.Second), logs.Err(errors.New("fetch: no")))
			if got := strings.TrimSpace(b.String()); !strings.HasSuffix(got, tt.want) || strings.Contains(got, "hidden") {
				t.Errorf("line %s, want it to end %s", got, tt.want)
			}
		})
	}
}

func TestErrHasItsProblems(t *testing.T) {
	var b bytes.Buffer
	p := &transit.Problem{Status: http.StatusForbidden, Title: "Forbidden", Instance: "https://a.example/x"}
	logs.New(&b, false, slog.LevelInfo).Info("x", logs.Err(fmt.Errorf("fetch: %w", p)))
	if got := b.String(); !strings.Contains(got, "problems.0.status=403") || !strings.Contains(got, "err=") {
		t.Errorf("line %s", got)
	}
}

func TestLasting(t *testing.T) {
	var l logs.Lasting
	for i, step := range []struct {
		key, problem string
		want         bool
	}{
		{"a", "", false},
		{"a", "down", true},
		{"a", "down", false},
		{"b", "down", true},
		{"a", "slow", true},
		{"a", "", true},
		{"a", "", false},
		{"b", "down", false},
	} {
		if got := l.Changed(step.key, step.problem); got != step.want {
			t.Errorf("step %d: Changed(%q, %q) = %v", i, step.key, step.problem, got)
		}
	}
}

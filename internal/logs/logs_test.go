package logs_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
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
	down, slow := errors.New("down"), errors.New("slow")
	for i, step := range []struct {
		key     string
		problem error
		want    bool
	}{
		{"a", nil, false},
		{"a", down, true},
		{"a", down, false},
		{"b", down, true},
		{"a", slow, true},
		{"a", nil, true},
		{"a", nil, false},
		{"b", down, false},
		{"c", errors.New("read tcp 192.0.2.7:51234->198.51.100.1:443: connection reset by peer"), true},
		{"c", errors.New("read tcp 192.0.2.7:51240->198.51.100.1:443: connection reset by peer"), false},
		{"c", errors.New("read tcp 192.0.2.7:51240->198.51.100.1:443: i/o timeout"), true},
	} {
		if got := l.Changed(step.key, step.problem); got != step.want {
			t.Errorf("step %d: Changed(%q, %v) = %v", i, step.key, step.problem, got)
		}
	}
}

func TestLastingStaysSmall(t *testing.T) {
	var l logs.Lasting
	down := errors.New("down")
	for i := range 501 {
		l.Changed(strconv.Itoa(i), down)
	}
	again := 0
	for i := range 501 {
		if l.Changed(strconv.Itoa(i), nil) {
			again++
		}
	}
	if again != 500 {
		t.Errorf("%d problems were remembered, want 500", again)
	}
}

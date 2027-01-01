// Package logs is what the program's log lines share: the format, the names of
// their fields, and telling a lasting problem once.
package logs

import (
	"io"
	"log/slog"
	"strconv"
	"sync"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// New returns a logger that writes JSON or text lines to w, with durations as
// "1m30s" in both.
func New(w io.Writer, json bool, level slog.Leveler) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level, ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Value.Kind() == slog.KindDuration {
			a.Value = slog.StringValue(a.Value.Duration().String())
		}
		return a
	}}
	if json {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// Part is the part of a program that does several things: "clock" or "web".
func Part(name string) slog.Attr { return slog.String("part", name) }

// Board is a board's name.
func Board(name string) slog.Attr { return slog.String("board", name) }

// System is a system, as the configuration names it.
func System(name string) slog.Attr { return slog.String("system", name) }

// Stop is a stop with its system, such as "bart:EMBR".
func Stop(name string) slog.Attr { return slog.String("stop", name) }

// Err is err, with the fields of the upstream problems in it under "problems",
// so that a search can match a status or a host without parsing the message.
func Err(err error) slog.Attr {
	attrs := []any{slog.Any("err", err)}
	var problems []any
	for i, p := range transit.Problems(err) {
		problems = append(problems, slog.Any(strconv.Itoa(i), p))
	}
	if len(problems) > 0 {
		attrs = append(attrs, slog.Group("problems", problems...))
	}
	// A group without a name adds its fields to the line itself.
	return slog.Group("", attrs...)
}

// maxLasting bounds a Lasting, whose keys can come from visitors.
const maxLasting = 500

// Lasting remembers problems, so that one which lasts is logged when it starts,
// changes and ends, not each time it is seen. The zero value is ready.
type Lasting struct {
	mu   sync.Mutex
	seen map[string]string
}

// Changed reports whether the problem of key differs from the last one given.
// An empty problem means that there is none.
func (l *Lasting) Changed(key, problem string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen[key] == problem {
		return false
	}
	if problem == "" {
		delete(l.seen, key)
		return true
	}
	if l.seen == nil || len(l.seen) >= maxLasting {
		l.seen = map[string]string{}
	}
	l.seen[key] = problem
	return true
}

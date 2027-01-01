package hosting

import (
	"context"
	"log/slog"
	"regexp"
	"slices"
)

// private is a log that does not tell where somebody waits.
type private struct{ slog.Handler }

var untold = []string{"board", "stop", "stops", "path", "request"}

// stopIn finds a stop in the text of an error, as package fetch and the
// providers write it.
var stopIn = regexp.MustCompile(`(unknown stop) "(?:[^"\\]|\\.)*"|\b(stop) [^:("]*(?:\([^)]*\))?(:)`)

func (p private) Handle(ctx context.Context, r slog.Record) error {
	kept := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		kept.AddAttrs(tell([]slog.Attr{a})...)
		return true
	})
	return p.Handler.Handle(ctx, kept)
}

func (p private) WithAttrs(attrs []slog.Attr) slog.Handler {
	return private{p.Handler.WithAttrs(tell(attrs))}
}

func (p private) WithGroup(name string) slog.Handler { return private{p.Handler.WithGroup(name)} }

// tell is what may be told of attrs.
func tell(attrs []slog.Attr) []slog.Attr {
	var out []slog.Attr
	for _, a := range attrs {
		if slices.Contains(untold, a.Key) {
			continue
		}
		a.Value = a.Value.Resolve()
		switch a.Value.Kind() {
		case slog.KindGroup:
			a.Value = slog.GroupValue(tell(a.Value.Group())...)
		case slog.KindAny:
			if err, ok := a.Value.Any().(error); ok {
				a.Value = slog.StringValue(stopIn.ReplaceAllString(err.Error(), "$1$2$3"))
			}
		default:
		}
		out = append(out, a)
	}
	return out
}

package hosting

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// PrivateLog returns a logger that writes to l without telling where somebody
// waits.
func PrivateLog(l *slog.Logger) *slog.Logger { return slog.New(private{l.Handler()}) }

type private struct{ slog.Handler }

// untold are fields that can name a board or a stop. A server's own words, the
// detail, can repeat what it was asked.
var untold = []string{"board", "stop", "stops", "path", "request", "detail"}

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
		// An error that has fields is told by them.
		a.Value = a.Value.Resolve()
		switch a.Value.Kind() {
		case slog.KindGroup:
			a.Value = slog.GroupValue(tell(a.Value.Group())...)
		case slog.KindAny:
			if err, ok := a.Value.Any().(error); ok {
				a.Value = slog.StringValue(cause(err))
			}
		case slog.KindString:
			if a.Key == "instance" || a.Key == "requested" {
				a.Value = slog.StringValue(hostOf(a.Value.String()))
			}
		default:
		}
		out = append(out, a)
	}
	return out
}

var (
	quoted  = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	address = regexp.MustCompile(`https?://[^\s"]+`)
)

// cause tells what err began with, and the hosts it names. What wraps an error
// says what was being done, and so names boards and stops as people wrote them.
func cause(err error) string {
	var causes, hosts []string
	add := func(to *[]string, s string) {
		if s != "" && !slices.Contains(*to, s) {
			*to = append(*to, s)
		}
	}
	var walk func(error)
	walk = func(err error) {
		var inner []error
		if many, ok := err.(interface{ Unwrap() []error }); ok {
			inner = many.Unwrap()
		} else if one := errors.Unwrap(err); one != nil {
			inner = []error{one}
		}
		for _, e := range inner {
			walk(e)
		}
		if len(inner) == 0 && err != nil {
			add(&causes, leaf(err))
		}
	}
	walk(err)
	for _, a := range address.FindAllString(err.Error(), -1) {
		add(&hosts, hostOf(a))
	}
	text := strings.Join(causes, "; ")
	if len(hosts) > 0 {
		text = strings.Join(hosts, ", ") + ": " + text
	}
	return text
}

func leaf(err error) string {
	if v, ok := err.(slog.LogValuer); ok {
		for _, a := range v.LogValue().Resolve().Group() {
			if a.Key == "title" {
				return a.Value.String()
			}
		}
	}
	return address.ReplaceAllString(quoted.ReplaceAllString(err.Error(), "…"), "…")
}

func hostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

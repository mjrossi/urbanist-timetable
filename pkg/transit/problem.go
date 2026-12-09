package transit

import (
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Problem is an upstream server's refusal or failure, with the fields of
// RFC 9457 problem details, so outputs can explain it without parsing
// error text. Providers wrap it in their errors; find it with
// errors.AsType.
//
// Its type is always "about:blank", which RFC 9457 lets a document leave
// out: a problem here is described by its HTTP status alone, and nothing
// would read a type URI. For that type the RFC asks that Title be the
// status's phrase, so what is particular to the source goes in Detail and
// Hint.
type Problem struct {
	// Status is the HTTP status code.
	Status int
	// Title is the status's phrase, such as "Forbidden".
	Title string
	// Detail is what the source said or meant, such as "app_key is not
	// valid", or empty.
	Detail string
	// Instance is the URL asked, without credentials, query or fragment,
	// which can hold keys.
	Instance string
	// Hint is what may fix the problem, such as "check api_key", or empty.
	Hint string
	// Retryable is set when the same request may succeed later, as after a
	// rate limit or a server error.
	Retryable bool
}

// NewProblem describes resp, a response other than success, with a hint
// for statuses whose cause is usually the same. Providers that know more
// replace Detail and Hint.
func NewProblem(resp *http.Response) *Problem {
	code := resp.StatusCode
	p := &Problem{
		Status:    code,
		Title:     http.StatusText(code),
		Retryable: code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500,
	}
	if p.Title == "" {
		p.Title = strings.TrimSpace(strings.TrimPrefix(resp.Status, strconv.Itoa(code)))
	}
	if resp.Request != nil && resp.Request.URL != nil {
		u := *resp.Request.URL
		u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
		p.Instance = u.String()
	}
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		p.Hint = "check the key and headers the source needs"
	case code == http.StatusNotFound:
		p.Hint = "check the configured URL"
	case code == http.StatusTooManyRequests:
		p.Hint = "wait, or raise refresh_interval"
	case p.Retryable:
		p.Hint = "this is usually temporary; try again later"
	}
	return p
}

// Error is the status and Detail, such as "403 Forbidden" or "429 Too
// Many Requests: app_key is not valid". It leaves out Hint, which a
// display shows apart from the error.
func (p *Problem) Error() string {
	s := strconv.Itoa(p.Status) + " " + p.Title
	if p.Detail != "" {
		s += ": " + p.Detail
	}
	return s
}

// Host is the host name in Instance, or "the server" if it has none.
func (p *Problem) Host() string {
	if u, err := url.Parse(p.Instance); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "the server"
}

// Sentence tells the problem in plain words, with its hint, such as
// "feeds.example.org refused access (403 Forbidden). Check the key and
// headers the source needs." Detail and Title can hold server text, which
// a terminal must clean.
func (p *Problem) Sentence() string {
	status := strconv.Itoa(p.Status) + " " + p.Title
	var s string
	if p.Detail != "" {
		s = p.Host() + " answered " + status + ": " + p.Detail + "."
	} else {
		s = p.Host() + " " + p.verb() + " (" + status + ")."
	}
	if p.Hint != "" {
		r := []rune(p.Hint)
		s += " " + string(unicode.ToUpper(r[0])) + string(r[1:]) + "."
	}
	return s
}

func (p *Problem) verb() string {
	switch c := p.Status; {
	case c == http.StatusUnauthorized:
		return "needs valid credentials"
	case c == http.StatusForbidden:
		return "refused access"
	case c == http.StatusNotFound:
		return "has nothing at that address"
	case c == http.StatusRequestTimeout || c == http.StatusGatewayTimeout:
		return "timed out"
	case c == http.StatusTooManyRequests:
		return "is limiting requests"
	case c == http.StatusServiceUnavailable:
		return "is unavailable"
	case c >= 500:
		return "had a server error"
	case c >= 400:
		return "rejected the request"
	}
	return "answered"
}

// Problems returns every distinct Problem in err's tree, in order.
// errors.AsType would find only the first, and a provider joins the
// failures of its feeds.
func Problems(err error) []*Problem {
	var out []*Problem
	var walk func(error)
	walk = func(err error) {
		switch e := err.(type) { //nolint:errorlint // walks every branch of the tree, which errors.As cannot
		case nil:
		case *Problem:
			if !slices.ContainsFunc(out, func(p *Problem) bool { return *p == *e }) {
				out = append(out, e)
			}
		case interface{ Unwrap() error }:
			walk(e.Unwrap())
		case interface{ Unwrap() []error }:
			for _, err := range e.Unwrap() {
				walk(err)
			}
		}
	}
	walk(err)
	return out
}

// LogValue logs the problem's fields as a group.
func (p *Problem) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.Int("status", p.Status),
		slog.String("title", p.Title),
		slog.String("instance", p.Instance),
		slog.Bool("retryable", p.Retryable),
	}
	if p.Detail != "" {
		attrs = append(attrs, slog.String("detail", p.Detail))
	}
	if p.Hint != "" {
		attrs = append(attrs, slog.String("hint", p.Hint))
	}
	return slog.GroupValue(attrs...)
}

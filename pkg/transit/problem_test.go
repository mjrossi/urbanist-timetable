package transit_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func response(t *testing.T, code int, status, rawURL string) *http.Response {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	if status == "" {
		status = fmt.Sprintf("%d %s", code, http.StatusText(code))
	}
	return &http.Response{StatusCode: code, Status: status, Request: &http.Request{URL: u}}
}

func TestNewProblem(t *testing.T) {
	const feed = "https://feeds.example.org/rt/trips"
	tests := map[string]struct {
		code   int
		status string
		url    string
		want   transit.Problem
	}{
		"unauthorized": {code: 401, url: feed, want: transit.Problem{Status: 401, Title: "Unauthorized", Instance: feed, Hint: "check the key and headers the source needs"}},
		"forbidden":    {code: 403, url: feed, want: transit.Problem{Status: 403, Title: "Forbidden", Instance: feed, Hint: "check the key and headers the source needs"}},
		"not found":    {code: 404, url: feed, want: transit.Problem{Status: 404, Title: "Not Found", Instance: feed, Hint: "check the configured URL"}},
		"timeout":      {code: 408, url: feed, want: transit.Problem{Status: 408, Title: "Request Timeout", Instance: feed, Hint: "this is usually temporary; try again later", Retryable: true}},
		"rate limit":   {code: 429, url: feed, want: transit.Problem{Status: 429, Title: "Too Many Requests", Instance: feed, Hint: "wait before trying again", Retryable: true}},
		"server error": {code: 500, url: feed, want: transit.Problem{Status: 500, Title: "Internal Server Error", Instance: feed, Hint: "this is usually temporary; try again later", Retryable: true}},
		"unavailable":  {code: 503, url: feed, want: transit.Problem{Status: 503, Title: "Service Unavailable", Instance: feed, Hint: "this is usually temporary; try again later", Retryable: true}},
		"other 4xx":    {code: 410, url: feed, want: transit.Problem{Status: 410, Title: "Gone", Instance: feed}},
		"unknown code": {code: 499, status: "499 Client Went Away", url: feed, want: transit.Problem{Status: 499, Title: "Client Went Away", Instance: feed}},
		"keys dropped": {
			code: 403, url: "https://user:pass@feeds.example.org/rt/trips?api_key=SECRET#frag",
			want: transit.Problem{Status: 403, Title: "Forbidden", Instance: feed, Hint: "check the key and headers the source needs"},
		},
		"empty query dropped": {code: 410, url: feed + "?", want: transit.Problem{Status: 410, Title: "Gone", Instance: feed}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got := transit.NewProblem(response(t, tt.code, tt.status, tt.url))
			if diff := cmp.Diff(tt.want, *got); diff != "" {
				t.Errorf("NewProblem (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNewProblemAfterRedirects(t *testing.T) {
	// Each request after a redirect points back at the response that caused it.
	hop := func(rawURL string, from *http.Request) *http.Request {
		u, err := url.Parse(rawURL)
		if err != nil {
			t.Fatal(err)
		}
		r := &http.Request{URL: u}
		if from != nil {
			r.Response = &http.Response{StatusCode: http.StatusFound, Request: from}
		}
		return r
	}
	tests := map[string]struct {
		chain         []string
		wantInstance  string
		wantRequested string
	}{
		"no redirect": {
			chain:        []string{"https://feeds.example.org/rt?key=SECRET"},
			wantInstance: "https://feeds.example.org/rt",
		},
		"two hops": {
			chain:         []string{"https://feeds.example.org/rt?key=SECRET", "https://mid.example.net/a", "https://cdn.example.net/b?sig=SECRET#x"},
			wantInstance:  "https://cdn.example.net/b",
			wantRequested: "https://feeds.example.org/rt",
		},
		"only the query changed": {
			chain:        []string{"https://feeds.example.org/rt?key=SECRET", "https://feeds.example.org/rt?key=OTHER"},
			wantInstance: "https://feeds.example.org/rt",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var req *http.Request
			for _, u := range tt.chain {
				req = hop(u, req)
			}
			p := transit.NewProblem(&http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Request: req})
			if p.Instance != tt.wantInstance || p.Requested != tt.wantRequested {
				t.Errorf("Instance %q, Requested %q; want %q, %q", p.Instance, p.Requested, tt.wantInstance, tt.wantRequested)
			}
		})
	}
}

func TestNewProblemWithoutRequest(t *testing.T) {
	p := transit.NewProblem(&http.Response{StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway"})
	if p.Instance != "" || p.Host() != "the server" {
		t.Errorf("Instance %q, Host %q; want none and \"the server\"", p.Instance, p.Host())
	}
}

func TestProblemText(t *testing.T) {
	const instance = "https://feeds.example.org/rt/trips"
	tests := map[string]struct {
		p                   transit.Problem
		wantErr, wantPhrase string
	}{
		"forbidden with hint": {
			p:          transit.Problem{Status: 403, Title: "Forbidden", Instance: instance, Hint: "check the key and headers the source needs"},
			wantErr:    "403 Forbidden",
			wantPhrase: "feeds.example.org refused access (403 Forbidden). Check the key and headers the source needs.",
		},
		"detail": {
			p:          transit.Problem{Status: 429, Title: "Too Many Requests", Instance: instance, Detail: "app_key is not valid", Hint: "check app_key"},
			wantErr:    "429 Too Many Requests: app_key is not valid",
			wantPhrase: "feeds.example.org answered 429 Too Many Requests: app_key is not valid. Check app_key.",
		},
		"no hint": {
			p:          transit.Problem{Status: 410, Title: "Gone", Instance: instance},
			wantErr:    "410 Gone",
			wantPhrase: "feeds.example.org rejected the request (410 Gone).",
		},
		"unauthorized": {p: transit.Problem{Status: 401, Title: "Unauthorized", Instance: instance}, wantErr: "401 Unauthorized", wantPhrase: "feeds.example.org needs valid credentials (401 Unauthorized)."},
		"not found":    {p: transit.Problem{Status: 404, Title: "Not Found", Instance: instance}, wantErr: "404 Not Found", wantPhrase: "feeds.example.org has nothing at that address (404 Not Found)."},
		"gateway":      {p: transit.Problem{Status: 504, Title: "Gateway Timeout", Instance: instance}, wantErr: "504 Gateway Timeout", wantPhrase: "feeds.example.org timed out (504 Gateway Timeout)."},
		"rate limit":   {p: transit.Problem{Status: 429, Title: "Too Many Requests", Instance: instance}, wantErr: "429 Too Many Requests", wantPhrase: "feeds.example.org is limiting requests (429 Too Many Requests)."},
		"unavailable":  {p: transit.Problem{Status: 503, Title: "Service Unavailable", Instance: instance}, wantErr: "503 Service Unavailable", wantPhrase: "feeds.example.org is unavailable (503 Service Unavailable)."},
		"server error": {p: transit.Problem{Status: 502, Title: "Bad Gateway", Instance: instance}, wantErr: "502 Bad Gateway", wantPhrase: "feeds.example.org had a server error (502 Bad Gateway)."},
		"no instance":  {p: transit.Problem{Status: 302, Title: "Found"}, wantErr: "302 Found", wantPhrase: "the server answered (302 Found)."},
		"redirected": {
			p:          transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://cdn.example.net/b", Requested: instance},
			wantErr:    "403 Forbidden",
			wantPhrase: "cdn.example.net, redirected from feeds.example.org, refused access (403 Forbidden).",
		},
		"redirected on the same host": {
			p:          transit.Problem{Status: 404, Title: "Not Found", Instance: instance + "/v2", Requested: instance},
			wantErr:    "404 Not Found",
			wantPhrase: "feeds.example.org has nothing at that address (404 Not Found).",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := tt.p.Error(); got != tt.wantErr {
				t.Errorf("Error() = %q, want %q", got, tt.wantErr)
			}
			if got := tt.p.Sentence(); got != tt.wantPhrase {
				t.Errorf("Sentence() = %q, want %q", got, tt.wantPhrase)
			}
		})
	}
}

func TestProblems(t *testing.T) {
	a := &transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://a.example/x"}
	b := &transit.Problem{Status: 503, Title: "Service Unavailable", Instance: "https://b.example/x"}
	same := *a
	tests := map[string]struct {
		err  error
		want []*transit.Problem
	}{
		"nil":         {err: nil},
		"plain":       {err: errors.New("timeout")},
		"wrapped":     {err: fmt.Errorf("gtfsrt: GET x: %w", a), want: []*transit.Problem{a}},
		"partial":     {err: &transit.PartialError{Err: errors.Join(fmt.Errorf("x: %w", a), errors.New("decode"), b)}, want: []*transit.Problem{a, b}},
		"repeated":    {err: errors.Join(a, &same), want: []*transit.Problem{a}},
		"nested join": {err: fmt.Errorf("stop: %w", errors.Join(errors.Join(b), a)), want: []*transit.Problem{b, a}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, transit.Problems(tt.err)); diff != "" {
				t.Errorf("Problems (-want +got):\n%s", diff)
			}
		})
	}
}

func TestProblemLogValue(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}))
	log.Info("x", slog.Any("problem", &transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://a.example/x", Hint: "check api_key"}))
	want := `level=INFO msg=x problem.status=403 problem.title=Forbidden problem.instance=https://a.example/x problem.retryable=false problem.hint="check api_key"`
	if got := strings.TrimSpace(out.String()); got != want {
		t.Errorf("log = %s\nwant  %s", got, want)
	}
}

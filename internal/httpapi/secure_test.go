package httpapi_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
)

func secured(t *testing.T, a httpapi.Access) http.Handler {
	t.Helper()
	h, err := httpapi.Secure(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }), a)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestSecure(t *testing.T) {
	open := httpapi.Access{PublicURLs: []string{"https://timetable.example.org/", "http://nas.example.org:8080"}}
	locked := httpapi.Access{Password: "test-pass"}
	auth := func(user, pass string) func(*http.Request) {
		return func(r *http.Request) { r.SetBasicAuth(user, pass) }
	}
	from := func(site string) func(*http.Request) {
		return func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", site)
			r.Header.Set("Origin", "https://evil.example")
		}
	}
	tests := map[string]struct {
		access       httpapi.Access
		method, host string
		path         string
		change       func(*http.Request)
		want         int
	}{
		"localhost":                       {open, "GET", "localhost:8080", "/", nil, 200},
		"localhost in capitals":           {open, "GET", "LOCALHOST:8080", "/", nil, 200},
		"loopback":                        {open, "GET", "127.0.0.1", "/", nil, 200},
		"IPv6":                            {open, "GET", "[::1]:8080", "/", nil, 200},
		"IPv6 without a port":             {open, "GET", "[::1]", "/", nil, 200},
		"home network":                    {open, "GET", "192.0.2.7:8080", "/", nil, 200},
		"public URL":                      {open, "GET", "timetable.example.org", "/", nil, 200},
		"public URL, with its port":       {open, "GET", "nas.example.org:8080", "/", nil, 200},
		"another site's name":             {open, "GET", "evil.example", "/", nil, 421},
		"a name that is not set":          {open, "GET", "nas:8080", "/", nil, 421},
		"a name that starts like ours":    {open, "GET", "timetable.example.org.evil.example", "/", nil, 421},
		"a name that looks like loopback": {open, "GET", "127.0.0.1.evil.example", "/", nil, 421},
		"no host":                         {open, "GET", "", "/", nil, 421},
		"a change from another site":      {open, "POST", "localhost:8080", "/", from("cross-site"), 403},
		"a change from the page":          {open, "POST", "localhost:8080", "/", from("same-origin"), 200},
		"a search from another site":      {open, "GET", "localhost:8080", "/api/v1/agencies", from("cross-site"), 403},
		"a search from the page":          {open, "GET", "localhost:8080", "/api/v1/agencies", from("same-origin"), 200},
		"a link from another site":        {open, "GET", "localhost:8080", "/find", from("cross-site"), 200},
		"no password":                     {locked, "GET", "localhost", "/", nil, 401},
		"a wrong password":                {locked, "GET", "localhost", "/", auth("me", "test-pas"), 401},
		"the password":                    {locked, "GET", "localhost", "/", auth("anyone", "test-pass"), 200},
		"the health check":                {locked, "GET", "localhost", "/healthz", nil, 200},
		"the health check, elsewhere":     {locked, "GET", "evil.example", "/healthz", nil, 421},
		"near the health check":           {locked, "GET", "localhost", "/healthz/", nil, 401},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil)
			r.Host = tt.host
			if tt.change != nil {
				tt.change(r)
			}
			w := httptest.NewRecorder()
			secured(t, tt.access).ServeHTTP(w, r)
			if w.Code != tt.want {
				t.Errorf("status %d, want %d", w.Code, tt.want)
			}
			if tt.want == http.StatusMisdirectedRequest && !strings.Contains(w.Body.String(), "TIMETABLE_PUBLIC_URL") {
				t.Errorf("body %q does not say what to set", w.Body)
			}
			if tt.method == "POST" && tt.want == http.StatusForbidden &&
				(w.Header().Get("Content-Type") != "application/problem+json" || !strings.Contains(w.Body.String(), "TIMETABLE_PUBLIC_URL")) {
				t.Errorf("%s %q does not tell the page what to set", w.Header().Get("Content-Type"), w.Body)
			}
			if got := w.Header().Get("WWW-Authenticate") != ""; got != (tt.want == http.StatusUnauthorized) {
				t.Errorf("asks for a password: %v", got)
			}
			for k, want := range map[string]string{
				"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
				"X-Content-Type-Options":  "nosniff",
				"Referrer-Policy":         "no-referrer",
			} {
				if got := w.Header().Get(k); got != want {
					t.Errorf("%s = %q", k, got)
				}
			}
		})
	}
}

func TestSecureRefusesPublicURLs(t *testing.T) {
	for _, u := range []string{"timetable.example.org", "ftp://timetable.example.org", "https://", "https://timetable.example.org/path", "https://me:secret@timetable.example.org", "https://x.example.org?a=b"} {
		_, err := httpapi.Secure(http.NotFoundHandler(), httpapi.Access{PublicURLs: []string{u}})
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: err = %v", u, err)
		}
	}
}

func TestWrongPasswordsAreLogged(t *testing.T) {
	var log bytes.Buffer
	h := secured(t, httpapi.Access{Password: "test-pass", Log: slog.New(slog.NewTextHandler(&log, nil))})
	ask := func(password string) {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost/", nil)
		if password != "" {
			r.SetBasicAuth("me", password)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	ask("")
	ask("test-pass")
	if log.Len() != 0 {
		t.Errorf("logged without a wrong password: %s", log.String())
	}
	for range 3 {
		ask("guess-one")
	}
	if got := log.String(); strings.Count(got, "wrong password") != 1 || !strings.Contains(got, "from=192.0.2.1") || strings.Contains(got, "guess") {
		t.Errorf("three guesses in a minute: %s, want one line without them", got)
	}
}

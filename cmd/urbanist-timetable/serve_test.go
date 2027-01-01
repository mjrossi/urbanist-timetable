package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urfave/cli/v3"
)

// syncBuffer is a log that a test reads while the server writes it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

var servingAt = regexp.MustCompile(`http://[0-9.\[\]:]+`)

// startServe runs serve with src, or without a file when it is empty, and
// returns its address, its log and a function that stops it.
func startServe(t *testing.T, src string, args ...string) (address string, log *syncBuffer, stop func() error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if src != "" {
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TIMETABLE_CONFIG", path)
	if os.Getenv("TIMETABLE_LISTEN") == "" {
		t.Setenv("TIMETABLE_LISTEN", "127.0.0.1:0")
	}
	log = &syncBuffer{}
	cmd := newRootCommand()
	cmd.Writer, cmd.ErrWriter = io.Discard, log
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- cmd.Run(ctx, append([]string{"urbanist-timetable", "--cache-dir", "off", "--log-format", "text", "serve"}, args...))
	}()
	stop = sync.OnceValue(func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(20 * time.Second):
			return errors.New("did not stop")
		}
	})
	t.Cleanup(func() { _ = stop() })
	for range 500 {
		if address = servingAt.FindString(log.String()); address != "" {
			return address, log, stop
		}
		select {
		case err := <-done:
			t.Fatalf("stopped at once: %v\n%s", err, log)
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatalf("no address in the log:\n%s", log)
	return "", nil, nil
}

// webConfig has boards, and no clock.
const webConfig = `
[providers.demo]
[[providers.demo.lines]]
id = "azul"
headsign = "Reboleira"
headway = "6m"
realtime = true
[[boards]]
name = "metro"
system = "demo"
stop = "s1"
`

func fetchPage(t *testing.T, address string, change func(*http.Request)) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func TestServeWithoutAFile(t *testing.T) {
	at, _, stop := startServe(t, "")
	for path, want := range map[string]string{
		"/": "<!doctype html>", "/find": "<!doctype html>", "/healthz": "ok",
		"/api/v1/departures": `"configured":false`, "/api/v1/systems": `"id":"bart"`,
	} {
		if code, body := fetchPage(t, at+path, nil); code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%s: %d %.200s", path, code, body)
		}
	}
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
}

func TestServeWithAMistakeInTheFile(t *testing.T) {
	at, log, _ := startServe(t, "[[boards]\n")
	if code, body := fetchPage(t, at+"/api/v1/departures", nil); code != http.StatusOK || !strings.Contains(body, "The configuration file has a mistake") {
		t.Errorf("%d %s", code, body)
	}
	if !strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("log:\n%s", log)
	}
}

func TestServeReadsItsEnvironment(t *testing.T) {
	t.Setenv("TIMETABLE_PUBLIC_URL", "https://timetable.example.org, https://other.example.org")
	t.Setenv("TIMETABLE_WEB_PASSWORD", "test-pass")
	at, log, _ := startServe(t, webConfig)
	as := func(host, password string) func(*http.Request) {
		return func(r *http.Request) {
			r.Host = host
			if password != "" {
				r.SetBasicAuth("me", password)
			}
		}
	}
	for name, tt := range map[string]struct {
		change func(*http.Request)
		want   int
	}{
		"public URL":    {as("other.example.org", "test-pass"), 200},
		"no password":   {as("timetable.example.org", ""), 401},
		"unknown host":  {as("nas", "test-pass"), 421},
		"by IP address": {as("192.0.2.7:8080", "test-pass"), 200},
	} {
		if code, _ := fetchPage(t, at+"/", tt.change); code != tt.want {
			t.Errorf("%s: %d, want %d", name, code, tt.want)
		}
	}
	if strings.Contains(log.String(), "test-pass") {
		t.Error("the password is in the log")
	}
}

func TestServeRunsTheClock(t *testing.T) {
	pushed := make(chan string, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { pushed <- r.URL.Path }))
	defer srv.Close()
	state := filepath.Join(t.TempDir(), "state.json")
	at, log, stop := startServe(t, "[clock]\nurl = \""+srv.URL+"\"\n"+webConfig, "--state", state)
	select {
	case <-pushed:
	case <-time.After(10 * time.Second):
		t.Fatalf("nothing was pushed\n%s", log)
	}
	if code, body := fetchPage(t, at+"/api/v1/departures", nil); code != http.StatusOK || !strings.Contains(body, `"live":`) {
		t.Errorf("%d %s", code, body)
	}
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
	if !strings.Contains(log.String(), "msg=stopped") {
		t.Errorf("did not wait for the clock:\n%s", log)
	}
}

func TestServeWithoutTheClocksKey(t *testing.T) {
	var pushes sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { pushes.Store(r.URL.Path, true) }))
	defer srv.Close()
	at, log, _ := startServe(t, "[clock]\nurl = \""+srv.URL+"\"\npassword = \"${TT_CLOCK_PASSWORD}\"\n"+webConfig)
	if code, body := fetchPage(t, at+"/api/v1/departures", nil); code != http.StatusOK || !strings.Contains(body, `"live":`) {
		t.Errorf("%d %s", code, body)
	}
	if s := log.String(); !strings.Contains(s, "the clock is not started") || !strings.Contains(s, "TT_CLOCK_PASSWORD") {
		t.Errorf("log:\n%s", s)
	}
	pushes.Range(func(k, _ any) bool { t.Errorf("pushed to %v", k); return true })
}

func TestServeOnAPortInUse(t *testing.T) {
	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, err = runCLI(t, webConfig, "serve", "--listen", l.Addr().String())
	if err == nil || !strings.Contains(err.Error(), l.Addr().String()) || !strings.Contains(err.Error(), "--listen") {
		t.Errorf("err = %v", err)
	}
}

func TestServeWithAnEmptyListenVariable(t *testing.T) {
	t.Setenv("TIMETABLE_LISTEN", "")
	cmd := serveCommand()
	var got string
	cmd.Action = func(_ context.Context, c *cli.Command) error {
		got = listenAddress(c)
		return nil
	}
	if err := cmd.Run(t.Context(), []string{"serve"}); err != nil || got != defaultListen {
		t.Errorf("listens on %q, err %v; want %q", got, err, defaultListen)
	}
}

func TestServeRefusesABadPublicURL(t *testing.T) {
	if _, err := runCLI(t, webConfig, "serve", "--public-url", "timetable.example.org"); err == nil || !strings.Contains(err.Error(), "public URL") {
		t.Errorf("err = %v", err)
	}
}

func TestServeWarnsWhenOpenToTheNetwork(t *testing.T) {
	const warning = "anyone on your network"
	for name, tt := range map[string]struct {
		listen, password string
		want             int
	}{
		"this computer only": {"127.0.0.1:0", "", 0},
		"every address":      {"0.0.0.0:0", "", 1},
		"with a password":    {"0.0.0.0:0", "test-pass", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TIMETABLE_LISTEN", tt.listen)
			t.Setenv("TIMETABLE_WEB_PASSWORD", tt.password)
			_, log, _ := startServe(t, webConfig)
			if got := strings.Count(log.String(), warning); got != tt.want {
				t.Errorf("%d warnings, want %d:\n%s", got, tt.want, log)
			}
		})
	}
}

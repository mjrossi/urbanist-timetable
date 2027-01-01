package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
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
	return start(t, append([]string{"serve"}, args...)...)
}

// start runs a command that serves, as startServe does.
func start(t *testing.T, args ...string) (address string, log *syncBuffer, stop func() error) {
	t.Helper()
	log = &syncBuffer{}
	cmd := newRootCommand()
	cmd.Writer, cmd.ErrWriter = io.Discard, log
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- cmd.Run(ctx, append([]string{"urbanist-timetable", "--cache-dir", "off", "--log-format", "text"}, args...))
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

// follow has serve look at its file often, and returns a function that changes
// the file and one that waits until something holds.
func follow(t *testing.T) (save func(string), until func(what string, ok func() bool)) {
	t.Helper()
	before := reloadEvery
	reloadEvery = 20 * time.Millisecond
	t.Cleanup(func() { reloadEvery = before })
	save = func(src string) {
		t.Helper()
		// In one step: with so little time between reads, a file that is still
		// empty can be read twice and taken for a change.
		path := os.Getenv("TIMETABLE_CONFIG")
		if err := os.WriteFile(path+".new", []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	until = func(what string, ok func() bool) {
		t.Helper()
		for range 1000 {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("waited in vain for: %s", what)
	}
	return save, until
}

// fakeClock is a clock on the network, and the paths it was sent.
func fakeClock(t *testing.T) (address string, sent func(part string) bool) {
	t.Helper()
	var paths sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { paths.Store(r.URL.String(), true) }))
	t.Cleanup(srv.Close)
	return srv.URL, func(part string) (found bool) {
		paths.Range(func(k, _ any) bool { found = strings.Contains(k.(string), part); return !found })
		return found
	}
}

const secondBoard = "[[boards]]\nname = \"tram\"\nsystem = \"demo\"\nstop = \"s2\"\n"

func TestServeFollowsTheFile(t *testing.T) {
	save, until := follow(t)
	clock, sent := fakeClock(t)
	head := "[clock]\nurl = \"" + clock + "\"\n"
	at, log, stop := startServe(t, head+webConfig)
	page := func(part string) func() bool {
		return func() bool {
			_, body := fetchPage(t, at+"/api/v1/departures", nil)
			return strings.Contains(body, part)
		}
	}
	until("the first push", func() bool { return sent("metro") })

	save(head + webConfig + secondBoard)
	until("the new board on the page", page(`"name":"tram"`))
	until("the new board on the clock", func() bool { return sent("tram") })

	save(head + "[[boards]\n")
	until("the notice", page("notice_error"))
	if !page(`"name":"tram"`)() {
		t.Error("a mistake took the boards away")
	}
	time.Sleep(10 * reloadEvery)
	if n := strings.Count(log.String(), "level=ERROR"); n != 1 {
		t.Errorf("%d errors in the log, want 1:\n%s", n, log)
	}

	if err := os.Remove(os.Getenv("TIMETABLE_CONFIG")); err != nil {
		t.Fatal(err)
	}
	until("the notice that it is gone", page("is gone"))
	if !strings.Contains(log.String(), os.Getenv("TIMETABLE_CONFIG")) {
		t.Errorf("the log does not name the missing file:\n%s", log)
	}

	save(head + webConfig)
	until("the notice to go", func() bool { return !page("notice_error")() && !page("tram")() })
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
}

func TestServeStartsWithALaterFile(t *testing.T) {
	save, until := follow(t)
	clock, sent := fakeClock(t)
	at, log, _ := startServe(t, "")
	if !strings.Contains(log.String(), os.Getenv("TIMETABLE_CONFIG")) {
		t.Errorf("the log does not name the missing file:\n%s", log)
	}
	save(webConfig)
	until("the board", func() bool {
		_, body := fetchPage(t, at+"/api/v1/departures", nil)
		return strings.Contains(body, "metro")
	})
	save("[clock]\nurl = \"" + clock + "\"\n" + webConfig)
	until("the first push", func() bool { return sent("metro") })
	until("the status", func() bool {
		_, body := fetchPage(t, at+"/api/v1/status", nil)
		return strings.Contains(body, `"state":"running"`)
	})
}

// The clock does not answer, so taking a board off it waits.
func TestServeStopsDuringAReload(t *testing.T) {
	save, until := follow(t)
	var hang, hung atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if hang.Load() {
			// Without this, the server does not notice that the client left.
			_, _ = io.Copy(io.Discard, r.Body)
			hung.Store(true)
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	head := "[clock]\nurl = \"" + srv.URL + "\"\n"
	at, _, stop := startServe(t, head+webConfig+secondBoard)
	until("the clock", func() bool {
		_, body := fetchPage(t, at+"/api/v1/status", nil)
		return strings.Contains(body, `"state":"running"`)
	})
	time.Sleep(200 * time.Millisecond)
	hang.Store(true)
	save(head + webConfig)
	until("the reload to wait", hung.Load)
	began := time.Now()
	if err := stop(); !errors.Is(err, context.Canceled) || time.Since(began) > 4*time.Second {
		t.Errorf("err = %v after %v", err, time.Since(began))
	}
}

// Saving the file again must not start a long download again, nor must undoing
// a mistake.
func TestServeDownloadsAScheduleOnce(t *testing.T) {
	save, until := follow(t)
	clock, _ := fakeClock(t)
	var downloads, aborted atomic.Int32
	agency := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		<-r.Context().Done()
		aborted.Add(1)
	}))
	// After serve has stopped, since Close waits for the download.
	t.Cleanup(agency.Close)
	src := func(address, more string) string {
		return "[clock]\nurl = \"" + clock + "\"\n[providers.town]\nstatic_url = \"" + address + "\"\n[[boards]]\nname = \"town\"\nsystem = \"town\"\nstop = \"1\"\n" + more
	}
	at, _, stop := startServe(t, src(agency.URL, ""))
	until("the download", func() bool { return downloads.Load() == 1 })
	for _, more := range []string{"per_row = 1\n", "per_row = 2\n"} {
		save(src(agency.URL, more))
		time.Sleep(10 * reloadEvery)
	}
	save(src("htp://example.org/g.zip", "per_row = 2\n"))
	until("the clock to be kept", func() bool {
		_, body := fetchPage(t, at+"/api/v1/status", nil)
		return strings.Contains(body, `"state":"kept"`)
	})
	save(src(agency.URL, "per_row = 2\n"))
	until("the clock to go on", func() bool {
		_, body := fetchPage(t, at+"/api/v1/status", nil)
		return strings.Contains(body, `"state":"running"`)
	})
	if downloads.Load() != 1 || aborted.Load() != 0 {
		t.Errorf("%d downloads and %d aborted, want 1 and 0", downloads.Load(), aborted.Load())
	}
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
}

// A stop's agency is loaded to find the stop, and not again for its board.
func TestServeLoadsAFoundSystemOnce(t *testing.T) {
	for system, given := range map[string]string{"town": "[providers.town]\nstatic_url = \"%s/gtfs.zip\"\n", "mdb-1": ""} {
		t.Run(system, func(t *testing.T) {
			schedule := httputil.NewSingleHostReverseProxy(must(url.Parse(townServer(t).URL)))
			t.Setenv("TIMETABLE_LOG_LEVEL", "info")
			// A search tells a schedule's age by the real clock.
			at(t, time.Now())
			var downloads atomic.Int32
			agency := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				downloads.Add(1)
				schedule.ServeHTTP(w, r)
			}))
			t.Cleanup(agency.Close)
			fakeDirectories(t)
			list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "id,data_type,provider,urls.direct_download,status\nmdb-1,gtfs,Town,"+agency.URL+"/gtfs.zip,active\n")
			}))
			t.Cleanup(list.Close)
			directoryURLs.mobilityDB = list.URL
			address, _, _ := startServe(t, webConfig+strings.ReplaceAll(given, "%s", agency.URL))
			if code, body := fetchPage(t, address+"/api/v1/systems/"+system+"/stops?q=hall", nil); code != http.StatusOK || !strings.Contains(body, "235") {
				t.Fatalf("search: %d %s", code, body)
			}
			resp, err := http.Get(address + "/api/v1/config")
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			add := func(r *http.Request) {
				r.Method, r.Body = http.MethodPost, io.NopCloser(strings.NewReader(`{"system": "`+system+`", "stop": "235", "name": "hall"}`))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("If-Match", resp.Header.Get("ETag"))
			}
			if code, body := fetchPage(t, address+"/api/v1/boards", add); code != http.StatusCreated {
				t.Fatalf("add: %d %s", code, body)
			}
			if _, body := fetchPage(t, address+"/api/v1/departures?board=hall", nil); !strings.Contains(body, `:235"]`) || strings.Contains(body, `"loading"`) {
				t.Errorf("departures: %s", body)
			}
			if n := downloads.Load(); n != 1 {
				t.Errorf("%d downloads, want 1", n)
			}
		})
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// A change in the browser is on the pages when it is answered, and reaches the
// clock.
func TestServeSaves(t *testing.T) {
	_, until := follow(t)
	reloadEvery = time.Hour
	clock, sent := fakeClock(t)
	at, _, _ := startServe(t, "[clock]\nurl = \""+clock+"\"\n"+webConfig)
	until("the first push", func() bool { return sent("metro") })
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, at+"/api/v1/config", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	change := func(r *http.Request) {
		r.Method, r.Body = http.MethodPatch, io.NopCloser(strings.NewReader(`{"name": "tram"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("If-Match", resp.Header.Get("ETag"))
	}
	if code, body := fetchPage(t, at+"/api/v1/boards/metro", change); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if _, body := fetchPage(t, at+"/api/v1/departures", nil); !strings.Contains(body, `"tram"`) || strings.Contains(body, `"metro"`) {
		t.Errorf("departures after the save: %s", body)
	}
	until("the renamed board on the clock", func() bool { return sent("tram") })
}

package hosting

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/accounts"
	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/source"
)

// agencies stands for every server on the internet, so that no test reaches a
// real one.
type agencies struct {
	schedule []byte

	mu    sync.Mutex
	asked map[string]int
	// before, unless nil, runs before an answer.
	before func(*http.Request) error
}

var internet = &agencies{asked: map[string]int{}}

func TestMain(m *testing.M) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	var times, trips strings.Builder
	times.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	trips.WriteString("route_id,service_id,trip_id,trip_headsign\n")
	for h := range 24 {
		fmt.Fprintf(&trips, "r,all,t%d,Harbor\n", h)
		fmt.Fprintf(&times, "t%d,%02d:30:00,%02d:30:00,HALL,1\nt%d,%02d:40:00,%02d:40:00,MILL,2\nt%d,%02d:50:00,%02d:50:00,PORT,3\n", h, h, h, h, h, h, h, h, h)
	}
	for name, text := range map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nt,Town,https://town.example,UTC\n",
		"routes.txt":     "route_id,route_short_name,route_type\nr,9,3\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nHALL,Town Hall,1,1\nMILL,Old Mill,1,1.1\nPORT,Harbor,1,1.2\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nall,1,1,1,1,1,1,1,19990101,20991231\n",
		"trips.txt":      trips.String(),
		"stop_times.txt": times.String(),
	} {
		f, err := zw.Create(name)
		if err != nil {
			panic(err)
		}
		_, _ = io.WriteString(f, text)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	internet.schedule = b.Bytes()
	http.DefaultTransport = internet
	os.Exit(m.Run())
}

func (a *agencies) RoundTrip(r *http.Request) (*http.Response, error) {
	a.mu.Lock()
	a.asked[r.URL.Path]++
	before := a.before
	a.mu.Unlock()
	if before != nil {
		if err := before(r); err != nil {
			return nil, err
		}
	}
	w := httptest.NewRecorder()
	if strings.HasSuffix(r.URL.Path, ".zip") {
		_, _ = w.Write(a.schedule)
	} else {
		// A realtime feed with a header and no trips.
		_, _ = w.WriteString("\x0a\x05\x0a\x032.0")
	}
	resp := w.Result()
	resp.Request = r
	return resp, nil
}

// reset forgets what was asked, and has before run from now on.
func (a *agencies) reset(t *testing.T, before func(*http.Request) error) {
	t.Helper()
	set := func(before func(*http.Request) error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.asked, a.before = map[string]int{}, before
	}
	set(before)
	t.Cleanup(func() { set(nil) })
}

func (a *agencies) count(ending string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for path, asked := range a.asked {
		if strings.HasSuffix(path, ending) {
			n += asked
		}
	}
	return n
}

// lines is a log that can be read while it is written.
type lines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type site struct {
	*Site
	t     *testing.T
	store *accounts.Store
	log   *lines
	app   *app.App
	path  string
}

func limited() *app.App {
	return &app.App{
		Dir: &directory.Directory{}, Now: time.Now, Pool: &source.Pool{},
		Env:   func(string) (string, bool) { return "", false },
		Rules: app.Rules{Only: []string{"bart", "mbta", "cta"}, NoSections: true, NoClock: true},
	}
}

func newSite(t *testing.T) *site {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounts.db")
	store, err := accounts.Open(t.Context(), path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	s := &site{t: t, store: store, log: &lines{}, app: limited(), path: path}
	s.Site, err = New(Config{
		App: s.app, Store: store, PublicURL: "https://timetable.example.org/",
		Pages: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "a page") }),
		Log:   slog.New(slog.NewTextHandler(s.log, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		_ = store.Close()
	})
	return s
}

// harm does to the database what the store never would.
func (s *site) harm(statements string) {
	s.t.Helper()
	db, err := sql.Open("sqlite", s.path)
	if err != nil {
		s.t.Fatal(err)
	}
	_, err = db.ExecContext(s.t.Context(), statements)
	if err := errors.Join(err, db.Close()); err != nil {
		s.t.Fatal(err)
	}
}

// A full disk can still be read. Here a sign-in works too, so that what comes
// after it can be tested.
const (
	fillDisk = `
		CREATE TRIGGER full1 BEFORE UPDATE ON accounts BEGIN SELECT RAISE(ABORT, 'disk is full'); END;
		CREATE TRIGGER full2 BEFORE INSERT ON links BEGIN SELECT RAISE(ABORT, 'disk is full'); END;
		CREATE TRIGGER full3 BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'disk is full'); END;
		CREATE TRIGGER full4 BEFORE UPDATE ON sessions BEGIN SELECT RAISE(ABORT, 'disk is full'); END;`
	emptyDisk = `DROP TRIGGER full1; DROP TRIGGER full2; DROP TRIGGER full3; DROP TRIGGER full4;`
)

// end closes the site within a synctest bubble, and lets its timers run out.
func (s *site) end() {
	s.Close()
	_ = s.store.Close()
	time.Sleep(time.Hour)
}

// device is a browser.
type device struct {
	*site
	agent, address string
	cookie         *http.Cookie
}

func (s *site) device(agent string) *device {
	return &device{site: s, agent: agent, address: "192.0.2.1:1234"}
}

const iPhone = "Mozilla/5.0 (iPhone; CPU iPhone OS 19_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.1 Mobile/15E148 Safari/604.1"

func (d *device) request(method, path, body string, headers ...string) *http.Request {
	r := httptest.NewRequestWithContext(d.t.Context(), method, "https://timetable.example.org"+path, strings.NewReader(body))
	r.RemoteAddr = d.address
	r.Header.Set("User-Agent", d.agent)
	r.Header.Set("Content-Type", "application/json")
	if d.cookie != nil {
		r.AddCookie(d.cookie)
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	return r
}

func (d *device) send(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.ServeHTTP(w, d.request(method, path, body, headers...))
	for _, c := range w.Result().Cookies() {
		d.cookie = c
		if c.MaxAge < 0 {
			d.cookie = nil
		}
	}
	return w
}

func (d *device) want(status int, method, path, body string, headers ...string) map[string]any {
	d.t.Helper()
	w := d.send(method, path, body, headers...)
	if w.Code != status {
		d.t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, status)
	}
	var v map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return v
}

func (d *device) signIn(link string) *httptest.ResponseRecorder {
	return d.send(http.MethodPost, "/api/v1/session", `{"link": "`+link+`"}`)
}

// member invites name and signs in.
func (s *site) member(name string) *device {
	s.t.Helper()
	link, err := s.store.Invite(s.t.Context(), name)
	if err != nil {
		s.t.Fatal(err)
	}
	d := s.device(iPhone)
	if w := d.signIn(link); w.Code != http.StatusCreated {
		s.t.Fatalf("sign in: %d %s", w.Code, w.Body)
	}
	return d
}

func (s *site) account(name string) accounts.Account {
	s.t.Helper()
	all, err := s.store.Accounts(s.t.Context())
	i := slices.IndexFunc(all, func(a accounts.Account) bool { return a.Name == name })
	if err != nil || i < 0 {
		s.t.Fatalf("no account %s: %v", name, err)
	}
	return all[i]
}

func TestSignIn(t *testing.T) {
	s := newSite(t)
	link, err := s.store.Invite(t.Context(), "Sam")
	if err != nil {
		t.Fatal(err)
	}
	d := s.device(iPhone)
	w := d.signIn(link)
	c := w.Result().Cookies()
	if w.Code != http.StatusCreated || len(c) != 1 {
		t.Fatalf("%d %s, cookies %v", w.Code, w.Body, c)
	}
	want := &http.Cookie{Name: "__Host-session", Path: "/", MaxAge: 180 * 24 * 60 * 60, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	got := *c[0]
	got.Value, got.Raw = "", ""
	if diff := cmp.Diff(want, &got); diff != "" || len(c[0].Value) < 40 {
		t.Errorf("cookie (-want +got):\n%s", diff)
	}

	late, err := s.store.NewLink(t.Context(), s.account("Sam").ID, -time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var answers []string
	for _, bad := range []string{link, late, "made-up", ""} {
		w := s.device(iPhone).signIn(bad)
		if w.Code != http.StatusForbidden || len(w.Result().Cookies()) > 0 {
			t.Errorf("link %q: %d %s", bad, w.Code, w.Body)
		}
		answers = append(answers, w.Body.String())
	}
	if len(slices.Compact(answers)) != 1 || !strings.Contains(answers[0], "This link does not work any more. Ask for a new one.") {
		t.Errorf("answers tell links apart: %q", answers)
	}

	before := d.cookie
	again, err := s.store.NewLink(t.Context(), s.account("Sam").ID, accounts.DeviceLasts)
	if err != nil {
		t.Fatal(err)
	}
	if w := d.signIn(again); w.Code != http.StatusCreated {
		t.Fatalf("again: %d", w.Code)
	}
	d.want(http.StatusOK, http.MethodGet, "/api/v1/account", "")
	if _, err := s.store.Session(t.Context(), before.Value); !errors.Is(err, accounts.ErrNoSession) {
		t.Errorf("the browser's earlier session goes on: %v", err)
	}
	if w := s.device(iPhone).send(http.MethodPost, "/api/v1/session", `{"link": "x"}`, "Origin", "https://evil.example"); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "link") {
		t.Errorf("from another site: %d %s", w.Code, w.Body)
	}
}

func TestEveryRouteNeedsASession(t *testing.T) {
	s := newSite(t)
	routes := []string{
		"GET /api/v1/departures", "GET /api/v1/agencies?q=bart", "GET /api/v1/status", "GET /api/v1/systems", "GET /api/v1/systems/bart",
		"GET /api/v1/systems/bart/stops?q=hall", "GET /api/v1/systems/bart/departures?stop=HALL", "GET /api/v1/config", "POST /api/v1/boards",
		"PATCH /api/v1/boards/home", "DELETE /api/v1/boards/home", "PATCH /api/v1/settings", "GET /api/", "GET /api/v2", "GET /api/v1/none",
	}
	open := []string{"GET /healthz", "POST /api/v1/session"}
	err := chi.Walk(s.routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		name := method + " " + strings.NewReplacer("*", "x", "{id}", "1").Replace(route)
		// Secure refuses CONNECT before this, since it has no host of ours.
		if method != http.MethodConnect && route != "/*" && !slices.Contains(open, name) {
			routes = append(routes, name)
		}
		return nil
	})
	if err != nil || len(routes) < 25 {
		t.Fatalf("%d routes, %v", len(routes), err)
	}
	for _, name := range routes {
		method, path, _ := strings.Cut(name, " ")
		for what, c := range map[string]*http.Cookie{"none": nil, "wrong": {Name: cookieName, Value: "wrong"}, "empty": {Name: cookieName}} {
			d := s.device(iPhone)
			d.cookie = c
			if w := d.send(method, path, "{}"); w.Code != http.StatusUnauthorized || method != http.MethodHead && !strings.Contains(w.Body.String(), "Sign in") {
				t.Errorf("%s with cookie %s: %d %s", name, what, w.Code, w.Body)
			}
		}
	}
	d := s.device(iPhone)
	for _, path := range []string{"/", "/find", "/join"} {
		if w := d.send(http.MethodGet, path, ""); w.Code != http.StatusOK || w.Body.String() != "a page" {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := d.send(http.MethodGet, "/healthz", ""); w.Code != http.StatusOK {
		t.Errorf("health: %d", w.Code)
	}
	if err := s.store.Close(); err != nil {
		t.Fatal(err)
	}
	if w := d.send(http.MethodGet, "/healthz", ""); w.Code != http.StatusServiceUnavailable {
		t.Errorf("health without the store: %d", w.Code)
	}
	d.cookie = &http.Cookie{Name: cookieName, Value: "x"}
	if w := d.send(http.MethodGet, "/api/v1/account", ""); w.Code != http.StatusServiceUnavailable || d.cookie == nil {
		t.Errorf("without the store: %d, cookie %v; a device must stay signed in", w.Code, d.cookie)
	}
}

func TestAccount(t *testing.T) {
	s := newSite(t)
	phone, other := s.member("Sam"), s.member("Alex")
	link := phone.want(http.StatusCreated, http.MethodPost, "/api/v1/account/links", "")
	address, token, _ := strings.Cut(link["url"].(string), "#")
	if expires, err := time.Parse(time.RFC3339, link["expires"].(string)); address != "https://timetable.example.org/join" || err != nil || time.Until(expires) > accounts.DeviceLasts {
		t.Errorf("link %v", link)
	}
	laptop := s.device("Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")
	if w := laptop.signIn(token); w.Code != http.StatusCreated {
		t.Fatalf("laptop: %d %s", w.Code, w.Body)
	}
	me := phone.want(http.StatusOK, http.MethodGet, "/api/v1/account", "")
	devices := map[string]map[string]any{}
	for _, d := range me["devices"].([]any) {
		devices[d.(map[string]any)["device"].(string)] = d.(map[string]any)
	}
	if me["name"] != "Sam" || len(devices) != 2 || !cmp.Equal(devices["Safari on iPhone"]["current"], true) || !cmp.Equal(devices["Firefox on Linux"]["current"], false) {
		t.Fatalf("account %v", me)
	}
	path := func(d map[string]any) string { return fmt.Sprintf("/api/v1/account/sessions/%v", d["id"]) }
	for _, bad := range []string{path(devices["Firefox on Linux"]), "/api/v1/account/sessions/999", "/api/v1/account/sessions/x"} {
		other.want(http.StatusNotFound, http.MethodDelete, bad, "")
	}
	laptop.want(http.StatusOK, http.MethodGet, "/api/v1/account", "")
	phone.want(http.StatusNoContent, http.MethodDelete, path(devices["Firefox on Linux"]), "")
	if w := laptop.send(http.MethodGet, "/api/v1/account", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("the laptop after its end: %d", w.Code)
	}

	third := s.device("")
	_, token, _ = strings.Cut(phone.want(http.StatusCreated, http.MethodPost, "/api/v1/account/links", "")["url"].(string), "#")
	third.signIn(token)
	third.want(http.StatusNoContent, http.MethodDelete, "/api/v1/account/sessions", "")
	phone.want(http.StatusUnauthorized, http.MethodGet, "/api/v1/account", "")

	if w := third.send(http.MethodGet, "/api/v1/account/export", ""); w.Body.String() != configedit.Header {
		t.Errorf("export of a new account: %s", w.Body)
	}
	if err := s.store.SaveDocument(t.Context(), s.account("Sam").ID, "", "# mine\n"); err != nil {
		t.Fatal(err)
	}
	w := third.send(http.MethodGet, "/api/v1/account/export", "")
	if w.Body.String() != "# mine\n" || w.Header().Get("Content-Disposition") != `attachment; filename="urbanist-timetable.toml"` || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("export: %v %s", w.Header(), w.Body)
	}

	for _, body := range []string{`{}`, `{"name": "Alex"}`} {
		third.want(http.StatusUnprocessableEntity, http.MethodDelete, "/api/v1/account", body)
	}
	kept := *third
	third.want(http.StatusNoContent, http.MethodDelete, "/api/v1/account", `{"name": "Sam"}`)
	if third.cookie != nil {
		t.Error("the cookie stays")
	}
	kept.want(http.StatusUnauthorized, http.MethodGet, "/api/v1/account", "")
	other.want(http.StatusOK, http.MethodGet, "/api/v1/account", "")

	kept = *other
	other.want(http.StatusNoContent, http.MethodDelete, "/api/v1/session", "")
	kept.want(http.StatusUnauthorized, http.MethodGet, "/api/v1/account", "")
}

func TestSessionIsRenewed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSite(t)
		d := s.member("Sam")
		time.Sleep(time.Hour)
		if w := d.send(http.MethodGet, "/api/v1/account", ""); len(w.Result().Cookies()) != 0 {
			t.Error("the cookie is sent each time")
		}
		for range 3 {
			time.Sleep(100 * 24 * time.Hour)
			if w := d.send(http.MethodGet, "/api/v1/account", ""); w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 || d.cookie.MaxAge <= 0 {
				t.Errorf("%d, cookies %v", w.Code, w.Result().Cookies())
			}
		}
		s.end()
	})
}

func TestDeviceNames(t *testing.T) {
	for agent, want := range map[string]string{
		iPhone: "Safari on iPhone",
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":                                                                     "Firefox on Linux",
		"Mozilla/5.0 (Linux; Android 16; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36":                      "Chrome on Android",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Safari/605.1.15":                      "Safari on Mac",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0":              "Edge on Windows",
		"Mozilla/5.0 (iPad; CPU OS 19_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/140.0.0.0 Mobile/15E148 Safari/604.1":          "Chrome on iPad",
		"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36":                             "Chrome on ChromeOS",
		"Mozilla/5.0 (Linux; Android 16; SM-S931B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/28.0 Chrome/130.0.0.0 Mobile Safari/537.36": "Samsung Internet on Android",
		"curl/8.9 (Linux)": "A browser on Linux", "Firefox/1": "Firefox", "<script>": "A browser", "": "A browser",
	} {
		if got := deviceName(agent); got != want {
			t.Errorf("%s = %q, want %q", agent, got, want)
		}
	}
}

func TestSignInLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSite(t)
		d := s.device(iPhone)
		for i := range 20 {
			if w := d.signIn("x"); w.Code != http.StatusForbidden {
				t.Fatalf("attempt %d: %d", i+1, w.Code)
			}
		}
		time.Sleep(20 * time.Second)
		if w := d.signIn("x"); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "40" {
			t.Errorf("attempt 21: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
		}
		six := s.device(iPhone)
		for i := range 21 {
			six.address = fmt.Sprintf("[2001:db8:1:2::%x]:80", i+1)
			if w := six.signIn("x"); (w.Code == http.StatusTooManyRequests) != (i == 20) {
				t.Errorf("IPv6 attempt %d: %d; one home has many addresses", i+1, w.Code)
			}
		}
		time.Sleep(40 * time.Second)
		if w := d.signIn("x"); w.Code != http.StatusForbidden {
			t.Errorf("a minute later: %d", w.Code)
		}
		s.end()
	})
}

func TestLongSignInIsRefused(t *testing.T) {
	s := newSite(t)
	if w := s.device(iPhone).signIn(strings.Repeat("x", 1<<20)); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("%d %s, want 413", w.Code, w.Body)
	}
}

func TestNewRefusesAnOpenApp(t *testing.T) {
	s := newSite(t)
	for name, change := range map[string]func(*Config){
		"no pool":       func(c *Config) { c.App.Pool = nil },
		"environment":   func(c *Config) { c.App.Env = nil },
		"every system":  func(c *Config) { c.App.Rules.Only = nil },
		"sections":      func(c *Config) { c.App.Rules.NoSections = false },
		"clock":         func(c *Config) { c.App.Rules.NoClock = false },
		"no address":    func(c *Config) { c.PublicURL = "" },
		"plain address": func(c *Config) { c.PublicURL = "http://timetable.example.org" },
	} {
		c := Config{App: limited(), Store: s.store, PublicURL: "https://timetable.example.org", Pages: http.NotFoundHandler(), Log: slog.New(slog.DiscardHandler)}
		if _, err := New(c); err != nil {
			t.Fatal(err)
		}
		change(&c)
		if _, err := New(c); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestTokensAreNotLogged(t *testing.T) {
	s := newSite(t)
	link, err := s.store.Invite(t.Context(), "Findable")
	if err != nil {
		t.Fatal(err)
	}
	d := s.device(iPhone)
	d.signIn(link)
	d.signIn(link)
	session := d.cookie.Value
	_ = s.store.Close()
	d.want(http.StatusServiceUnavailable, http.MethodGet, "/api/v1/account", "")
	d.signIn(link)
	log := s.log.String()
	if !strings.Contains(log, "closed") {
		t.Errorf("the cause is not logged: %s", log)
	}
	for _, secret := range []string{link, session, "Findable"} {
		if strings.Contains(log, secret) {
			t.Errorf("the log has %s: %s", secret, log)
		}
	}
}

// An answer that comes late must not undo a sign-in made meanwhile.
func TestRefusalKeepsTheCookie(t *testing.T) {
	s := newSite(t)
	for _, token := range []string{"", "ended"} {
		r := s.device(iPhone).request(http.MethodGet, "/api/v1/account", "")
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if got := w.Header()["Set-Cookie"]; w.Code != http.StatusUnauthorized || len(got) != 0 {
			t.Errorf("%q: %d, sets %v", token, w.Code, got)
		}
	}
}

func TestStoreFailureIsLoggedOnce(t *testing.T) {
	s := newSite(t)
	working := s.config.Store
	broken, err := accounts.Open(t.Context(), filepath.Join(t.TempDir(), "accounts.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	_ = broken.Close()
	check := func(want, lines int) {
		t.Helper()
		for range 5 {
			if w := s.device(iPhone).send(http.MethodGet, "/healthz", ""); w.Code != want {
				t.Errorf("%d, want %d", w.Code, want)
			}
		}
		if got := strings.Count(s.log.String(), "\n"); got != lines {
			t.Errorf("%d lines, want %d: %s", got, lines, s.log)
		}
	}
	check(http.StatusOK, 0)
	s.config.Store = broken
	check(http.StatusServiceUnavailable, 1)
	s.config.Store = working
	check(http.StatusOK, 2)
}

func TestHealthReadsTheAccounts(t *testing.T) {
	s := newSite(t)
	d := s.member("Sam")
	check := func(want, lines int) {
		t.Helper()
		for range 3 {
			d.want(want, http.MethodGet, "/api/v1/account", "")
			if w := d.send(http.MethodGet, "/healthz", ""); w.Code != want {
				t.Errorf("health %d, want %d", w.Code, want)
			}
		}
		if got := strings.Count(s.log.String(), "\n"); got != lines {
			t.Errorf("%d lines, want %d: %s", got, lines, s.log)
		}
	}
	check(http.StatusOK, 0)
	s.harm(`ALTER TABLE sessions RENAME TO gone`)
	check(http.StatusServiceUnavailable, 1)
	s.harm(`ALTER TABLE gone RENAME TO sessions`)
	check(http.StatusOK, 2)
}

func TestFullDiskIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		internet.reset(t, nil)
		s := newSite(t)
		d := s.member("Sam")
		d.add("home", "bart", "HALL")
		version := d.version()
		// Time for the session to be renewed.
		time.Sleep(25 * time.Hour)
		before := s.log.String()
		logged := func() string { return strings.TrimPrefix(s.log.String(), before) }
		s.harm(fillDisk)
		for range 3 {
			d.want(http.StatusOK, http.MethodGet, "/api/v1/departures", "")
			d.want(http.StatusServiceUnavailable, http.MethodPost, "/api/v1/account/links", "")
			d.want(http.StatusServiceUnavailable, http.MethodPatch, "/api/v1/boards/home", `{"values": {"per_row": 2}}`, "If-Match", version)
			d.want(http.StatusOK, http.MethodGet, "/healthz", "")
		}
		if got := logged(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "the accounts cannot be changed") || !strings.Contains(got, "disk is full") {
			t.Errorf("with a full disk: %s", got)
		}
		s.harm(emptyDisk)
		for range 3 {
			d.want(http.StatusOK, http.MethodGet, "/healthz", "")
			d.want(http.StatusCreated, http.MethodPost, "/api/v1/account/links", "")
		}
		if got := logged(); strings.Count(got, "\n") != 2 || !strings.Contains(got, "the accounts can be changed again") {
			t.Errorf("with room again: %s", got)
		}
		s.end()
	})
}

func TestEarlierSessionThatCannotBeEnded(t *testing.T) {
	s := newSite(t)
	d := s.member("Sam")
	again, err := s.store.NewLink(t.Context(), s.account("Sam").ID, accounts.DeviceLasts)
	if err != nil {
		t.Fatal(err)
	}
	s.harm(fillDisk)
	if w := d.signIn(again); w.Code != http.StatusCreated {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if log := s.log.String(); !strings.Contains(log, "the browser's earlier session goes on") {
		t.Errorf("not logged: %s", log)
	}
	d.cookie = &http.Cookie{Name: cookieName, Value: "ended"}
	s.harm(emptyDisk)
	before := s.log.String()
	if again, err = s.store.NewLink(t.Context(), s.account("Sam").ID, accounts.DeviceLasts); err != nil {
		t.Fatal(err)
	}
	d.signIn(again)
	if log := strings.TrimPrefix(s.log.String(), before); strings.Contains(log, "earlier session") {
		t.Errorf("a cookie without a session is logged: %s", log)
	}
}

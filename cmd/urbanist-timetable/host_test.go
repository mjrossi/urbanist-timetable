package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeBART answers for BART while the test runs, and for nobody else.
func fakeBART(t *testing.T) {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	var times, trips strings.Builder
	times.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	trips.WriteString("route_id,service_id,trip_id,trip_headsign\n")
	for h := range 24 {
		fmt.Fprintf(&trips, "r,all,t%d,Harbor\n", h)
		fmt.Fprintf(&times, "t%d,%02d:30:00,%02d:30:00,HALL,1\nt%d,%02d:50:00,%02d:50:00,PORT,2\n", h, h, h, h, h, h)
	}
	for name, text := range map[string]string{
		"agency.txt":   "agency_id,agency_name,agency_url,agency_timezone\nt,Town,https://town.example,UTC\n",
		"routes.txt":   "route_id,route_short_name,route_type\nr,9,3\n",
		"stops.txt":    "stop_id,stop_name,stop_lat,stop_lon\nHALL,Town Hall,1,1\nPORT,Harbor,1,1.2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nall,1,1,1,1,1,1,1,19990101,20991231\n",
		"trips.txt":    trips.String(), "stop_times.txt": times.String(),
	} {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(f, text)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	usual := http.DefaultTransport
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Hostname(), "bart.gov") {
			return usual.RoundTrip(r)
		}
		w := httptest.NewRecorder()
		if strings.HasSuffix(r.URL.Path, ".zip") {
			_, _ = w.Write(b.Bytes())
		} else {
			_, _ = w.WriteString("\x0a\x05\x0a\x032.0")
		}
		resp := w.Result()
		resp.Request = r
		return resp, nil
	})
	t.Cleanup(func() { http.DefaultTransport = usual })
}

// hostSettings are those of a site, with a database of its own.
func hostSettings(t *testing.T) (database string) {
	t.Helper()
	database = filepath.Join(t.TempDir(), "site", "accounts.db")
	for name, value := range map[string]string{
		"TIMETABLE_PUBLIC_URL": "https://timetable.example.org", "TIMETABLE_SYSTEMS": "bart,cta",
		"TIMETABLE_DATABASE": database, "TIMETABLE_LISTEN": "127.0.0.1:0", "TIMETABLE_CLIENT_ADDRESS": "",
		"CTA_API_KEY": "",
	} {
		t.Setenv(name, value)
	}
	return database
}

func hostCommandOutput(t *testing.T, args ...string) (out, notes string, err error) {
	t.Helper()
	var w, e bytes.Buffer
	cmd := newRootCommand()
	cmd.Writer, cmd.ErrWriter = &w, &e
	err = cmd.Run(t.Context(), append([]string{"urbanist-timetable", "--cache-dir", "off", "host"}, args...))
	return w.String(), e.String(), err
}

func mustHost(t *testing.T, args ...string) string {
	t.Helper()
	out, notes, err := hostCommandOutput(t, args...)
	if err != nil {
		t.Fatalf("host %v: %v\n%s", args, err, notes)
	}
	return out
}

// guest is a browser at the site, whose name is not the address that it is
// reached at.
type guest struct {
	t      *testing.T
	at     string
	cookie string
}

func (g *guest) send(method, path, body string, headers ...string) (int, string, http.Header) {
	g.t.Helper()
	r, err := http.NewRequestWithContext(g.t.Context(), method, g.at+path, strings.NewReader(body))
	if err != nil {
		g.t.Fatal(err)
	}
	r.Host = "timetable.example.org"
	r.Header.Set("Content-Type", "application/json")
	if g.cookie != "" {
		r.Header.Set("Cookie", g.cookie)
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	return resp.StatusCode, string(b), resp.Header
}

var joinLink = regexp.MustCompile(`^https://timetable\.example\.org/join#([\w-]{43})\n$`)

// join uses the link that a command printed.
func join(t *testing.T, at, printed string) *guest {
	t.Helper()
	m := joinLink.FindStringSubmatch(printed)
	if m == nil {
		t.Fatalf("no link in %q", printed)
	}
	g := &guest{t: t, at: at}
	code, body, h := g.send(http.MethodPost, "/api/v1/session", `{"link": "`+m[1]+`"}`)
	if code != http.StatusCreated {
		t.Fatalf("sign in: %d %s", code, body)
	}
	g.cookie, _, _ = strings.Cut(h.Get("Set-Cookie"), ";")
	return g
}

func (g *guest) add(name, stop string) {
	g.t.Helper()
	_, body, _ := g.send(http.MethodGet, "/api/v1/config", "")
	var now struct{ Version string }
	if err := json.Unmarshal([]byte(body), &now); err != nil {
		g.t.Fatal(err)
	}
	if code, body, _ := g.send(http.MethodPost, "/api/v1/boards", fmt.Sprintf(`{"system": "bart", "stop": %q, "name": %q}`, stop, name), "If-Match", now.Version); code != http.StatusCreated {
		g.t.Fatalf("add %s: %d %s", name, code, body)
	}
}

func TestHost(t *testing.T) {
	fakeBART(t)
	hostSettings(t)
	at, log, stop := start(t, "host")
	link, notes, err := hostCommandOutput(t, "invite", "Sam")
	if err != nil {
		t.Fatal(err)
	}
	// Scripts take the link from the output.
	if !regexp.MustCompile(`^https?://\S+/join#\S+\n$`).MatchString(link) || !strings.Contains(notes, "the browser they normally use") {
		t.Errorf("invite prints %q, and notes %q", link, notes)
	}
	sam := join(t, at, link)
	sam.add("sams-board", "HALL")
	if code, body, _ := sam.send(http.MethodGet, "/api/v1/departures", ""); code != http.StatusOK || !strings.Contains(body, "Town Hall") || !strings.Contains(body, "Harbor") {
		t.Errorf("departures: %d %s", code, body)
	}
	for path, want := range map[string]string{"/": "data-hosted", "/join": "data-hosted", "/healthz": "ok"} {
		if code, body, _ := (&guest{t: t, at: at}).send(http.MethodGet, path, ""); code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%s: %d %.100s", path, code, body)
		}
	}
	if code, _, _ := (&guest{t: t, at: at}).send(http.MethodGet, "/api/v1/departures", ""); code != http.StatusUnauthorized {
		t.Errorf("a stranger gets %d", code)
	}
	if err := stop(); err == nil || err.Error() != "context canceled" {
		t.Errorf("stopped with %v", err)
	}
	// CTA does not answer here, which the log says once BART is loaded.
	for end := time.Now().Add(10 * time.Second); !strings.Contains(log.String(), "could not be loaded"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the systems are not loaded at the start:\n%s", log)
		}
	}
	said := log.String()

	at, log, _ = start(t, "host")
	sam.at = at
	if code, body, _ := sam.send(http.MethodGet, "/api/v1/departures", ""); code != http.StatusOK || !strings.Contains(body, "Town Hall") {
		t.Errorf("after a restart: %d %s", code, body)
	}
	said += log.String()
	token := joinLink.FindStringSubmatch(link)[1]
	for _, private := range []string{token, strings.TrimPrefix(sam.cookie, "__Host-session="), "Sam", "sams-board", "HALL"} {
		if strings.Contains(said, private) {
			t.Errorf("the log has %q:\n%s", private, said)
		}
	}
	if !strings.Contains(said, "CTA_API_KEY") || !strings.Contains(said, "GTFS schedule") {
		t.Errorf("the log lacks the unset key, or what the providers say:\n%s", said)
	}
}

func TestHostLimitsEachVisitor(t *testing.T) {
	fakeBART(t)
	hostSettings(t)
	t.Setenv("TIMETABLE_CLIENT_ADDRESS", "Fly-Client-IP")
	at, _, _ := start(t, "host")
	attempt := func(address string) int {
		code, _, _ := (&guest{t: t, at: at}).send(http.MethodPost, "/api/v1/session", `{"link": "x"}`, "Fly-Client-IP", address)
		return code
	}
	for range 20 {
		attempt("192.0.2.1")
	}
	if got := []int{attempt("192.0.2.1"), attempt("192.0.2.2")}; !cmp.Equal(got, []int{429, 403}) {
		t.Errorf("after 20 attempts from one visitor, it and another get %v", got)
	}
}

func TestSiteAppSeesOnlyItsKeys(t *testing.T) {
	t.Setenv("CTA_API_KEY", "cta")
	t.Setenv("MTA_BUSTIME_KEY", "not offered")
	t.Setenv("R2_SECRET", "secret")
	a, unset, err := siteApp([]string{"bart", "cta"}, "off", slog.New(slog.DiscardHandler))
	if err != nil || len(unset) > 0 {
		t.Fatalf("unset %v, %v", unset, err)
	}
	if v, ok := a.Env("CTA_API_KEY"); !ok || v != "cta" {
		t.Errorf("CTA_API_KEY is %q, %v", v, ok)
	}
	for _, name := range []string{"MTA_BUSTIME_KEY", "R2_SECRET", "HOME"} {
		if _, ok := a.Env(name); ok {
			t.Errorf("%s can be read", name)
		}
	}
}

// field is one of a protobuf message, with text or another message in it.
func field(number byte, in ...string) string {
	s := strings.Join(in, "")
	return string([]byte{number<<3 | 2, byte(len(s))}) + s
}

// A provider names the stop when live trips are not those of the schedule.
func TestHostProvidersLogNoStops(t *testing.T) {
	fakeBART(t)
	feed := []string{field(1, field(1, "2.0"))}
	for i, id := range []string{"u1", "u2", "u3"} {
		at := binary.AppendUvarint([]byte{2 << 3}, uint64(time.Now().Add(time.Duration(i+5)*time.Minute).Unix())) //nolint:gosec // a time after 1970
		feed = append(feed, field(2, field(1, id), field(3, field(1, field(1, id), field(5, "r")), field(2, field(3, string(at)), field(4, "HALL")))))
	}
	bart := http.DefaultTransport
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		resp, err := bart.RoundTrip(r)
		if err == nil && strings.HasSuffix(r.URL.Hostname(), "bart.gov") && !strings.HasSuffix(r.URL.Path, ".zip") {
			resp.Body = io.NopCloser(strings.NewReader(strings.Join(feed, "")))
		}
		return resp, err
	})
	t.Cleanup(func() { http.DefaultTransport = bart })
	hostSettings(t)
	at, log, _ := start(t, "host")
	sam := join(t, at, mustHost(t, "invite", "Sam"))
	sam.add("home", "HALL")
	sam.send(http.MethodGet, "/api/v1/departures", "")
	if said := log.String(); !strings.Contains(said, "realtime trips do not match") || strings.Contains(said, "HALL") {
		t.Errorf("want the problem without its stop:\n%s", said)
	}
}

func TestHostNeedsItsSettings(t *testing.T) {
	for name, tt := range map[string]struct{ variable, value, want string }{
		"no address":     {"TIMETABLE_PUBLIC_URL", "", "--public-url"},
		"plain http":     {"TIMETABLE_PUBLIC_URL", "http://timetable.example.org", "--public-url"},
		"with a path":    {"TIMETABLE_PUBLIC_URL", "https://example.org/timetable", "--public-url"},
		"no systems":     {"TIMETABLE_SYSTEMS", "", "--system"},
		"a directory's":  {"TIMETABLE_SYSTEMS", "bart,mdb-53", "mdb-53"},
		"a misspelling":  {"TIMETABLE_SYSTEMS", "bartt", "bartt"},
		"a bad database": {"TIMETABLE_DATABASE", os.DevNull + "/x.db", "--database"},
	} {
		t.Run(name, func(t *testing.T) {
			hostSettings(t)
			t.Setenv(tt.variable, tt.value)
			if _, _, err := hostCommandOutput(t); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%v, want %s named", err, tt.want)
			}
		})
	}
}

func TestHostAccounts(t *testing.T) {
	fakeBART(t)
	database := hostSettings(t)
	for _, args := range [][]string{{"invite", "Sam"}, {"accounts"}, {"sign-out", "Sam"}, {"delete", "Sam", "--yes"}, {"backup", filepath.Join(t.TempDir(), "b.db")}} {
		if _, _, err := hostCommandOutput(t, args...); err == nil || !strings.Contains(err.Error(), "--database") {
			t.Errorf("%v without a database: %v", args, err)
		}
	}
	if _, err := os.Stat(database); err == nil {
		t.Fatal("a command other than host made the database")
	}

	at, _, _ := start(t, "host")
	sam, alex := join(t, at, mustHost(t, "invite", "Sam")), join(t, at, mustHost(t, "invite", "Alex Doe"))
	sam.add("home", "HALL")
	if out := mustHost(t, "accounts"); !regexp.MustCompile(`(?s)Alex Doe +.*Sam +`).MatchString(out) {
		t.Errorf("accounts:\n%s", out)
	}
	// Another Sam must not get into the first one's account.
	if out, _, err := hostCommandOutput(t, "invite", "Sam"); err == nil || out != "" || !strings.Contains(err.Error(), "--again") {
		t.Errorf("a second Sam: %q %v", out, err)
	}
	if code, body, _ := join(t, at, mustHost(t, "invite", "Sam", "--again")).send(http.MethodGet, "/api/v1/departures", ""); code != http.StatusOK || !strings.Contains(body, "Town Hall") {
		t.Errorf("a new link for Sam: %d %s", code, body)
	}
	// Names differ by more than case, so any case finds the account.
	mustHost(t, "invite", "sAM", "--again")
	if _, _, err := hostCommandOutput(t, "invite", "Kim", "--again"); err == nil {
		t.Error("another link for an account that does not exist")
	}

	status := func(g *guest) int { code, _, _ := g.send(http.MethodGet, "/api/v1/account", ""); return code }
	mustHost(t, "sign-out", "sam")
	if got := []int{status(sam), status(alex)}; !cmp.Equal(got, []int{401, 200}) {
		t.Errorf("after signing out Sam: %v", got)
	}
	if _, _, err := hostCommandOutput(t, "delete", "Alex Doe"); err == nil || !strings.Contains(err.Error(), "--yes") || status(alex) != http.StatusOK {
		t.Errorf("deleting without --yes: %v", err)
	}
	mustHost(t, "delete", "Alex Doe", "--yes")
	if out := mustHost(t, "accounts"); status(alex) != http.StatusUnauthorized || strings.Contains(out, "Alex") || !strings.Contains(out, "Sam") {
		t.Errorf("after deleting Alex: %s", out)
	}
	for _, args := range [][]string{{"sign-out", "Kim"}, {"delete", "Kim", "--yes"}, {"invite"}, {"invite", "a\nb"}, {"delete", "--yes"}, {"accounts", "x"}, {"backup"}} {
		if _, _, err := hostCommandOutput(t, args...); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}

// A backup replaces the database.
func TestHostBackup(t *testing.T) {
	fakeBART(t)
	hostSettings(t)
	at, _, stop := start(t, "host")
	sam := join(t, at, mustHost(t, "invite", "Sam"))
	sam.add("home", "HALL")
	to := filepath.Join(t.TempDir(), "backup.db")
	mustHost(t, "backup", to)
	if _, _, err := hostCommandOutput(t, "backup", to); err == nil {
		t.Error("a backup replaced another")
	}
	mustHost(t, "delete", "Sam", "--yes")
	_ = stop()
	t.Setenv("TIMETABLE_DATABASE", to)
	sam.at, _, _ = start(t, "host")
	if code, body, _ := sam.send(http.MethodGet, "/api/v1/departures", ""); code != http.StatusOK || !strings.Contains(body, "Town Hall") {
		t.Errorf("from the backup: %d %s", code, body)
	}
}

func TestVisitorAddress(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("Fly-Client-IP", "2001:db8::7")
	for header, want := range map[string]string{"": "192.0.2.1:1234", "Fly-Client-IP": "2001:db8::7", "X-Real-IP": "192.0.2.1:1234"} {
		if got := visitorAddress(header)(r); got != want {
			t.Errorf("%q: %s, want %s", header, got, want)
		}
	}
}

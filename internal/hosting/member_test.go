package hosting

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/accounts"
	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func (d *device) version() string {
	d.t.Helper()
	return d.want(http.StatusOK, http.MethodGet, "/api/v1/config", "")["version"].(string)
}

func (d *device) add(name, system, stop string) {
	d.t.Helper()
	d.want(http.StatusCreated, http.MethodPost, "/api/v1/boards", fmt.Sprintf(`{"system": %q, "stop": %q, "name": %q}`, system, stop, name), "If-Match", d.version())
}

func (s *site) document(name string) string {
	s.t.Helper()
	text, err := s.store.Document(s.t.Context(), s.account(name).ID)
	if err != nil {
		s.t.Fatal(err)
	}
	return text
}

// reads are the routes that show something of an account.
var reads = []string{
	"/api/v1/departures", "/api/v1/departures?board=home", "/api/v1/status", "/api/v1/systems", "/api/v1/systems/bart", "/api/v1/agencies?q=bart",
	"/api/v1/systems/bart/stops?q=mill", "/api/v1/systems/bart/departures?stop=MILL", "/api/v1/config", "/api/v1/account", "/api/v1/account/export",
}

func TestAccountsAreApart(t *testing.T) {
	internet.reset(t, nil)
	s := newSite(t)
	sam, alex := s.member("Sam"), s.member("Alex")
	sam.add("home", "bart", "HALL")
	alex.add("home", "bart", "MILL")
	document, version := s.document("Sam"), strings.Trim(sam.version(), `"`)

	for _, path := range reads {
		w := alex.send(http.MethodGet, path, "")
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
		for _, theirs := range []string{"HALL", "Town Hall", "Sam", version} {
			if strings.Contains(w.Body.String(), theirs) {
				t.Errorf("%s shows Alex %q: %s", path, theirs, w.Body)
			}
		}
	}
	if w := sam.send(http.MethodGet, "/api/v1/departures", ""); !strings.Contains(w.Body.String(), "Town Hall") || strings.Contains(w.Body.String(), "Old Mill") {
		t.Errorf("Sam's departures: %s", w.Body)
	}

	var wg sync.WaitGroup
	for d, stop := range map[*device]string{sam: "Town Hall", alex: "Old Mill"} {
		for range 4 {
			mine := *d
			wg.Go(func() {
				for range 20 {
					if w := mine.send(http.MethodGet, "/api/v1/departures", ""); !strings.Contains(w.Body.String(), stop) {
						t.Errorf("want %s: %s", stop, w.Body)
					}
				}
			})
		}
	}
	wg.Wait()

	alex.want(http.StatusOK, http.MethodPatch, "/api/v1/boards/home", `{"name": "mill", "values": {"per_row": 2}}`, "If-Match", alex.version())
	alex.want(http.StatusOK, http.MethodPatch, "/api/v1/settings", `{"values": {"long_waits": "minutes"}}`, "If-Match", alex.version())
	alex.want(http.StatusPreconditionFailed, http.MethodDelete, "/api/v1/boards/mill", "", "If-Match", `"`+version+`"`)
	alex.want(http.StatusOK, http.MethodDelete, "/api/v1/boards/mill", "", "If-Match", alex.version())
	if got := s.document("Sam"); got != document {
		t.Errorf("Sam's boards are now %s", got)
	}
	if got := s.document("Alex"); strings.Contains(got, "[[boards]]") || !strings.Contains(got, "minutes") {
		t.Errorf("Alex's boards are now %s", got)
	}
}

func TestAccountsShareSystems(t *testing.T) {
	internet.reset(t, nil)
	s := newSite(t)
	sam, alex := s.member("Sam"), s.member("Alex")
	sam.add("home", "bart", "HALL")
	alex.add("work", "bart", "MILL")
	for _, d := range []*device{sam, alex} {
		if w := d.send(http.MethodGet, "/api/v1/departures", ""); !strings.Contains(w.Body.String(), "Harbor") {
			t.Errorf("no departures: %s", w.Body)
		}
	}
	if schedules, feeds := internet.count(".zip"), internet.count(".aspx"); schedules != 1 || feeds != 1 {
		t.Errorf("%d schedules and %d feeds were asked for, want one each", schedules, feeds)
	}
}

// A download can take longer than somebody waits for a save.
func TestSaveWhileTheScheduleLoads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		internet.reset(t, func(r *http.Request) error {
			if !strings.HasSuffix(r.URL.Path, ".zip") {
				return nil
			}
			select {
			case <-r.Context().Done():
				return r.Context().Err()
			case <-time.After(12 * time.Second):
				return nil
			}
		})
		s := newSite(t)
		sam, alex := s.member("Sam"), s.member("Alex")
		start := time.Now()
		got := sam.want(http.StatusCreated, http.MethodPost, "/api/v1/boards", `{"system": "bart", "stop": "HALL", "name": "home"}`, "If-Match", sam.version())
		if waited := time.Since(start); waited != 8*time.Second || fmt.Sprint(got["notes"]) != "[The stop could not be checked.]" {
			t.Errorf("after %v: %v", waited, got)
		}
		alex.add("work", "bart", "MILL")
		time.Sleep(time.Minute)
		for d, stop := range map[*device]string{sam: "Town Hall", alex: "Old Mill"} {
			if w := d.send(http.MethodGet, "/api/v1/departures", ""); !strings.Contains(w.Body.String(), stop) || !strings.Contains(w.Body.String(), "Harbor") {
				t.Errorf("want %s: %s", stop, w.Body)
			}
		}
		if n := internet.count(".zip"); n != 1 {
			t.Errorf("the schedule was asked for %d times, want once", n)
		}
		s.end()
	})
}

func TestDocumentsAreChecked(t *testing.T) {
	internet.reset(t, nil)
	s := newSite(t)
	d := s.member("Sam")
	for i := range 20 {
		d.add(fmt.Sprintf("b%d", i), "bart", "HALL")
	}
	before := s.document("Sam")
	for _, tt := range []struct {
		status                 int
		method, path, body, in string
	}{
		{422, "PATCH", "/settings", `{"values": {"clock.url": "http://192.0.2.7"}}`, "clock"},
		{422, "PATCH", "/boards/b1", `{"values": {"clock.layout": "rows"}}`, "clock"},
		{422, "PATCH", "/boards/b1", `{"values": {"clock.group": "direction", "clock.layout": "grid", "clock.remove_after": "1s"}}`, "clock"},
		{422, "PATCH", "/boards/b1", `{"values": {"window": "48h"}}`, "window"},
		{422, "PATCH", "/boards/b1", `{"values": {"destinations": ["${HOME}"]}}`, "boards"},
		{422, "POST", "/boards", `{"system": "bart", "stop": "HALL", "name": "x"}`, "boards"},
		{404, "POST", "/boards", `{"system": "tfl", "stop": "HALL", "name": "x"}`, ""},
		{404, "POST", "/boards", `{"system": "mdb-53", "stop": "HALL", "name": "x"}`, ""},
	} {
		got := d.want(tt.status, tt.method, "/api/v1"+tt.path, tt.body, "If-Match", d.version())
		if field, _ := got["field"].(string); field != tt.in {
			t.Errorf("%s %s: %v, want field %q", tt.path, tt.body, got, tt.in)
		}
	}
	if got := s.document("Sam"); got != before {
		t.Errorf("the boards changed: %s", got)
	}
	d.want(http.StatusOK, http.MethodDelete, "/api/v1/boards/b1", "", "If-Match", d.version())
	d.want(http.StatusUnprocessableEntity, http.MethodPost, "/api/v1/boards", `{"system": "bart", "stop": "HALL", "name": "x", "on_clock": false}`, "If-Match", d.version())
}

func TestIdleAccounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		internet.reset(t, nil)
		s := newSite(t)
		d := s.member("Sam")
		d.add("home", "bart", "HALL")
		version := d.version()
		id := s.account("Sam").ID
		acquire := func() (*member, func()) {
			m, done, err := s.members.acquire(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			return m, done
		}

		first, done := acquire()
		time.Sleep(2 * idleAfter)
		again, doneAgain := acquire()
		if again != first {
			t.Error("dropped during a request")
		}
		done()
		time.Sleep(2 * idleAfter)
		if m, done := acquire(); m != first {
			t.Error("dropped while another request goes on")
		} else {
			done()
		}
		doneAgain()
		time.Sleep(idleAfter - time.Second)
		if m, done := acquire(); m != first {
			t.Error("dropped too early")
		} else {
			done()
		}
		time.Sleep(idleAfter - time.Second)
		if s.members.count() != 1 {
			t.Error("an earlier wait dropped it")
		}
		time.Sleep(2 * time.Second)
		if s.members.count() != 0 {
			t.Error("never dropped")
		}

		asked := internet.count(".zip")
		d.want(http.StatusOK, http.MethodPatch, "/api/v1/boards/home", `{"values": {"per_row": 2}}`, "If-Match", version)
		if w := d.send(http.MethodGet, "/api/v1/departures", ""); !strings.Contains(w.Body.String(), "Town Hall") {
			t.Errorf("after a pause: %s", w.Body)
		}
		if internet.count(".zip") != asked+1 {
			t.Error("the system was kept open for nobody")
		}
		s.end()
	})
}

func TestDeletedWhileOpen(t *testing.T) {
	waiting, goOn := make(chan struct{}), make(chan struct{})
	var once sync.Once
	internet.reset(t, func(*http.Request) error {
		once.Do(func() { close(waiting) })
		<-goOn
		return nil
	})
	s := newSite(t)
	d := s.member("Sam")
	version, id := d.version(), s.account("Sam").ID
	late := *d
	answered := make(chan int)
	go func() {
		answered <- late.send(http.MethodPost, "/api/v1/boards", `{"system": "bart", "stop": "HALL", "name": "late"}`, "If-Match", version).Code
	}()
	<-waiting
	other := *d
	d.want(http.StatusNoContent, http.MethodDelete, "/api/v1/account", `{"name": "Sam"}`)
	close(goOn)
	if code := <-answered; code != http.StatusUnauthorized {
		t.Errorf("a late save is answered with %d, want 401", code)
	}
	other.want(http.StatusUnauthorized, http.MethodGet, "/api/v1/departures", "")
	if _, err := s.store.Document(t.Context(), id); !errors.Is(err, accounts.ErrNoAccount) {
		t.Errorf("the account is back: %v", err)
	}
	if n := s.members.count(); n != 0 {
		t.Errorf("%d accounts are open", n)
	}
}

func TestUnlistedBoardCanBeRemoved(t *testing.T) {
	internet.reset(t, nil)
	s := newSite(t)
	d := s.member("Sam")
	text := "[[boards]]\nname = \"old\"\nsystem = \"tfl\"\nstop = \"1\"\n\n[[boards]]\nname = \"home\"\nsystem = \"bart\"\nstop = \"HALL\"\n"
	if err := s.store.SaveDocument(t.Context(), s.account("Sam").ID, "", text); err != nil {
		t.Fatal(err)
	}
	if w := d.send(http.MethodGet, "/api/v1/departures", ""); !strings.Contains(w.Body.String(), "not offered here") || !strings.Contains(w.Body.String(), "Town Hall") {
		t.Errorf("departures: %s", w.Body)
	}
	d.want(http.StatusOK, http.MethodPatch, "/api/v1/boards/home", `{"values": {"per_row": 2}}`, "If-Match", d.version())
	d.want(http.StatusOK, http.MethodDelete, "/api/v1/boards/old", "", "If-Match", d.version())
	if got := s.document("Sam"); strings.Contains(got, "tfl") || !strings.Contains(got, "per_row = 2") {
		t.Errorf("boards: %s", got)
	}
}

func TestNoEnvironment(t *testing.T) {
	internet.reset(t, nil)
	t.Setenv("CTA_API_KEY", "leaked")
	s := newSite(t)
	d := s.member("Sam")
	d.add("home", "cta", "HALL")
	if w := d.send(http.MethodGet, "/api/v1/departures", ""); !strings.Contains(w.Body.String(), `"schedule_only":[{"system":"cta"}]`) {
		t.Errorf("the key in the environment was used: %s", w.Body)
	}
	folder, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range append(slices.Clone(reads), "/api/v1/systems/cta", "/api/v1/systems/cta/departures?stop=HALL") {
		w := d.send(http.MethodGet, path, "")
		for _, secret := range []string{"leaked", folder, "accounts.db"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Errorf("%s tells %s: %s", path, secret, w.Body)
			}
		}
	}
}

// A member cannot set the key that the first board of a system lacks.
func TestUnsetKeysAreNotNamed(t *testing.T) {
	internet.reset(t, nil)
	s := newSite(t)
	d := s.member("Sam")
	w := d.send(http.MethodPost, "/api/v1/boards", `{"system": "cta", "stop": "HALL", "name": "home"}`, "If-Match", d.version())
	if w.Code != http.StatusCreated || strings.Contains(w.Body.String(), "unset") || strings.Contains(w.Body.String(), "CTA_API_KEY") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestMemberLogs(t *testing.T) {
	internet.reset(t, func(*http.Request) error { return errors.New("the cause") })
	s := newSite(t)
	d := s.member("Findable")
	d.add("myhome", "bart", "HALL")
	d.send(http.MethodGet, "/api/v1/departures", "")
	d.send(http.MethodGet, "/api/v1/systems/bart/departures?stop=HALL", "")
	d.send(http.MethodGet, "/api/v1/systems/bart/stops?q=secretplace", "")
	d.send(http.MethodGet, "/api/v1/systems/bart/departures?stop=12:ELMSTREET", "")
	d.send(http.MethodGet, "/api/v1/systems/bart/departures?stop=a(b)c(ELMSTREET", "")
	d.want(http.StatusOK, http.MethodPatch, "/api/v1/boards/myhome", `{"values": {"per_row": 2}}`, "If-Match", d.version())
	log := s.log.String()
	if !strings.Contains(log, "the cause") || !strings.Contains(log, "www.bart.gov") || !strings.Contains(log, "changed in the browser") {
		t.Errorf("the log lacks what went wrong: %s", log)
	}
	for _, private := range []string{"Findable", "myhome", "HALL", "ELMSTREET", "secretplace", "/api/", "account=", d.cookie.Value} {
		if strings.Contains(log, private) {
			t.Errorf("the log has %q: %s", private, log)
		}
	}
}

func TestPrivate(t *testing.T) {
	var b lines
	log := PrivateLog(slog.New(slog.NewTextHandler(&b, nil)))
	timeout := errors.New("timeout")
	problem := &transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://feeds.example.org/stops/HALL?stop=HALL", Detail: "no HALL"}
	errs := []error{
		fmt.Errorf("stop HALL: %w", timeout), fmt.Errorf("boards[3] (HALL): %w", timeout), fmt.Errorf("stop a(b)c(HALL: %w", timeout),
		errors.Join(fmt.Errorf("stop A: %w", timeout), fmt.Errorf("%w %q", transit.ErrUnknownStop, "HALL")),
		fmt.Errorf("HALL: GET https://feeds.example.org/HALL: %w", timeout), errors.New(`no board "a \" HALL"`), fmt.Errorf("stop HALL: %w", problem),
	}
	for _, err := range errs {
		log.With(slog.String("board", "HALL")).Warn("x", logs.Err(err), logs.Stop("HALL"), slog.Group("g", slog.Any("stops", "HALL")), slog.Int("kept", 7))
	}
	got := b.String()
	if strings.Contains(got, "HALL") || strings.Count(got, "timeout") != 5 || strings.Count(got, "kept=7") != len(errs) {
		t.Errorf("log: %s", got)
	}
	for _, kept := range []string{"unknown stop", "feeds.example.org", "status=403"} {
		if !strings.Contains(got, kept) {
			t.Errorf("the log lacks %s: %s", kept, got)
		}
	}
}

func TestSearchLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		internet.reset(t, nil)
		s := newSite(t)
		sam, alex := s.member("Sam"), s.member("Alex")
		paths := []string{"/agencies?q=bart", "/systems/bart/stops?q=hall", "/systems/bart", "/systems/bart/departures?stop=HALL"}
		for i := range 60 {
			sam.want(http.StatusOK, http.MethodGet, "/api/v1"+paths[i%len(paths)], "")
		}
		for _, path := range paths {
			if w := sam.send(http.MethodGet, "/api/v1"+path, ""); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
				t.Errorf("%s: %d", path, w.Code)
			}
		}
		sam.want(http.StatusTooManyRequests, http.MethodPost, "/api/v1/boards", "{}")
		sam.want(http.StatusTooManyRequests, http.MethodPost, "/api/v1/account/links", "")
		for range 100 {
			sam.want(http.StatusOK, http.MethodGet, "/api/v1/departures", "")
		}
		sam.want(http.StatusTooManyRequests, http.MethodGet, "/api/v1/config", "")
		alex.want(http.StatusOK, http.MethodGet, "/api/v1"+paths[0], "")
		time.Sleep(time.Minute)
		sam.want(http.StatusOK, http.MethodGet, "/api/v1"+paths[0], "")
		s.end()
	})
}

// Each of these is a race that a request can lose by a hair.
func TestLateForAMember(t *testing.T) {
	internet.reset(t, nil)
	s := newSite(t)
	d := s.member("Sam")
	d.add("home", "bart", "HALL")
	id := s.account("Sam").ID
	m, done, err := s.members.acquire(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	done()
	ended := m.waits
	if _, done, err = s.members.acquire(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	done()
	if s.members.expire(id, m, ended); s.members.count() != 1 {
		t.Error("a wait that ended just before a request dropped its account")
	}

	f, err := s.members.read(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SaveDocument(t.Context(), id, f.Text, f.Text+"# elsewhere\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.members.save(id, m, f, f.Text+"# here\n"); !errors.Is(err, configedit.ErrChanged) {
		t.Errorf("saving over another process's change: %v", err)
	}

	if err := s.store.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if err := s.members.save(id, m, f, f.Text+"# here\n"); err == nil || err.Error() != signInFirst {
		t.Errorf("saving for an account deleted just before: %v", err)
	}
	s.members.drop(id)
	if st := m.state(s.app, f.File); !errors.Is(st.OpenErr, app.ErrNoBoards) {
		t.Errorf("a save opened the systems of an account that is gone: %v", st.OpenErr)
	}
}

// texts collects what v, an answer, has to read: no names of fields.
func texts(v any) []string {
	var out []string
	switch v := v.(type) {
	case string:
		out = append(out, v)
	case []any:
		for _, e := range v {
			out = append(out, texts(e)...)
		}
	case map[string]any:
		for _, e := range v {
			out = append(out, texts(e)...)
		}
	}
	return out
}

func TestGuestWords(t *testing.T) {
	internet.reset(t, nil)
	s := newSite(t)
	d := s.member("Sam")
	d.add("home", "cta", "HALL")
	d.add("work", "bart", "HALL")
	stale := d.version()
	var said []string
	ask := func(method, path, body string, headers ...string) {
		t.Helper()
		var v any
		if err := json.Unmarshal(d.send(method, "/api/v1"+path, body, headers...).Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if m, ok := v.(map[string]any); ok {
			// Help for the settings is the terminal's, and the pages have their own.
			delete(m, "settings")
		}
		said = append(said, texts(v)...)
	}
	all := append(slices.Clone(reads), "/api/v1/systems/cta", "/api/v1/systems/cta/departures?stop=HALL", "/api/v1/systems/cta/stops?q=hall")
	look := func() {
		for _, path := range all {
			if path != "/api/v1/account/export" {
				ask(http.MethodGet, strings.TrimPrefix(path, "/api/v1"), "")
			}
		}
	}
	look()
	ask(http.MethodPatch, "/boards/home", `{"values": {"per_row": 2}}`, "If-Match", stale)
	ask(http.MethodPatch, "/boards/home", `{"values": {"per_row": 3}}`, "If-Match", stale)
	ask(http.MethodPost, "/boards", `{"system": "cta", "stop": "MILL", "name": "x"}`, "If-Match", d.version())
	s.Close()
	internet.reset(t, func(*http.Request) error { return errors.New("the cause") })
	s.app.Pool = &source.Pool{}
	look()
	text := strings.Join(said, "\n")
	for _, no := range []string{"The log", "file", "onfiguration", "TIMETABLE_", "_KEY", "where Urbanist Timetable runs"} {
		if strings.Contains(text, no) {
			t.Errorf("a guest reads %q in:\n%s", no, text)
		}
	}
	for _, want := range []string{"Try again later.", "Your boards changed on another device"} {
		if !strings.Contains(text, want) {
			t.Errorf("nobody says %q:\n%s", want, text)
		}
	}
	for _, v := range d.want(http.StatusOK, http.MethodGet, "/api/v1/config", "")["settings"].([]any) {
		if key := v.(map[string]any)["key"].(string); strings.HasPrefix(key, "clock.") {
			t.Errorf("%s is offered where there is no clock", key)
		}
	}
}

func TestBoardsThatCannotBeRead(t *testing.T) {
	s := newSite(t)
	d := s.member("Sam")
	if err := s.store.SaveDocument(t.Context(), s.account("Sam").ID, "", "[[boards"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/departures", "/api/v1/config"} {
		if got := d.want(http.StatusConflict, http.MethodGet, path, "")["detail"]; got != "Your boards cannot be read. Tell the person who invited you." {
			t.Errorf("%s: %v", path, got)
		}
	}
	if got := strings.Count(s.log.String(), "\n"); got != 1 {
		t.Errorf("%d lines, want 1: %s", got, s.log)
	}
}

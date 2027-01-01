package accounts

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

const day = 24 * time.Hour

// clock is a time that the test sets.
type clock struct{ at atomic.Int64 }

func newClock() *clock {
	c := &clock{}
	c.at.Store(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC).Unix())
	return c
}

func (c *clock) now() time.Time       { return time.Unix(c.at.Load(), 0).UTC() }
func (c *clock) pass(d time.Duration) { c.at.Add(int64(d / time.Second)) }

func openStore(t *testing.T, path string, c *clock) *Store {
	t.Helper()
	s, err := Open(t.Context(), path, c.now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	c := newClock()
	return openStore(t, filepath.Join(t.TempDir(), "accounts.db"), c), c
}

func must[T any](t *testing.T) func(v T, err error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// member is a new account, signed in once.
func member(t *testing.T, s *Store, name string) (session string, a Account) {
	t.Helper()
	link := must[string](t)(s.Invite(t.Context(), name))
	session, a, err := s.SignIn(t.Context(), link, "Safari on iPhone")
	if err != nil {
		t.Fatal(err)
	}
	return session, a
}

func TestInvite(t *testing.T) {
	s, c := newStore(t)
	token, a := member(t, s, "Sam")
	got := must[Session](t)(s.Session(t.Context(), token))
	want := Session{ID: got.ID, Account: a, Device: "Safari on iPhone", Created: c.now(), Seen: c.now()}
	if diff := cmp.Diff(want, got); diff != "" || a.Name != "Sam" || !a.LastSeen.Equal(c.now()) {
		t.Errorf("session of %+v (-want +got):\n%s", a, diff)
	}
	for name, want := range map[string]error{
		"sam": ErrNameTaken, "": ErrBadName, " ": ErrBadName, strings.Repeat("é", 65): ErrBadName, "a\nb": ErrBadName,
		"a\u2028b": ErrBadName, "Sam\u200b": ErrBadName, "\u202eSam": ErrBadName, "Zoë van Dijk": nil,
		strings.Repeat("é", 64): nil,
	} {
		if _, err := s.Invite(t.Context(), name); !errors.Is(err, want) {
			t.Errorf("Invite(%q) = %v, want %v", name, err, want)
		}
	}
}

func TestAccounts(t *testing.T) {
	s, c := newStore(t)
	must[string](t)(s.Invite(t.Context(), "Zoe"))
	c.pass(time.Hour)
	_, alex := member(t, s, "alex")
	all := must[[]Account](t)(s.Accounts(t.Context()))
	want := []Account{alex, {ID: all[1].ID, Name: "Zoe", Created: c.now().Add(-time.Hour)}}
	if diff := cmp.Diff(want, all); diff != "" {
		t.Errorf("accounts (-want +got):\n%s", diff)
	}
}

func TestLinksWorkOnce(t *testing.T) {
	s, c := newStore(t)
	link := must[string](t)(s.Invite(t.Context(), "Sam"))
	var in atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_, _, err := s.SignIn(t.Context(), link, "")
			if err == nil {
				in.Add(1)
			} else if !errors.Is(err, ErrBadLink) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if in.Load() != 1 {
		t.Errorf("%d signed in with one link", in.Load())
	}
	late := must[string](t)(s.Invite(t.Context(), "Late"))
	c.pass(InviteLasts)
	for what, bad := range map[string]string{"used": link, "expired": late, "made up": newToken(), "empty": ""} {
		if _, _, err := s.SignIn(t.Context(), bad, ""); !errors.Is(err, ErrBadLink) {
			t.Errorf("%s: %v, want ErrBadLink", what, err)
		}
	}
	if _, err := s.NewLink(t.Context(), 999, DeviceLasts); !errors.Is(err, ErrNoAccount) {
		t.Errorf("a link to no account: %v", err)
	}
}

func TestSessionsLastWhileUsed(t *testing.T) {
	s, c := newStore(t)
	token, _ := member(t, s, "Sam")
	for range 4 {
		c.pass(100 * day)
		if got := must[Session](t)(s.Session(t.Context(), token)); !got.Renewed || !got.Seen.Equal(c.now()) {
			t.Errorf("%+v, want it renewed now", got)
		}
	}
	renewed := c.now()
	c.pass(23 * time.Hour)
	if got := must[Session](t)(s.Session(t.Context(), token)); got.Renewed || !got.Seen.Equal(renewed) {
		t.Errorf("%+v, want it renewed once a day", got)
	}
	c.at.Store(renewed.Add(SessionLasts).Unix())
	for _, bad := range []string{token, newToken(), ""} {
		if _, err := s.Session(t.Context(), bad); !errors.Is(err, ErrNoSession) {
			t.Errorf("session %q: %v, want ErrNoSession", bad, err)
		}
	}
}

func TestEndSession(t *testing.T) {
	s, c := newStore(t)
	phone, sam := member(t, s, "Sam")
	other, alex := member(t, s, "Alex")
	c.pass(time.Minute)
	laptop, _, err := s.SignIn(t.Context(), must[string](t)(s.NewLink(t.Context(), sam.ID, DeviceLasts)), "Firefox on Linux")
	if err != nil {
		t.Fatal(err)
	}
	all := must[[]Session](t)(s.Sessions(t.Context(), sam.ID))
	if len(all) != 2 || all[0].Device != "Firefox on Linux" || all[1].Device != "Safari on iPhone" || all[0].Account.Name != "Sam" {
		t.Fatalf("sessions %+v, want the laptop, then the phone", all)
	}
	theirs := must[Session](t)(s.Session(t.Context(), other))
	if err := s.EndSession(t.Context(), sam.ID, theirs.ID); !errors.Is(err, ErrNoSession) {
		t.Errorf("ending another's session: %v", err)
	}
	must[Session](t)(s.Session(t.Context(), other))
	if err := s.EndSession(t.Context(), sam.ID, all[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(t.Context(), phone); !errors.Is(err, ErrNoSession) {
		t.Errorf("the phone after its end: %v", err)
	}
	must[Session](t)(s.Session(t.Context(), laptop))

	third, _, err := s.SignIn(t.Context(), must[string](t)(s.NewLink(t.Context(), sam.ID, DeviceLasts)), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EndOthers(t.Context(), sam.ID, all[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(t.Context(), third); !errors.Is(err, ErrNoSession) {
		t.Errorf("the third after EndOthers: %v", err)
	}
	must[Session](t)(s.Session(t.Context(), laptop))
	if n := len(must[[]Session](t)(s.Sessions(t.Context(), alex.ID))); n != 1 {
		t.Errorf("Alex has %d sessions, want 1", n)
	}
}

func TestSignOut(t *testing.T) {
	s, _ := newStore(t)
	token, sam := member(t, s, "Sam")
	other, alex := member(t, s, "Alex")
	link := must[string](t)(s.NewLink(t.Context(), sam.ID, InviteLasts))
	theirs := must[string](t)(s.NewLink(t.Context(), alex.ID, InviteLasts))
	if err := s.SaveDocument(t.Context(), sam.ID, "", "boards"); err != nil {
		t.Fatal(err)
	}
	if err := s.SignOut(t.Context(), sam.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(t.Context(), token); !errors.Is(err, ErrNoSession) {
		t.Errorf("session: %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), link, ""); !errors.Is(err, ErrBadLink) {
		t.Errorf("unused link: %v", err)
	}
	must[Session](t)(s.Session(t.Context(), other))
	if _, _, err := s.SignIn(t.Context(), theirs, ""); err != nil {
		t.Errorf("Alex's link: %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), must[string](t)(s.NewLink(t.Context(), sam.ID, InviteLasts)), ""); err != nil {
		t.Errorf("a new link: %v", err)
	}
	if got := must[string](t)(s.Document(t.Context(), sam.ID)); got != "boards" {
		t.Errorf("document %q", got)
	}
	if err := s.SignOut(t.Context(), 999); !errors.Is(err, ErrNoAccount) {
		t.Errorf("no account: %v", err)
	}
}

func TestDocuments(t *testing.T) {
	s, _ := newStore(t)
	_, sam := member(t, s, "Sam")
	_, alex := member(t, s, "Alex")
	for _, step := range []struct {
		old, text string
		err       error
	}{{"", "one", nil}, {"", "late", ErrChanged}, {"one", "two", nil}, {"two", "two", nil}} {
		if err := s.SaveDocument(t.Context(), sam.ID, step.old, step.text); !errors.Is(err, step.err) {
			t.Errorf("%q to %q: %v, want %v", step.old, step.text, err, step.err)
		}
	}
	if got := must[string](t)(s.Document(t.Context(), sam.ID)); got != "two" {
		t.Errorf("Sam's document %q", got)
	}
	if got := must[string](t)(s.Document(t.Context(), alex.ID)); got != "" {
		t.Errorf("Alex's document %q", got)
	}
	if _, err := s.Document(t.Context(), 999); !errors.Is(err, ErrNoAccount) {
		t.Errorf("no account: %v", err)
	}
}

func TestDelete(t *testing.T) {
	s, _ := newStore(t)
	token, sam := member(t, s, "Sam")
	link := must[string](t)(s.NewLink(t.Context(), sam.ID, InviteLasts))
	if err := s.SaveDocument(t.Context(), sam.ID, "", "boards"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), sam.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(t.Context(), token); !errors.Is(err, ErrNoSession) {
		t.Errorf("session: %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), link, ""); !errors.Is(err, ErrBadLink) {
		t.Errorf("link: %v", err)
	}
	if err := s.SaveDocument(t.Context(), sam.ID, "boards", "late"); !errors.Is(err, ErrNoAccount) {
		t.Errorf("a late save: %v", err)
	}
	if err := s.Delete(t.Context(), sam.ID); !errors.Is(err, ErrNoAccount) {
		t.Errorf("deleting again: %v", err)
	}
	_, again := member(t, s, "Sam")
	if got := must[string](t)(s.Document(t.Context(), again.ID)); again.ID == sam.ID || got != "" {
		t.Errorf("the new Sam has ID %d and document %q", again.ID, got)
	}
}

func TestOnlyHashesAreStored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.db")
	s := openStore(t, path, newClock())
	link := must[string](t)(s.Invite(t.Context(), "Findable"))
	session, sam, err := s.SignIn(t.Context(), link, "")
	if err != nil {
		t.Fatal(err)
	}
	unused := must[string](t)(s.NewLink(t.Context(), sam.ID, DeviceLasts))
	var all []byte
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b...)
	}
	if !bytes.Contains(all, []byte("Findable")) {
		t.Fatal("the files do not hold what was written")
	}
	for what, token := range map[string]string{"used link": link, "session": session, "unused link": unused} {
		if bytes.Contains(all, []byte(token)) {
			t.Errorf("the %s is in the database", what)
		}
	}
}

func TestTwoProcesses(t *testing.T) {
	path, c := filepath.Join(t.TempDir(), "accounts.db"), newClock()
	site, command := openStore(t, path, c), openStore(t, path, c)
	link := must[string](t)(command.Invite(t.Context(), "Sam"))
	if _, _, err := site.SignIn(t.Context(), link, ""); err != nil {
		t.Error(err)
	}
	var wg sync.WaitGroup
	for i, s := range []*Store{site, command} {
		wg.Go(func() {
			for j := range 20 {
				if _, err := s.Invite(t.Context(), strings.Repeat("x", i+1)+strings.Repeat("y", j)); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()

	// Reading before it writes, a transaction must have its turn from the start.
	for _, s := range []*Store{site, command} {
		id := must[[]Account](t)(s.Accounts(t.Context()))[0].ID
		if s == command {
			id++
		}
		wg.Go(func() {
			old := ""
			for range 50 {
				text := old + "x"
				if err := s.SaveDocument(t.Context(), id, old, text); err != nil {
					t.Error(err)
					return
				}
				old = text
			}
		})
	}
	wg.Wait()
}

func TestOpenTogether(t *testing.T) {
	var wg sync.WaitGroup
	for range 10 {
		path, c := filepath.Join(t.TempDir(), "accounts.db"), newClock()
		for range 4 {
			wg.Go(func() {
				s, err := Open(t.Context(), path, c.now)
				if err != nil {
					t.Error(err)
					return
				}
				_ = s.Close()
			})
		}
	}
	wg.Wait()
}

func TestExpiredAreForgotten(t *testing.T) {
	s, c := newStore(t)
	_, sam := member(t, s, "Sam")
	must[string](t)(s.NewLink(t.Context(), sam.ID, DeviceLasts))
	c.pass(SessionLasts)
	if got := must[[]Session](t)(s.Sessions(t.Context(), sam.ID)); len(got) != 0 {
		t.Errorf("sessions %+v", got)
	}
	if got := must[[]Account](t)(s.Accounts(t.Context())); !got[0].LastSeen.IsZero() {
		t.Errorf("accounts %+v", got)
	}
	member(t, s, "Alex")
	for table, want := range map[string]int{"links": 0, "sessions": 1} {
		var n int
		if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != want {
			t.Errorf("%d %s, %v, want %d", n, table, err, want)
		}
	}
}

// The trigger stands for a session that ends just before it is renewed.
func TestSessionEndsDuringItsRenewal(t *testing.T) {
	s, c := newStore(t)
	token, _ := member(t, s, "Sam")
	c.pass(2 * day)
	if _, err := s.db.ExecContext(t.Context(), `CREATE TRIGGER gone BEFORE UPDATE ON sessions BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(t.Context(), token); !errors.Is(err, ErrNoSession) {
		t.Errorf("%v, want ErrNoSession", err)
	}
}

// A full disk, which query_only stands for, can still be read.
func TestReadOnly(t *testing.T) {
	s, c := newStore(t)
	token, a := member(t, s, "Sam")
	var told []error
	s.OnWrite = func(err error) { told = append(told, err) }
	set := func(pragma string) {
		t.Helper()
		if _, err := s.db.ExecContext(t.Context(), pragma); err != nil {
			t.Fatal(err)
		}
	}
	set("PRAGMA query_only = 1")
	c.pass(2 * day)
	seen := c.now().Add(-2 * day)
	if got, err := s.Session(t.Context(), token); err != nil || got.Account.ID != a.ID || got.Renewed || !got.Seen.Equal(seen) {
		t.Errorf("%+v, %v; want the session, not renewed", got, err)
	}
	if err := s.Ping(t.Context()); err != nil {
		t.Errorf("Ping: %v", err)
	}
	if _, err := s.NewLink(t.Context(), a.ID, DeviceLasts); err == nil {
		t.Error("a link was made")
	}
	if len(told) != 2 || told[0] == nil || told[1] == nil {
		t.Errorf("told %v, want two failures", told)
	}
	set("PRAGMA query_only = 0")
	told = nil
	if got := must[Session](t)(s.Session(t.Context(), token)); !got.Renewed {
		t.Errorf("%+v, want it renewed", got)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, _ = s.NewLink(canceled, a.ID, DeviceLasts)
	_, _, _ = s.SignIn(t.Context(), "made up", "")
	if len(told) != 1 || told[0] != nil {
		t.Errorf("told %v, want one success", told)
	}
}

func TestPingNeedsTheTables(t *testing.T) {
	for _, table := range []string{"sessions", "accounts"} {
		s, _ := newStore(t)
		if err := s.Ping(t.Context()); err != nil {
			t.Errorf("without accounts: %v", err)
		}
		if _, err := s.db.ExecContext(t.Context(), "DROP TABLE "+table); err != nil {
			t.Fatal(err)
		}
		if err := s.Ping(t.Context()); err == nil {
			t.Errorf("without the table %s: no error", table)
		}
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	// Characters that mean something in the address of a database.
	path, c := filepath.Join(dir, "a b?c#d%.db"), newClock()
	s := openStore(t, path, c)
	member(t, s, "Sam")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("file %v, %v, want mode 0600", info, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// As a restored backup can be.
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // the test is about this
		t.Fatal(err)
	}
	if all := must[[]Account](t)(openStore(t, path, c).Accounts(t.Context())); len(all) != 1 {
		t.Errorf("accounts after opening again: %+v", all)
	}
	for _, suffix := range []string{"", "-wal"} {
		if info, err := os.Stat(path + suffix); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("opened again, %q: %v, %v, want mode 0600", suffix, info, err)
		}
	}
	missing := filepath.Join(dir, "no", "accounts.db")
	if _, err := Open(t.Context(), missing, c.now); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("no folder: %v", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(ended, filepath.Join(dir, "x.db"), c.now); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}

// Whoever holds a lost device may have made a link with it.
func TestEndingADeviceCancelsLinks(t *testing.T) {
	for name, end := range map[string]func(s *Store, sam, lost, kept int64) error{
		"one":    func(s *Store, sam, lost, _ int64) error { return s.EndSession(t.Context(), sam, lost) },
		"others": func(s *Store, sam, _, kept int64) error { return s.EndOthers(t.Context(), sam, kept) },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			lost, sam := member(t, s, "Sam")
			_, alex := member(t, s, "Alex")
			kept, _, err := s.SignIn(t.Context(), must[string](t)(s.NewLink(t.Context(), sam.ID, DeviceLasts)), "")
			if err != nil {
				t.Fatal(err)
			}
			link := must[string](t)(s.NewLink(t.Context(), sam.ID, DeviceLasts))
			theirs := must[string](t)(s.NewLink(t.Context(), alex.ID, DeviceLasts))
			lostID, keptID := must[Session](t)(s.Session(t.Context(), lost)).ID, must[Session](t)(s.Session(t.Context(), kept)).ID
			if err := s.EndSession(t.Context(), alex.ID, lostID); !errors.Is(err, ErrNoSession) {
				t.Fatal(err)
			}
			if err := end(s, sam.ID, lostID, keptID); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.SignIn(t.Context(), link, ""); !errors.Is(err, ErrBadLink) {
				t.Errorf("the link still works: %v", err)
			}
			if _, _, err := s.SignIn(t.Context(), theirs, ""); err != nil {
				t.Errorf("Alex's link: %v", err)
			}
		})
	}
}

func TestNewLinkRemovesExpired(t *testing.T) {
	s, c := newStore(t)
	_, sam := member(t, s, "Sam")
	for range 3 {
		must[string](t)(s.NewLink(t.Context(), sam.ID, DeviceLasts))
	}
	c.pass(DeviceLasts)
	must[string](t)(s.NewLink(t.Context(), sam.ID, DeviceLasts))
	var left int
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM links`).Scan(&left); err != nil || left != 1 {
		t.Errorf("%d links, want the new one alone: %v", left, err)
	}
}

func TestBackup(t *testing.T) {
	s, c := newStore(t)
	_, sam := member(t, s, "Sam")
	document := ""
	stop, writing := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				writing <- nil
				return
			default:
				if err := s.SaveDocument(context.Background(), sam.ID, document, document+"#"); err != nil {
					writing <- err
					return
				}
				document += "#"
			}
		}
	}()
	path := filepath.Join(t.TempDir(), "backup.db")
	if err := s.Backup(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	close(stop)
	if err := <-writing; err != nil {
		t.Errorf("writing meanwhile: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v %v, want a file for its owner alone", info, err)
	}
	if err := s.Backup(t.Context(), path); !errors.Is(err, fs.ErrExist) {
		t.Errorf("over another file: %v", err)
	}
	b := openStore(t, path, c)
	all := must[[]Account](t)(b.Accounts(t.Context()))
	if len(all) != 1 || all[0].Name != "Sam" || strings.Trim(must[string](t)(b.Document(t.Context(), sam.ID)), "#") != "" {
		t.Errorf("accounts in the backup: %+v", all)
	}
}

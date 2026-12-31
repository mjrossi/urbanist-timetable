package reload_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/reload"
)

const (
	gone = "(gone)"
	bad  = "(unreadable)"
)

func TestWatcher(t *testing.T) {
	write := func(s string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	replace := func(t *testing.T, path string) {
		write("two")(t, path+".new")
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(t *testing.T, path string) {
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	folder := func(t *testing.T, path string) {
		remove(t, path)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	type step = func(*testing.T, string)
	tests := map[string]struct {
		// first is done before the watcher starts, and one of steps 1s after
		// each check.
		first step
		steps []step
		want  []string
	}{
		"unchanged":                 {write("one"), nil, []string{"one"}},
		"saved without a change":    {write("one"), []step{write("one")}, []string{"one"}},
		"changed":                   {write("one"), []step{write("two")}, []string{"one", "two"}},
		"replaced":                  {write("one"), []step{replace}, []string{"one", "two"}},
		"still being written":       {write("one"), []step{write("t"), write("tw"), write("two")}, []string{"one", "two"}},
		"undone before the second":  {write("one"), []step{write("two"), write("one")}, []string{"one"}},
		"undone later":              {write("one"), []step{write("two"), nil, write("one")}, []string{"one", "two", "one"}},
		"deleted and made again":    {write("one"), []step{remove, nil, write("one")}, []string{"one", gone, "one"}},
		"missing at first":          {remove, []step{nil, write("one")}, []string{gone, "one"}},
		"cannot be read any longer": {write("one"), []step{folder}, []string{"one", bad}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			tt.first(t, path)
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				var mu sync.Mutex
				var got []string
				w, first, firstErr := reload.New(path, 0)
				w.Changed = func(b []byte, err error) {
					mu.Lock()
					defer mu.Unlock()
					switch {
					case errors.Is(err, fs.ErrNotExist):
						got = append(got, gone)
					case err != nil:
						got = append(got, bad)
					default:
						got = append(got, string(b))
					}
				}
				w.Changed(first, firstErr)
				done := make(chan struct{})
				go func() { defer close(done); w.Run(ctx) }()
				synctest.Wait()
				mu.Lock()
				if len(got) != 1 {
					t.Errorf("%d calls at the start, want 1", len(got))
				}
				mu.Unlock()
				time.Sleep(time.Second)
				for _, s := range tt.steps {
					if s != nil {
						s(t, path)
					}
					time.Sleep(5 * time.Second)
				}
				// A change is reported within 10 s.
				time.Sleep(5 * time.Second)
				cancel()
				<-done
				if diff := cmp.Diff(tt.want, got); diff != "" {
					t.Errorf("calls (-want +got):\n%s", diff)
				}
			})
		})
	}
}

func TestLook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	save := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	save("one")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var got []string
		w, first, _ := reload.New(path, 0)
		got = append(got, string(first))
		w.Changed = func(b []byte, _ error) { got = append(got, string(b)) }
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		synctest.Wait()
		w.Look()
		save("two")
		w.Look()
		if diff := cmp.Diff([]string{"one", "two"}, got); diff != "" {
			t.Errorf("right after a save (-want +got):\n%s", diff)
		}
		time.Sleep(20 * time.Second)
		// Undone before the next read.
		save("three")
		w.Look()
		save("two")
		time.Sleep(20 * time.Second)
		cancel()
		<-done
		if diff := cmp.Diff([]string{"one", "two", "three", "two"}, got); diff != "" {
			t.Errorf("later (-want +got):\n%s", diff)
		}
	})
}

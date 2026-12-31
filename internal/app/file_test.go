package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func write(t *testing.T, path, src string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadForChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	a := &App{ConfigPath: path}
	if f, err := a.ReadForChange(); err != nil || f.Exists || f.Text != configedit.Header || f.BoardNames() != nil {
		t.Errorf("no file: %+v, %v", f, err)
	}
	write(t, path, demoBoards)
	if f, err := a.ReadForChange(); err != nil || !f.Exists || f.Path != path || f.Text != demoBoards || len(f.BoardNames()) != 2 {
		t.Errorf("a file: %+v, %v", f, err)
	}
	write(t, path, strings.Replace(demoBoards, "per_row = 2", "per_row = -2", 1))
	if _, err := a.ReadForChange(); err == nil || !strings.HasPrefix(err.Error(), "fix "+path+" first: ") {
		t.Errorf("a value that is not valid: %v", err)
	}
	write(t, path, "[[boards]]\nname = \"a\"\n[[boards.stops]]\nprovider = \"demo\"\nstop = \"1\"\n")
	if _, err := a.ReadForChange(); !errors.Is(err, configedit.ErrOldFormat) {
		t.Errorf("the old format: %v", err)
	}
	link := filepath.Join(t.TempDir(), "link.toml")
	if err := os.Symlink(link+".none", link); err != nil {
		t.Fatal(err)
	}
	if _, err := (&App{ConfigPath: link}).ReadForChange(); !errors.Is(err, ErrDanglingLink) {
		t.Errorf("a dangling link: %v", err)
	}
}

func TestSave(t *testing.T) {
	const edited = "# edited meanwhile\n"
	tests := map[string]struct {
		before, meanwhile, want string
		changed                 bool
	}{
		"replaces":                  {demoBoards, "", "# new\n", false},
		"creates":                   {"", "", "# new\n", false},
		"edited since it was read":  {demoBoards, edited, edited, true},
		"created since it was read": {"", edited, edited, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if tt.before != "" {
				write(t, path, tt.before)
			}
			f, err := (&App{ConfigPath: path}).ReadForChange()
			if err != nil {
				t.Fatal(err)
			}
			if tt.meanwhile != "" {
				write(t, path, tt.meanwhile)
			}
			if err := f.Save("# new\n"); errors.Is(err, configedit.ErrChanged) != tt.changed || (err != nil) != tt.changed {
				t.Errorf("err = %v, changed %v", err, tt.changed)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != tt.want {
				t.Errorf("file %q, %v; want %q", got, err, tt.want)
			}
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("mode %v, %v", fi.Mode(), err)
			}
		})
	}
}

func TestSaveToAReadOnlyFolder(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	write(t, path, demoBoards)
	f, err := (&App{ConfigPath: path}).ReadForChange()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a folder needs its x bit
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // so that it can be removed
	var notSaved *NotSavedError
	if err := f.Save("# new\n"); !errors.As(err, &notSaved) || notSaved.Path != path {
		t.Errorf("err = %v, want the file named as not saved", err)
	}
}

// What stops a check is no reason to refuse the board, so it is a result.
func TestCheckStopsThatCannotCheck(t *testing.T) {
	stops := []transit.Stop{{ID: "1"}}
	keyed := configedit.Board{
		System: directory.System{ID: "tl", Needs: []string{"TT_UNSET"}},
		Block:  directory.Block{Type: "transitland"}, Stops: stops,
	}
	got, err := (&App{}).CheckStops(t.Context(), decode(t, ""), keyed)
	if err != nil || got.Provider != nil || got.OpenErr != nil || strings.Join(got.Missing, " ") != "TT_UNSET" {
		t.Errorf("without its key: %+v, %v", got, err)
	}
	// The demo provider needs settings.
	demo := configedit.Board{System: directory.System{ID: "demo"}, Block: directory.Block{Type: "demo"}, Stops: stops}
	if got, err := (&App{}).CheckStops(t.Context(), decode(t, ""), demo); err != nil || got.OpenErr == nil {
		t.Errorf("one that does not open: %+v, %v", got, err)
	}
}

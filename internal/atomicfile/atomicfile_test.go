package atomicfile_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/atomicfile"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	for _, want := range []string{"first, longer", "second"} {
		if err := atomicfile.Write(path, []byte(want), 0o640); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Errorf("read %q, err %v; want %q", got, err, want)
		}
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode())
	}
	onlyFile(t, dir, "f.txt")
}

func TestFailedWriteLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	// A file cannot be renamed over a directory.
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.Write(filepath.Join(dir, "d"), []byte("x"), 0o600); err == nil {
		t.Error("no error")
	}
	onlyFile(t, dir, "d")
}

func onlyFile(t *testing.T, dir, name string) {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].Name() != name {
		t.Errorf("directory holds %v, want only %s", es, name)
	}
}

func TestWriteIfAFailedCheckLeavesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("changed")
	if err := atomicfile.WriteIf(path, []byte("new"), 0o600, func() error { return stop }); !errors.Is(err, stop) {
		t.Errorf("err = %v, want the check's", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Errorf("read %q, want old", b)
	}
	onlyFile(t, dir, "f.txt")
}

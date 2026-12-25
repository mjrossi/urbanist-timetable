package main

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

const secretConfig = `timezone = "UTC"
[clock]
url = "http://clock.local"
password = "hunter2"
[providers.town]
type = "gtfsrt"
realtime_urls = ["https://u:hunter2@h.example/x?api_key=hunter2"]
`

// runTidy runs `config tidy` on a file holding src.
func runTidy(t *testing.T, src string, args ...string) (path, out, errOut string, err error) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(src), 0o640); err != nil {
		t.Fatal(err)
	}
	out, errOut, err = tidyAt(t, path, args...)
	return path, out, errOut, err
}

func tidyAt(t *testing.T, path string, args ...string) (out, errOut string, err error) {
	t.Helper()
	return runConfig(t, path, append([]string{"tidy"}, args...)...)
}

func TestConfigTidySaves(t *testing.T) {
	want, err := configedit.Tidy(secretConfig)
	if err != nil {
		t.Fatal(err)
	}
	path, out, _, err := runTidy(t, secretConfig, "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, readFile(t, path)); diff != "" {
		t.Errorf("file (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(secretConfig, readFile(t, path+".bak")); diff != "" {
		t.Errorf("backup (-want +got):\n%s", diff)
	}
	for _, p := range []string{path, path + ".bak"} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o640 {
			t.Errorf("%s: mode %v, err %v", p, fi.Mode(), err)
		}
	}
	if strings.Contains(out, "hunter2") || !strings.Contains(out, `- timezone = "UTC"`) || !strings.Contains(out, `+ timezone = "UTC"`) {
		t.Errorf("output does not show the change, or shows a secret:\n%s", out)
	}
	if !strings.Contains(out, "v0.11 and earlier cannot read") || !strings.HasSuffix(out, "Saved "+path+"; the old file is "+path+".bak.\n") {
		t.Errorf("output %q", out)
	}

	// Now it is tidy.
	out, _, err = tidyAt(t, path)
	if err != nil || out != path+" is already tidy.\n" {
		t.Errorf("second run: %q, %v", out, err)
	}
}

func TestConfigTidyStdout(t *testing.T) {
	want, err := configedit.Tidy(secretConfig)
	if err != nil {
		t.Fatal(err)
	}
	path, out, errOut, err := runTidy(t, secretConfig, "--stdout")
	if diff := cmp.Diff(want, out); err != nil || diff != "" {
		t.Errorf("err %v (-want +got):\n%s", err, diff)
	}
	if !strings.Contains(errOut, "v0.11 and earlier cannot read") {
		t.Errorf("stderr %q", errOut)
	}
	if readFile(t, path) != secretConfig {
		t.Error("--stdout changed the file")
	}
	if _, err := os.Stat(path + ".bak"); err == nil {
		t.Error("--stdout made a backup")
	}
}

func TestConfigTidyLeavesTheFile(t *testing.T) {
	t.Run("without a terminal", func(t *testing.T) {
		path, _, _, err := runTidy(t, secretConfig)
		var usage *usageError
		if !errors.As(err, &usage) || !strings.Contains(err.Error(), "--yes") || !strings.Contains(err.Error(), "--stdout") {
			t.Errorf("err = %v", err)
		}
		if readFile(t, path) != secretConfig {
			t.Error("the file changed")
		}
	})
	t.Run("with a backup in the way", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		for p, s := range map[string]string{path: secretConfig, path + ".bak": "mine"} {
			if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		_, _, err := tidyAt(t, path, "--yes")
		if err == nil || !strings.Contains(err.Error(), path+".bak already exists") {
			t.Errorf("err = %v", err)
		}
		if readFile(t, path) != secretConfig || readFile(t, path+".bak") != "mine" {
			t.Error("a file changed")
		}
	})
	t.Run("in a read-only directory", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.toml")
		if err := os.WriteFile(path, []byte(secretConfig), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		_, _, err := tidyAt(t, path, "--yes")
		if err == nil {
			t.Skip("this user can write anywhere")
		}
		if !strings.Contains(hint(err), "--stdout") {
			t.Errorf("err = %v, hint %q", err, hint(err))
		}
		if readFile(t, path) != secretConfig {
			t.Error("the file changed")
		}
	})
	t.Run("no file", func(t *testing.T) {
		_, _, err := tidyAt(t, filepath.Join(t.TempDir(), "none.toml"), "--yes")
		var noConfig *noConfigError
		if !errors.As(err, &noConfig) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestConfirm(t *testing.T) {
	for answer, want := range map[string]bool{"y\n": true, "Yes\n": true, "\n": false, "n\n": false, "what\n": false} {
		var out bytes.Buffer
		p := prompter{in: bufio.NewReader(strings.NewReader(answer)), out: &out}
		got, err := p.confirm(t.Context(), "Save this?")
		if err != nil || got != want {
			t.Errorf("%q: %v, %v", answer, got, err)
		}
		if out.String() != "Save this? [y/N] " {
			t.Errorf("asked %q", out.String())
		}
	}
}

func TestConfigTidyNamesTheSystemOfASectionItDrops(t *testing.T) {
	src := "[providers.sub]\nsystem = \"mta-subway\"\n\n[[boards]]\nname = \"a\"\nsystem = \"sub\"\nstop = \"127N\"\n"
	_, _, errOut, err := runTidy(t, src, "--yes")
	if err != nil || !strings.Contains(errOut, "`departures sub` need mta-subway") {
		t.Errorf("err %v, stderr %q", err, errOut)
	}
}

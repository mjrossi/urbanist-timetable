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

const (
	townSection = "[providers.town]\nstatic_url = \"https://town.example/gtfs.zip?token=hunter2\"\n"
	townBoard   = "\n[[boards]]\nname = \"home\"\nsystem = \"town\"\nstop = \"1\"\n"
	bartBoard   = "\n[[boards]]\nname = \"bart\"\nsystem = \"bart\"\nstop = \"EMBR\"\n"
)

func tempConfig(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// runConfig runs a `config` command on the file at path, without a terminal.
func runConfig(t *testing.T, path string, args ...string) (out, errOut string, err error) {
	t.Helper()
	cmd := newRootCommand()
	var stdout, stderr bytes.Buffer
	cmd.Writer, cmd.ErrWriter, cmd.Reader = &stdout, &stderr, strings.NewReader("")
	err = cmd.Run(t.Context(), append([]string{"urbanist-timetable", "--config", path, "config"}, args...))
	return stdout.String(), stderr.String(), err
}

func TestConfigRemove(t *testing.T) {
	src := townSection + townBoard + bartBoard
	for name, tt := range map[string]struct {
		args      []string
		file, out string
		errOut    string
	}{
		"--yes keeps the section": {
			args: []string{"--yes", "home"}, file: townSection + bartBoard,
			out: "- [[boards]]\n- name = \"home\"\n",
		},
		"--stdout": {args: []string{"--stdout", "home"}, file: src, out: townSection + bartBoard, errOut: "No board uses [providers.town] any more; it stays in the file.\n"},
	} {
		t.Run(name, func(t *testing.T) {
			path := tempConfig(t, src)
			out, errOut, err := runConfig(t, path, append([]string{"remove"}, tt.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.file, readFile(t, path)); diff != "" {
				t.Errorf("file (-want +got):\n%s", diff)
			}
			if !strings.Contains(out, tt.out) || !strings.Contains(out+errOut, "No board uses [providers.town] any more; it stays in the file.\n") {
				t.Errorf("output:\n%s%s", out, errOut)
			}
			if diff := cmp.Diff(tt.errOut, errOut); diff != "" {
				t.Errorf("stderr (-want +got):\n%s", diff)
			}
		})
	}
}

func TestConfigRemoveAsks(t *testing.T) {
	src := townSection + townBoard + bartBoard
	for name, tt := range map[string]struct {
		src, board, answers, want string
		ended                     bool
	}{
		"yes to both":        {src: src, board: "home", answers: "y\ny\n", want: strings.TrimPrefix(bartBoard, "\n")},
		"only the board":     {src: src, board: "home", answers: "y\n\n", want: townSection + bartBoard},
		"no":                 {src: src, board: "home", answers: "n\n", want: src},
		"no section to drop": {src: src, board: "bart", answers: "y\n", want: townSection + townBoard},
		"input ends":         {src: src, board: "home", answers: "y\n", want: src, ended: true},
		"a section written another way": {
			src: "providers.town.static_url = \"https://town.example/gtfs.zip\"\n" + townBoard, board: "home", answers: "y\n",
			want: "providers.town.static_url = \"https://town.example/gtfs.zip\"\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := tempConfig(t, tt.src)
			var out, prompts bytes.Buffer
			p := prompter{in: bufio.NewReader(strings.NewReader(tt.answers)), out: &prompts}
			err := removeBoard(t.Context(), p, &out, path, tt.src, tt.board, false)
			if tt.ended != errors.Is(err, errInputEnded) || !tt.ended && err != nil {
				t.Fatalf("err = %v", err)
			}
			if diff := cmp.Diff(tt.want, readFile(t, path)); diff != "" {
				t.Errorf("file (-want +got):\n%s", diff)
			}
			if strings.Contains(out.String()+prompts.String(), "hunter2") {
				t.Errorf("shows a secret:\n%s%s", out.String(), prompts.String())
			}
		})
	}
}

func TestConfigRemoveErrors(t *testing.T) {
	src := townSection + townBoard
	for name, tt := range map[string]struct {
		src  string
		args []string
		want string
		hint string
	}{
		"no board":           {src, nil, "give the name of a board", "--help"},
		"two boards":         {src, []string{"home", "bart", "--yes"}, "give the name of a board", "--help"},
		"unknown":            {src, []string{"--yes", "hom"}, `did you mean "home"?`, "--help"},
		"without a terminal": {src, []string{"home"}, "--yes", "--help"},
		"a syntax error":     {"x = = 1\n" + src, []string{"home", "--yes"}, "fix ", ""},
		"an unknown setting": {src + "tint = \"x\"\n", []string{"home", "--yes"}, "unknown setting boards.tint", ""},
		"the old format":     {"timezone = \"UTC\"\n" + src, []string{"home", "--yes"}, configedit.ErrOldFormat.Error(), "config tidy"},
	} {
		t.Run(name, func(t *testing.T) {
			path := tempConfig(t, tt.src)
			_, _, err := runConfig(t, path, append([]string{"remove"}, tt.args...)...)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(hint(err), tt.hint) {
				t.Errorf("err = %v, hint %q", err, hint(err))
			}
			if readFile(t, path) != tt.src {
				t.Error("the file changed")
			}
		})
	}
}

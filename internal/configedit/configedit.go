// Package configedit adds boards to a configuration file. It appends text
// rather than encoding the configuration again, which would drop the file's
// comments.
package configedit

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/atomicfile"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/fold"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// maxName is the longest board name the clock takes.
const maxName = 32

// Board is a board to add.
type Board struct {
	// System and Block are where its stops are.
	System directory.System
	Block  directory.Block
	Name   string
	Stops  []transit.Stop
	Lines  []string
	// Layout is empty for the default.
	Layout render.Layout
}

// Header starts a new file.
const Header = "# Written by `urbanist-timetable config add`.\n" +
	"# `urbanist-timetable config example` explains every setting.\n" +
	"#\n" +
	"# To show the boards on an AWTRIX NG clock, add its address and run\n" +
	"# `urbanist-timetable clock preview`, then `clock run`:\n" +
	"# [clock]\n" +
	"# url = \"http://192.168.1.50\"\n"

// Append returns the file old with b at its end, after a [providers] block
// for b's system when old has none. added names that block, or is empty.
func Append(old string, b Board) (src, added string, err error) {
	file, err := config.Decode([]byte(old))
	if err != nil {
		return "", "", err
	}
	name, found := file.BlockFor(b.Block.Settings())
	if !found {
		name = unused(b.System.BlockName(), slices.Collect(maps.Keys(file.Blocks())))
		added = name
	}

	var out strings.Builder
	out.WriteString(old)
	if old != "" && !strings.HasSuffix(old, "\n") {
		out.WriteByte('\n')
	}
	out.WriteByte('\n')
	if !found {
		section, err := systemSection(b.System, b.Block, name)
		if err != nil {
			return "", "", err
		}
		out.WriteString(section + "\n")
	}
	out.WriteString(boardSection(b, name))

	src = out.String()
	if err := Check(src); err != nil {
		return "", "", fmt.Errorf("adding the board would make an invalid file: %w", err)
	}
	return src, added, nil
}

// Check reports whether src loads, with every ${NAME} set.
func Check(src string) error {
	_, err := config.Parse([]byte(src), func(string) (string, bool) { return "x", true })
	return err
}

// systemSection is the system's [providers] block, named name, after a line
// naming the system.
func systemSection(sys directory.System, block directory.Block, name string) (string, error) {
	text, err := block.TOML(name)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s", termout.Clean(sys.Title()))
	if sys.Place != "" {
		fmt.Fprintf(&b, ", %s", termout.Clean(sys.Place))
	}
	if sys.InfoURL != "" {
		fmt.Fprintf(&b, ". More: %s", termout.Clean(sys.InfoURL))
	}
	b.WriteString("\n")
	if block.Comment != "" {
		fmt.Fprintf(&b, "# %s\n", termout.Clean(block.Comment))
	}
	b.WriteString(text)
	return b.String(), nil
}

// boardSection is the board, its stops reading from the block named provider.
func boardSection(a Board, provider string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# `urbanist-timetable departures` shows every board; `departures %s`, this one.\n", a.Name)
	b.WriteString("[[boards]]\n")
	fmt.Fprintf(&b, "name = %s\n", tomlout.String(a.Name))
	lines := ""
	if len(a.Lines) > 0 {
		quoted := make([]string, len(a.Lines))
		for i, l := range a.Lines {
			quoted[i] = tomlout.String(l)
		}
		lines = fmt.Sprintf("lines = [%s]\n", strings.Join(quoted, ", "))
	}
	for _, s := range a.Stops {
		b.WriteString("\n[[boards.stops]]\n")
		fmt.Fprintf(&b, "provider = %s\n", tomlout.String(provider))
		fmt.Fprintf(&b, "stop = %s", tomlout.String(s.ID))
		if name := termout.Clean(s.Name); name != "" {
			fmt.Fprintf(&b, "  # %s", name)
		}
		b.WriteString("\n")
		b.WriteString(lines)
	}
	if a.Layout != "" {
		fmt.Fprintf(&b, "\n[boards.clock]\nlayout = %s\n", tomlout.String(string(a.Layout)))
	}
	return b.String()
}

// BoardName makes a board name from s, such as a stop's name: lowercase
// letters, digits and dashes, and not one of taken.
func BoardName(s string, taken []string) string {
	return unused(cmp.Or(fold.Slug(s, '-', maxName), "stop"), taken)
}

// unused returns name, or name with the first free -2, -3 … suffix, kept
// within maxName characters.
func unused(name string, taken []string) string {
	if !slices.Contains(taken, name) {
		return name
	}
	for n := 2; ; n++ {
		suffix := "-" + strconv.Itoa(n)
		next := strings.TrimRight(name[:min(len(name), maxName-len(suffix))], "-") + suffix
		if !slices.Contains(taken, next) {
			return next
		}
	}
}

// Create writes src to a new file at path, and its directory. It fails if
// anything is at path.
func Create(path, src string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(src)
	if err := errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// ErrChanged reports a file that no longer holds what was read from it.
var ErrChanged = errors.New("the file changed since it was read")

// Replace writes src to the existing file at path, following a symbolic link
// and keeping the file's permissions. If the file no longer holds old, it
// is left alone and the error is ErrChanged.
func Replace(path, old, src string) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	fi, err := os.Stat(target)
	if err != nil {
		return err
	}
	return atomicfile.WriteIf(target, []byte(src), fi.Mode().Perm(), func() error {
		b, err := os.ReadFile(target)
		if err == nil && string(b) != old {
			return ErrChanged
		}
		return err
	})
}

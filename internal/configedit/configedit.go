// Package configedit changes a configuration file. It edits the text rather
// than encoding the configuration again, which would drop the file's comments.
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
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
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
	"# `urbanist-timetable departures` shows every board; `departures NAME`, one.\n" +
	"# `urbanist-timetable config example` explains every setting.\n" +
	"#\n" +
	"# To show the boards on an AWTRIX NG clock, add its address and run\n" +
	"# `urbanist-timetable clock preview`, then `clock run`:\n" +
	"# [clock]\n" +
	"# url = \"http://192.168.1.50\"\n"

// ErrOldFormat reports a file in the format of v0.11 and earlier, which only
// Tidy changes.
var ErrOldFormat = errors.New("the file is written for v0.11 or earlier")

// Append returns the file old with b at its end. A system that is not
// verified also gets a [providers] section when old has none for it. added
// names that section, or is empty.
func Append(old string, b Board) (src, added string, err error) {
	file, err := config.Decode([]byte(old))
	if err != nil {
		return "", "", err
	}
	if file.Old() {
		return "", "", ErrOldFormat
	}
	name, found := file.BlockFor(b.Block.Settings())
	if !found {
		name = b.Block.System
		taken := slices.Collect(maps.Keys(file.Blocks()))
		if name == "" {
			// Named like a verified system, the section would be read by the
			// boards that name that system.
			all, err := catalog.All()
			if err != nil {
				return "", "", err
			}
			for _, s := range all {
				taken = append(taken, s.ID)
			}
		}
		// A verified system's own name finds it without a section, unless a
		// section for something else has that name.
		if name == "" || slices.Contains(taken, name) {
			name = unused(b.System.BlockName(), taken)
			added = name
		}
	}
	eol := lineEnd(old)
	board := strings.ReplaceAll(boardSection(b, name), "\n", eol)
	if added == "" {
		src = joinBlank(old, board, eol)
		err = Check(src)
	} else {
		var section string
		if section, err = systemSection(b.System, b.Block, name); err != nil {
			return "", "", err
		}
		section = strings.ReplaceAll(section, "\n", eol)
		if src, err = insertProvider(old, section); err != nil {
			return "", "", err
		}
		src = joinBlank(src, board, eol)
		err = sameText(joinBlank(joinBlank(old, section, eol), board, eol), src)
	}
	if err != nil {
		return "", "", fmt.Errorf("adding the board would make an invalid file: %w", err)
	}
	return src, added, nil
}

// sameText is SameMeaning for the text of two files.
func sameText(a, b string) error {
	fa, err := config.Decode([]byte(a))
	if err != nil {
		return err
	}
	fb, err := config.Decode([]byte(b))
	if err != nil {
		return err
	}
	return SameMeaning(fa, fb)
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
	if title := termout.Clean(sys.Title()); title != "" {
		b.WriteString("# " + title)
		if sys.Place != "" {
			fmt.Fprintf(&b, ", %s", termout.Clean(sys.Place))
		}
		if sys.InfoURL != "" {
			fmt.Fprintf(&b, ". More: %s", termout.Clean(sys.InfoURL))
		}
		b.WriteString("\n")
	}
	if block.Comment != "" {
		fmt.Fprintf(&b, "# %s\n", termout.Clean(block.Comment))
	}
	if sys.KeyInfo != "" {
		fmt.Fprintf(&b, "# Get a key: %s\n", termout.Clean(sys.KeyInfo))
	}
	b.WriteString(text)
	return b.String(), nil
}

// boardSection is the board, its stops in system. A board's only stop is
// written on the board itself.
func boardSection(a Board, system string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[[boards]]\nname = %s\nsystem = %s\n", tomlout.String(a.Name), tomlout.String(system))
	clock := ""
	if a.Layout != "" {
		clock = fmt.Sprintf("clock = { layout = %s }\n", tomlout.String(string(a.Layout)))
	}
	if len(a.Stops) == 1 {
		writeStop(&b, a.Stops[0], a.Lines)
		return b.String() + clock
	}
	b.WriteString(clock)
	for _, s := range a.Stops {
		b.WriteString("\n[[boards.stops]]\n")
		writeStop(&b, s, a.Lines)
	}
	return b.String()
}

func writeStop(b *strings.Builder, s transit.Stop, lines []string) {
	fmt.Fprintf(b, "stop = %s", tomlout.String(s.ID))
	if name := termout.Clean(s.Name); name != "" {
		fmt.Fprintf(b, "  # %s", name)
	}
	b.WriteString("\n")
	if len(lines) > 0 {
		quoted := make([]string, len(lines))
		for i, l := range lines {
			quoted[i] = tomlout.String(l)
		}
		fmt.Fprintf(b, "lines = [%s]\n", strings.Join(quoted, ", "))
	}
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

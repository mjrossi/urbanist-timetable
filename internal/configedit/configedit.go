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
	// Section names the [providers] section of the file to use instead.
	Section string
	Name    string
	Stops   []transit.Stop
	Lines   []string
	// Layout is empty for the default.
	Layout render.Layout
	// OffClock keeps the board off the clock.
	OffClock bool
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

// ErrOneLine reports a file whose boards or stops are in one list, which only a
// person can change.
var ErrOneLine = errors.New("the file has its boards or stops on one line")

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
	if len(file.Boards()) > 0 {
		if err := CanSet(old, 0, -1); errors.Is(err, ErrOneLine) {
			return "", "", err
		}
	}
	name, found := file.BlockFor(b.Block.Settings(), b.System.Source == directory.SourceGiven)
	if b.Section != "" {
		name = b.Section
		if _, found = file.Blocks()[name]; !found {
			return "", "", fmt.Errorf("there is no section [providers.%s]", name)
		}
	}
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
	board := strings.ReplaceAll(BoardTOML(b, name), "\n", eol)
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

// RemoveBoard returns the file src without the board called name. unused lists
// the [providers] sections that only this board used, which go too when
// sections is set. The other text stays as it is.
func RemoveBoard(src, name string, sections bool) (out string, unused []string, err error) {
	file, err := config.Decode([]byte(src))
	if err != nil {
		return "", nil, err
	}
	if file.Old() {
		return "", nil, ErrOldFormat
	}
	board := -1
	n := 0
	for i, b := range file.Boards() {
		if b.Name == name {
			board = i
			n++
		}
	}
	switch {
	case n == 0:
		return "", nil, fmt.Errorf("no board named %q", name)
	case n > 1:
		return "", nil, fmt.Errorf("%d boards are named %q: rename one in the file first", n, name)
	}
	want := file.Without(board)
	_, before := file.Unused()
	_, after := want.Unused()
	for _, s := range after {
		if !slices.Contains(before, s) {
			unused = append(unused, s)
		}
	}
	if sections {
		want = file.Without(board, unused...)
	}
	out, err = cutSections(src, func(s section) bool {
		return s.board == board ||
			sections && len(s.key) > 1 && s.key[0] == "providers" && slices.Contains(unused, s.key[1])
	})
	if err != nil {
		return "", nil, err
	}
	got, err := config.Decode([]byte(out))
	if err != nil {
		return "", nil, fmt.Errorf("removing the board would make an invalid file: %w", err)
	}
	if len(got.Boards()) != len(want.Boards()) {
		return "", nil, fmt.Errorf("%w: write them as [[boards]] first", ErrOneLine)
	}
	if err := SameMeaning(want, got); err != nil {
		return "", nil, fmt.Errorf("the file without the board would not be right: %w", err)
	}
	for _, s := range unused {
		// SameMeaning takes a section that says nothing new for none.
		if _, left := got.Blocks()[s]; left && sections {
			return "", nil, fmt.Errorf("providers.%s is not written as a section of its own: remove it in the file", s)
		}
	}
	return out, unused, nil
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

// BoardTOML is the board, its stops in system. A board's only stop is
// written on the board itself.
func BoardTOML(a Board, system string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[[boards]]\nname = %s\nsystem = %s\n", tomlout.String(a.Name), tomlout.String(system))
	var settings []string
	if a.OffClock {
		settings = append(settings, "show = false")
	}
	if a.Layout != "" {
		settings = append(settings, "layout = "+tomlout.String(string(a.Layout)))
	}
	clock := ""
	if len(settings) > 0 {
		clock = "clock = { " + strings.Join(settings, ", ") + " }\n"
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
		fmt.Fprintf(b, "lines = %s\n", tomlout.Strings(lines))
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

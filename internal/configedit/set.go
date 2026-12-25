package configedit

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
)

// Change is a new value for one setting.
type Change struct {
	// Board and Stop say whose setting it is, as config.File.Value takes them.
	Board, Stop int
	// Key is one of config.Settings, or "fallback" for all of a fallback.
	Key string
	// Value is TOML. Empty takes the setting out.
	Value string
	// Comment goes beside the ID of a new stop, and Was is the old stop's
	// name. A comment beside the old ID that says something else is kept.
	Comment, Was string
}

// ErrSecret reports a password or key that a change would write into the
// file.
var ErrSecret = errors.New("a password or key is not written into the file: it is read from the environment")

// Set returns the file src with the changes made and the rest as it is. A
// setting that is taken out goes with its comments.
func Set(src string, changes ...Change) (string, error) {
	old, err := config.Decode([]byte(src))
	if err != nil {
		return "", err
	}
	if old.Old() {
		return "", ErrOldFormat
	}
	out := src
	for _, c := range changes {
		if rank(strings.Split(c.Key, "."), c.Board < 0) < 0 {
			return "", fmt.Errorf("there is no setting %q there", c.Key)
		}
		if text := c.Key + " = " + c.Value; c.Board < 0 && c.Value != "" && Mask(text) != text {
			return "", ErrSecret
		}
		if out, err = c.apply(out); err != nil {
			return "", err
		}
	}
	changed, err := config.Decode([]byte(out))
	if err != nil {
		return "", err
	}
	if err := onlyChanged(old, changed, changes); err != nil {
		return "", err
	}
	if err := Check(out); err != nil {
		return "", err
	}
	return out, nil
}

// onlyChanged fails when b differs from a in anything but the settings in
// changes, or lacks one of them.
func onlyChanged(a, b *config.File, changes []Change) error {
	if !slices.Equal(a.BoardNames(), b.BoardNames()) || len(a.Boards()) != len(b.Boards()) {
		return errors.New("the boards would change")
	}
	if !reflect.DeepEqual(a.Blocks(), b.Blocks()) {
		return errors.New("the [providers] sections would change")
	}
	for board := -1; board < len(a.Boards()); board++ {
		stops := 0
		if board >= 0 {
			if stops = len(a.Boards()[board].Stops); stops != len(b.Boards()[board].Stops) {
				return errors.New("the board's stops would change")
			}
		}
		for stop := -1; stop < stops; stop++ {
			for _, s := range config.Settings() {
				was, _ := a.Value(board, stop, s.Key)
				is, set := b.Value(board, stop, s.Key)
				i := slices.IndexFunc(changes, func(c Change) bool {
					return c.Board == board && c.Stop == stop && startsWith(strings.Split(s.Key, "."), strings.Split(c.Key, "."))
				})
				if i < 0 && was != is || i >= 0 && set != (changes[i].Value != "") {
					return fmt.Errorf("%s would not be right", s.Key)
				}
			}
		}
	}
	return nil
}

func startsWith(key, prefix []string) bool {
	return len(key) >= len(prefix) && slices.Equal(key[:len(prefix)], prefix)
}

// place is where the settings of a board, a stop or the file are written: a
// section of its own, home, and any for the tables in it.
type place struct {
	src string
	// inFile is set for the settings of the whole file.
	inFile bool
	// table is home's key as written in the headers of the tables in it.
	table string
	parts []part
	// next is where the section after home starts, or the end of src.
	next int
}

// part is a section of a place. rel is its key within the place.
type part struct {
	section
	rel []string
}

func (c Change) find(src string) (place, error) {
	sections, err := parseSections(src)
	if err != nil {
		return place{}, err
	}
	p := place{src: src, inFile: c.Board < 0, next: len(src)}
	skip := 0
	switch {
	case c.Board >= 0 && c.Stop >= 0:
		p.table, skip = "boards.stops.", 2
	case c.Board >= 0:
		p.table, skip = "boards.", 1
	}
	stop := -1
	for i, s := range sections {
		isStop := s.board >= 0 && len(s.key) > 1 && s.key[1] == "stops"
		if isStop && len(s.key) == 2 && s.board == c.Board {
			stop++
		}
		if s.board != max(c.Board, -1) || c.Board >= 0 && isStop != (c.Stop >= 0) || isStop && stop != c.Stop {
			continue
		}
		if len(s.key) > skip && s.key[0] == "providers" {
			continue
		}
		p.parts = append(p.parts, part{section: s, rel: s.key[skip:]})
		if len(p.parts) == 1 && i+1 < len(sections) {
			p.next = sections[i+1].start
		}
	}
	if len(p.parts) == 0 || len(p.parts[0].rel) > 0 {
		return place{}, errors.New("the file has its boards or stops on one line: write them as [[boards]] and [[boards.stops]] first")
	}
	return p, nil
}

// CanSet reports whether Set can change the settings of a board or stop, as
// File.Value takes them, which depends on how the file writes them.
func CanSet(src string, board, stop int) error {
	_, err := Change{Board: board, Stop: stop}.find(src)
	return err
}

// Rename returns the file src with another name for a board.
func Rename(src string, board int, name string) (string, error) {
	p, err := Change{Board: board, Stop: -1}.find(src)
	if err != nil {
		return "", err
	}
	out, ok := p.replace([]string{"name"}, Change{Value: tomlout.String(name)})
	if !ok {
		return "", errors.New("the board has no name in the file")
	}
	return out, Check(out)
}

func (c Change) apply(src string) (string, error) {
	p, err := c.find(src)
	if err != nil {
		return "", err
	}
	key := strings.Split(c.Key, ".")
	if c.Value != "" {
		if out, ok := p.replace(key, c); ok {
			return out, nil
		}
	}
	// A table of labels can be written as a section, so what is there goes
	// before the new one is written.
	for {
		out, found, err := c.remove(p, key)
		if err != nil {
			return "", err
		}
		if !found {
			break
		}
		if p, err = c.find(out); err != nil {
			return "", err
		}
	}
	if c.Value == "" {
		return p.src, nil
	}
	if len(key) == 1 {
		return p.insert(p.parts[0], key, c.Value), nil
	}
	return c.insertInTable(p, key)
}

// replace changes the value of a setting that is written with this key.
func (p place) replace(key []string, c Change) (string, bool) {
	for _, s := range p.parts {
		for _, it := range s.items {
			if !it.isSetting() {
				continue
			}
			full := slices.Concat(s.rel, it.kv.key)
			if slices.Equal(full, key) {
				after := p.src[it.kv.stop:]
				if key[len(key)-1] == "stop" && c.Value != it.kv.value {
					rest := p.src[it.kv.stop:it.end]
					end := strings.TrimSuffix(rest, "\r")
					after = beside(c.Comment) + rest[len(end):] + p.src[it.end:]
					if trail := it.kv.trail; trail != "" && strings.TrimSpace(strings.TrimPrefix(trail, "#")) != termout.Clean(c.Was) {
						line := strings.LastIndexByte(p.src[:it.kv.from], '\n') + 1
						indent := p.src[line:it.kv.from]
						return p.src[:line] + indent + trail + lineEnd(p.src) + p.src[line:it.kv.start] + c.Value + after, true
					}
				}
				return p.src[:it.kv.start] + c.Value + after, true
			}
			if !startsWith(key, full) {
				continue
			}
			for _, kv := range it.kv.table {
				if slices.Equal(slices.Concat(full, kv.key), key) {
					return p.src[:kv.start] + c.Value + p.src[kv.stop:], true
				}
			}
		}
	}
	return "", false
}

func beside(comment string) string {
	if comment = termout.Clean(comment); comment == "" {
		return ""
	}
	return "  # " + comment
}

// remove takes out one place where the setting, or part of it, is written.
func (c Change) remove(p place, key []string) (out string, found bool, err error) {
	for _, s := range p.parts {
		if len(s.rel) > 0 && startsWith(s.rel, key) {
			return cutLines(p.src, s.start, s.end), true, nil
		}
		for _, it := range s.items {
			if !it.isSetting() {
				continue
			}
			full := slices.Concat(s.rel, it.kv.key)
			rest := slices.Clone(it.kv.table)
			if startsWith(key, full) {
				rest = slices.DeleteFunc(rest, func(kv keyValue) bool { return startsWith(slices.Concat(full, kv.key), key) })
			}
			switch {
			case startsWith(full, key), len(rest) == 0 && len(it.kv.table) > 0:
				if len(s.rel) > 0 && len(s.items) == 1 && len(s.headerComments()) == 0 {
					return cutLines(p.src, s.start, s.end), true, nil
				}
				return cutLines(p.src, it.start, it.end), true, nil
			case len(rest) == len(it.kv.table):
			case len(it.kv.inside) == 0:
				return p.src[:it.kv.start] + inlineTable(rest) + p.src[it.kv.stop:], true, nil
			default:
				i := slices.IndexFunc(it.kv.table, func(kv keyValue) bool { return startsWith(slices.Concat(full, kv.key), key) })
				if start, stop, ok := p.ownLines(it.kv.table[i]); ok {
					return p.src[:start] + p.src[stop:], true, nil
				}
				out, err = c.unpackTable(p, full[0], it)
				return out, true, err
			}
		}
	}
	return "", false, nil
}

var (
	afterSetting = regexp.MustCompile(`^[ \t]*,?[ \t]*(#[^\n]*)?\r?\n`)
	commentLine  = regexp.MustCompile(`^[ \t]*#`)
)

// ownLines is where the lines of a setting in an inline table are, with the
// comments above and beside it. ok is false if it shares a line.
func (p place) ownLines(kv keyValue) (start, stop int, ok bool) {
	start = strings.LastIndexByte(p.src[:kv.from], '\n') + 1
	after := afterSetting.FindString(p.src[kv.stop:])
	if start == 0 || strings.TrimSpace(p.src[start:kv.from]) != "" || after == "" {
		return 0, 0, false
	}
	for start > 0 {
		above := strings.LastIndexByte(p.src[:start-1], '\n') + 1
		if !commentLine.MatchString(p.src[above:start]) {
			break
		}
		start = above
	}
	return start, kv.stop + len(after), true
}

// unpackTable writes the inline table it as a section, where its settings
// have room for comments.
func (c Change) unpackTable(p place, table string, it item) (string, error) {
	text := p.tableSection(table, it.unpack())
	p, err := c.find(cutLines(p.src, it.start, it.end))
	if err != nil {
		return "", err
	}
	return p.insertAfterHome(text), nil
}

// inlineTable writes settings as an inline table.
func inlineTable(settings []keyValue) string {
	parts := make([]string, len(settings))
	for i, kv := range settings {
		parts[i] = kv.text()
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

// insertInTable writes a setting of the clock or a fallback where the others
// are, or on a line of the board for a few.
func (c Change) insertInTable(p place, key []string) (string, error) {
	home, table := p.parts[0], key[0]
	below := false
	for _, s := range p.parts[1:] {
		if slices.Equal(s.rel, key[:1]) {
			return p.insert(s, key[1:], c.Value), nil
		}
		below = below || s.rel[0] == table
	}
	add := keyValue{key: key[1:], keys: key[1:], value: c.Value}
	for _, it := range home.items {
		if !it.isSetting() || it.kv.key[0] != table {
			continue
		}
		if len(it.kv.key) > 1 {
			return p.insert(home, key, c.Value), nil
		}
		settings := slices.Clone(it.kv.table)
		at := len(settings)
		for at > 0 && rank(slices.Concat(key[:1], settings[at-1].key), p.inFile) > rank(key, p.inFile) {
			at--
		}
		settings = slices.Insert(settings, at, add)
		value := inlineTable(settings)
		if len(it.kv.inside) == 0 && fits(table+" = "+value) && (table != "clock" || len(settings) <= maxInline) {
			return p.src[:it.kv.start] + value + p.src[it.kv.stop:], nil
		}
		if n := len(it.kv.table); n > 0 && len(it.kv.inside) > 0 {
			last := it.kv.table[n-1]
			if _, stop, ok := p.ownLines(last); ok {
				rest := p.src[last.stop:stop]
				if !strings.HasPrefix(strings.TrimLeft(rest, " \t"), ",") {
					rest = "," + rest
				}
				indent := p.src[strings.LastIndexByte(p.src[:last.from], '\n')+1 : last.from]
				line := indent + key[1] + " = " + c.Value + "," + lineEnd(p.src)
				return p.src[:last.stop] + rest + line + p.src[stop:], nil
			}
		}
		out, err := c.unpackTable(p, table, it)
		if err != nil {
			return "", err
		}
		return c.apply(out)
	}
	if value := inlineTable([]keyValue{add}); !below && !p.inFile && fits(table+" = "+value) {
		return p.insert(home, key[:1], value), nil
	}
	return p.insertAfterHome(p.tableSection(table, []item{{line: key[1] + " = " + c.Value, kv: add}})), nil
}

func (p place) tableSection(table string, items []item) string {
	text := join([]section{{header: "[" + p.table + table + "]", items: items}})
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r", ""), "\n", lineEnd(p.src))
}

func (p place) insertAfterHome(text string) string {
	home := p.parts[0]
	if home.header == "" {
		return insertSection(p.src, text, p.next)
	}
	return insertSection(p.src, text, home.end)
}

// insert writes a setting in s, after those that come before it in
// config.Settings.
func (p place) insert(s part, key []string, value string) string {
	line := strings.Join(key, ".") + " = " + value
	at, last := -1, -1
	for _, it := range s.items {
		if !it.isSetting() {
			continue
		}
		last = it.end
		if rank(slices.Concat(s.rel, it.kv.key), p.inFile) <= rank(slices.Concat(s.rel, key), p.inFile) {
			at = it.end
		}
	}
	eol := lineEnd(p.src)
	switch {
	case at >= 0:
	case s.header != "":
		at = s.headerEnd
	case last >= 0:
		// Before the first setting, it could part the file from the
		// comment at its top.
		at = last
	default:
		return insertSection(p.src, line+eol, p.next)
	}
	start := strings.LastIndexByte(p.src[:at], '\n') + 1
	indent := p.src[start : start+len(p.src[start:at])-len(strings.TrimLeft(p.src[start:at], " \t"))]
	if at == len(p.src) {
		return p.src + eol + indent + line
	}
	return p.src[:at+1] + indent + line + eol + p.src[at+1:]
}

// rank orders the settings of a place as config.Settings does. Those it does
// not list, such as a board's name, come first.
func rank(key []string, inFile bool) int {
	return slices.IndexFunc(config.Settings(), func(s config.Setting) bool {
		return (s.Scope == config.ScopeFile) == inFile && startsWith(strings.Split(s.Key, "."), key)
	})
}

package configedit

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

const (
	// maxLine is the longest line made for an inline table.
	maxLine = 80
	// maxInline is the most clock settings kept on one line.
	maxInline = 2
)

// ErrLostComment reports a comment that Tidy would have dropped.
var ErrLostComment = errors.New("a comment would be lost")

// Tidy returns the file src in the current format and in order: settings for
// the whole file, the clock, provider sections, and boards. A section that
// says nothing beyond a verified system's usual settings is left out, and its
// boards name the system; a setting that no longer does anything is left out
// too. The result means the same and has every comment.
func Tidy(src string) (string, error) {
	file, err := config.Decode([]byte(src))
	if err != nil {
		return "", err
	}
	text := strings.ReplaceAll(src, "\r\n", "\n")
	sections, err := parseSections(text)
	if err != nil {
		return "", err
	}
	drop, err := unneeded(file, sections)
	if err != nil {
		return "", err
	}
	if text, err = nameSystems(text, drop); err != nil {
		return "", err
	}
	if sections, err = parseSections(text); err != nil {
		return "", err
	}
	if sections, err = arrange(file, sections, drop); err != nil {
		return "", err
	}
	out := join(sections)
	if strings.Contains(src, "\r\n") {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if err := checkTidy(file, src, out); err != nil {
		return "", err
	}
	return out, nil
}

func checkTidy(old *config.File, src, out string) error {
	tidied, err := config.Decode([]byte(out))
	if err != nil {
		return fmt.Errorf("the tidied file would be invalid: %w", err)
	}
	if tidied.Old() {
		return errors.New("the file has boards in one inline list: write them as [[boards]] first")
	}
	if err := SameMeaning(old, tidied); err != nil {
		return fmt.Errorf("the tidied file would mean something else: %w", err)
	}
	before, err := comments(src)
	if err != nil {
		return err
	}
	after, err := comments(out)
	if err != nil {
		return err
	}
	for c, n := range before {
		if after[c] < n {
			return fmt.Errorf("%w: %s", ErrLostComment, c)
		}
	}
	return nil
}

// comments counts the comments in src by their text.
func comments(src string) (map[string]int, error) {
	sections, err := parseSections(strings.ReplaceAll(src, "\r\n", "\n"))
	count := map[string]int{}
	for _, s := range sections {
		for _, c := range s.comments() {
			count[strings.TrimSpace(c)]++
		}
	}
	return count, err
}

// comments lists the section's comments in order.
func (s section) comments() []string {
	out := slices.Clone(s.lead)
	if s.trail != "" {
		out = append(out, s.trail)
	}
	for _, it := range s.items {
		out = append(out, it.comments()...)
	}
	return out
}

func (it item) comments() []string {
	out := slices.Concat(it.lead, it.kv.inside)
	if it.kv.trail != "" {
		out = append(out, it.kv.trail)
	}
	return out
}

// unneeded maps the names of the provider sections that say only what
// naming their verified system does, to that system. Another section for the
// same system keeps them all, since the system's name would find that one.
func unneeded(file *config.File, sections []section) (map[string]string, error) {
	cfg, err := file.Config(nameItself)
	if err != nil {
		return nil, err
	}
	drop := map[string]string{}
	taken := map[string]bool{}
	for name := range file.Blocks() {
		id, _ := catalog.Identify(name, cfg.Providers[name])
		hasHeader := slices.ContainsFunc(sections, func(s section) bool { return slices.Equal(s.key, []string{"providers", name}) })
		if hasHeader && redundant(name, cfg.Providers[name]) {
			drop[name] = id
			continue
		}
		taken[name] = true
		taken[id] = true
	}
	for name, id := range drop {
		if taken[id] {
			delete(drop, name)
		}
	}
	return drop, nil
}

// nameSystems renames the old format's provider keys to system, and has the
// stops that read a dropped section name its system.
func nameSystems(src string, drop map[string]string) (string, error) {
	return rewriteKeys(src, func(key []string, name, value edit, text string) []edit {
		if key[0] != "boards" || !slices.Contains([]string{"system", "provider"}, key[len(key)-1]) {
			return nil
		}
		// Not a label for a destination called "system".
		if slices.Contains(key, "clock") {
			return nil
		}
		name.text = "system"
		edits := []edit{name}
		if id, ok := drop[text]; ok {
			value.text = tomlout.String(id)
			edits = append(edits, value)
		}
		return edits
	})
}

// arrange puts the sections in order, without those to drop.
func arrange(file *config.File, sections []section, drop map[string]string) ([]section, error) {
	root := sections[0]
	var clock, providers []section
	var boards [][]section
	var dropped []item
	for _, s := range sections[1:] {
		switch {
		case s.board >= 0:
			if len(s.key) == 1 {
				boards = append(boards, nil)
			}
			boards[s.board] = append(boards[s.board], s)
		case s.key[0] == "clock":
			clock = append(clock, s)
		case len(s.key) > 1 && drop[s.key[1]] != "":
			if about := s.comments(); len(about) > 0 {
				from := "# From [providers." + tomlout.Key(s.key[1]) + "], which is not needed:"
				dropped = append(dropped, item{gap: true, lead: append([]string{from}, about...)})
			}
		default:
			providers = append(providers, s)
		}
	}

	root.forget(file.Ignored()...)
	moved := root.take(isOneOf("timezone", "quiet_hours"))
	if len(moved) > 0 {
		var written []item
		for _, it := range root.take(func(it item) bool { return it.isSetting() && it.kv.key[0] == "clock" }) {
			written = append(written, it.unpack()...)
		}
		if len(clock) == 0 {
			clock = []section{{key: []string{"clock"}, header: "[clock]"}}
		}
		clock[0].add(append(written, moved...)...)
	}
	root.items = append(root.items, dropped...)

	out := append([]section{root}, clock...)
	out = append(out, providers...)
	for _, b := range boards {
		out = append(out, arrangeBoard(b)...)
	}
	return out, nil
}

// arrangeBoard is one board's sections in the short form.
func arrangeBoard(sections []section) []section {
	return shortClock(oneStop(sections))
}

var stopKeys = []string{"stop", "lines", "headsigns", "directions", "min_lead", "keep_canceled", "fallback", "stops"}

// oneStop writes the only stop of a board on the board itself.
func oneStop(sections []section) []section {
	var stops []int
	for i, s := range sections {
		if isKey(s, "boards", "stops") {
			stops = append(stops, i)
		}
	}
	head := sections[0]
	if len(stops) != 1 || head.has(stopKeys...) || head.has("system") && sections[stops[0]].has("system") {
		return sections
	}
	entry := sections[stops[0]]
	items, tail := entry.split()
	if len(items) == 0 {
		return sections
	}
	if above := entry.headerComments(); len(above) > 0 {
		items[0].lead = slices.Concat(above, items[0].lead)
	}
	items[0].gap = false

	var rest []section
	for _, s := range sections[1:] {
		switch {
		case s.pos == entry.pos:
		case isKey(s, "boards", "stops", "fallback"):
			settings, after := s.split()
			line, ok := inline("fallback", settings)
			if ok && len(s.headerComments()) == 0 {
				items = append(items, line)
				tail = append(tail, after...)
				continue
			}
			s.header = "[boards.fallback]"
			if s.trail != "" {
				s.header += "  " + s.trail
			}
			s.key = []string{"boards", "fallback"}
			rest = append(rest, s)
		default:
			rest = append(rest, s)
		}
	}
	at := 1 + slices.IndexFunc(head.items, isOneOf("name"))
	if at < len(head.items) && !items[len(items)-1].isSetting() {
		head.items[at].gap = true
	}
	head.items = slices.Insert(slices.Clone(head.items), at, items...)

	out := append([]section{head}, rest...)
	// The comments after the stop stay after it.
	last := &out[len(out)-1]
	if last.pos > entry.pos {
		settings, after := last.split()
		last.items = slices.Concat(settings, tail, after)
	} else {
		last.items = append(last.items, tail...)
	}
	return out
}

// shortClock moves a board's clock settings to one place: a line on the
// board for a few, else a [boards.clock] section.
func shortClock(sections []section) []section {
	head, rest := sections[0], sections[1:]
	written := slices.IndexFunc(rest, func(s section) bool { return isKey(s, "boards", "clock") })
	below := slices.ContainsFunc(rest, func(s section) bool { return len(s.key) > 2 && s.key[1] == "clock" })
	isClock := func(it item) bool { return it.isSetting() && it.kv.key[0] == "clock" }
	isMisplaced := isOneOf("poll_interval", "active_hours", "timezone", "max_stale")

	// A clock that is already on one short line keeps it, with its comment.
	if written < 0 && !below && !slices.ContainsFunc(head.items, isMisplaced) {
		i := slices.IndexFunc(head.items, isClock)
		if i < 0 {
			return sections
		}
		kv := head.items[i].kv
		if len(kv.key) == 1 && len(kv.table) <= maxInline && len(kv.inside) == 0 && fits("clock = "+kv.value) {
			return sections
		}
	}

	settings := head.take(isMisplaced)
	for _, it := range head.take(isClock) {
		settings = append(settings, it.unpack()...)
	}
	clock := section{key: []string{"boards", "clock"}, header: "[boards.clock]", pos: head.pos}
	if written >= 0 {
		clock = rest[written]
	}
	own, tail := clock.split()
	all := slices.Concat(settings, own)
	if len(all) == 0 {
		return sections
	}
	if line, ok := inline("clock", all); ok && len(all) <= maxInline && !below && len(clock.headerComments()) == 0 {
		head.add(line)
		head.items = append(head.items, tail...)
		if written >= 0 {
			rest = slices.Delete(slices.Clone(rest), written, written+1)
		}
		return append([]section{head}, rest...)
	}
	if len(settings) > 0 && len(own) > 0 {
		settings[0].gap = false
	}
	clock.items = slices.Concat(settings, own, tail)
	if written >= 0 {
		rest = slices.Clone(rest)
		rest[written] = clock
	} else {
		rest = slices.Insert(slices.Clone(rest), 0, clock)
	}
	return append([]section{head}, rest...)
}

// inline is items as one setting called key, if they are only settings
// without comments and fit on a line.
func inline(key string, items []item) (item, bool) {
	settings := make([]keyValue, len(items))
	for i, it := range items {
		if !it.isSetting() || len(it.comments()) > 0 {
			return item{}, false
		}
		settings[i] = it.kv
	}
	value := inlineTable(settings)
	line := key + " = " + value
	return item{line: line, kv: keyValue{key: []string{key}, keys: []string{key}, value: value}}, fits(line)
}

func fits(line string) bool {
	return utf8.RuneCountInString(line) <= maxLine && !strings.Contains(line, "\n")
}

// unpack is the settings in it, which sets clock as an inline table or one
// of its settings with a dotted key, as they are written in a section.
func (it item) unpack() []item {
	if len(it.kv.key) > 1 {
		it.kv.key, it.kv.keys = it.kv.key[1:], it.kv.keys[1:]
		it.line = it.kv.text()
		if it.kv.trail != "" {
			it.line += "  " + it.kv.trail
		}
		return []item{it}
	}
	out := make([]item, len(it.kv.table))
	for i, kv := range it.kv.table {
		out[i] = item{line: kv.text(), kv: kv}
	}
	if len(out) > 0 {
		out[0].lead = it.commentsOutside(out)
	}
	return out
}

// commentsOutside lists the comments of it that are not inside the values of
// the settings unpacked from it.
func (it item) commentsOutside(unpacked []item) []string {
	left := it.comments()
	for _, u := range unpacked {
		for _, c := range u.kv.inside {
			if i := slices.Index(left, c); i >= 0 {
				left = slices.Delete(left, i, i+1)
			}
		}
	}
	return left
}

// isOneOf matches the settings with one of these undotted keys.
func isOneOf(keys ...string) func(item) bool {
	return func(it item) bool { return len(it.kv.key) == 1 && slices.Contains(keys, it.kv.key[0]) }
}

func isKey(s section, key ...string) bool { return slices.Equal(s.key, key) }

// headerComments lists the comments above and beside the header.
func (s section) headerComments() []string {
	if s.trail == "" {
		return s.lead
	}
	return append(slices.Clone(s.lead), s.trail)
}

// has reports whether the section has a setting that starts with one of keys.
func (s section) has(keys ...string) bool {
	return slices.ContainsFunc(s.items, func(it item) bool { return it.isSetting() && slices.Contains(keys, it.kv.key[0]) })
}

// split separates the comments that stand apart after the last setting.
func (s section) split() (items, tail []item) {
	end := s.afterSettings()
	for end < len(s.items) && !s.items[end].gap {
		end++
	}
	return slices.Clone(s.items[:end]), slices.Clone(s.items[end:])
}

// afterSettings is the index after the last setting.
func (s section) afterSettings() int {
	for i := len(s.items); i > 0; i-- {
		if s.items[i-1].isSetting() {
			return i
		}
	}
	return 0
}

// add puts settings after the last one.
func (s *section) add(items ...item) {
	at := s.afterSettings()
	items = slices.Clone(items)
	items[0].gap = at == 0 && len(s.items) > 0 && s.items[0].gap
	s.items = slices.Insert(slices.Clone(s.items), at, items...)
}

// take removes the settings that match and returns them.
func (s *section) take(match func(item) bool) []item {
	var kept, taken []item
	gap := false
	for _, it := range s.items {
		if match(it) {
			gap = gap || it.gap
			it.gap = false
			taken = append(taken, it)
			continue
		}
		it.gap = it.gap || gap
		gap = false
		kept = append(kept, it)
	}
	s.items = kept
	return taken
}

// forget removes settings of the section, but not the comments on them.
func (s *section) forget(keys ...string) {
	match := isOneOf(keys...)
	for i, it := range s.items {
		if about := it.comments(); match(it) && len(about) > 0 {
			s.items[i] = item{gap: it.gap, lead: about}
		}
	}
	s.take(match)
}

// join writes the sections with a blank line between them.
func join(sections []section) string {
	var parts []string
	for _, s := range sections {
		var lines []string
		if s.header != "" {
			lines = append(slices.Clone(s.lead), s.header)
		}
		for i, it := range s.items {
			if it.gap && len(lines) > 0 || i > 0 && !s.items[i-1].isSetting() {
				lines = append(lines, "")
			}
			lines = append(lines, it.lead...)
			if it.isSetting() {
				lines = append(lines, it.line)
			}
		}
		if len(lines) > 0 {
			parts = append(parts, strings.Join(lines, "\n")+"\n")
		}
	}
	return strings.Join(parts, "\n")
}

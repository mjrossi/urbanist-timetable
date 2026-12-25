package configedit

import (
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"
)

// Only this file uses the unstable package, whose interface may change with
// any version. A change that compiles but reports other positions fails the
// tests of Tidy.

// section is a table header with its settings, in the lines they are written
// in. The first section of a document has no header.
type section struct {
	// lead holds the comment lines directly above the header.
	lead   []string
	header string
	// trail is the comment beside the header.
	trail string
	// key is folded by foldKey.
	key []string
	// board is the index of the board the section belongs to, or -1.
	board int
	// pos is the section's place in the file.
	pos   int
	items []item
	// start is where the lead begins in the text, and end the end of the
	// last line that no blank line separates from the header. headerEnd is
	// the end of the header's line.
	start, headerEnd, end int
}

// item is a setting with its comments, or a comment that stands alone.
type item struct {
	// gap is set when a blank line comes before the item.
	gap bool
	// lead holds the comment lines directly above the setting, or the
	// comment that stands alone.
	lead []string
	// line is the setting as written, which can be several lines; it is
	// empty for a comment.
	line string
	kv   keyValue
	// start is where the item begins in the text, its lead included, and end
	// the end of its last line.
	start, end int
}

// keyValue is a setting in a section or in an inline table.
type keyValue struct {
	// key is folded by foldKey.
	key []string
	// keys and value are the key and value as written.
	keys  []string
	value string
	// from is where the key begins in the text, and start and stop are where
	// value is.
	from, start, stop int
	// trail is the comment beside the setting.
	trail string
	// table holds the settings of a value that is an inline table, and
	// inside, the comments within the value.
	table  []keyValue
	inside []string
}

// text is the setting as written, without its comment.
func (kv keyValue) text() string { return strings.Join(kv.keys, ".") + " = " + kv.value }

func (it item) isSetting() bool { return it.kv.key != nil }

// parseSections splits src, whose lines end in "\n", into sections.
func parseSections(src string) ([]section, error) {
	p := unstable.Parser{KeepComments: true}
	p.Reset([]byte(src))
	sections := []section{{board: -1}}
	boards := 0
	end := 0 // of the last expression's last line
	var pending []item
	for p.NextExpression() {
		n := p.Expression()
		start, stop := extent(src, n)
		first := strings.LastIndexByte(src[:start], '\n') + 1
		last := len(src)
		if i := strings.IndexByte(src[stop:], '\n'); i >= 0 {
			last = stop + i
		}
		gap := strings.TrimSpace(src[end:first]) == "" && strings.Count(src[end:first], "\n") > 1
		line := strings.TrimRight(src[first:last], " \t")

		cur := &sections[len(sections)-1]
		if n.Kind == unstable.KeyValue || !gap && cur.end == end {
			cur.end = last
		}
		end = last
		if n.Kind == unstable.Comment {
			if k := len(pending); k > 0 && !gap {
				pending[k-1].lead = append(pending[k-1].lead, line)
				pending[k-1].end = last
			} else {
				pending = append(pending, item{gap: gap, lead: []string{line}, start: first, end: last})
			}
			continue
		}
		// The comment directly above belongs to what follows it.
		var lead []string
		if k := len(pending); k > 0 && !gap {
			lead, gap, first = pending[k-1].lead, pending[k-1].gap, pending[k-1].start
			pending = pending[:k-1]
		}
		cur.items = append(cur.items, pending...)
		pending = nil

		trail := ""
		if c := n.Next(); c.Valid() && c.Kind == unstable.Comment {
			trail = commentText(c)
		}
		if n.Kind == unstable.KeyValue {
			kv := newKeyValue(src, n)
			kv.trail = trail
			cur.items = append(cur.items, item{gap: gap, lead: lead, line: line, kv: kv, start: first, end: last})
			continue
		}
		key, _ := keyOf(src, n)
		key = foldKey(key)
		s := section{lead: lead, header: line, trail: trail, key: key, board: -1, pos: len(sections), start: first, headerEnd: last, end: last}
		cur.end = min(cur.end, first)
		if key[0] == "boards" {
			if len(key) == 1 {
				boards++
			}
			s.board = boards - 1
		}
		sections = append(sections, s)
	}
	last := &sections[len(sections)-1]
	last.items = append(last.items, pending...)
	return sections, p.Error()
}

// insertProvider returns src with text, a provider section, after the last
// one, or before the first board when there is none.
func insertProvider(src, text string) (string, error) {
	sections, err := parseSections(src)
	if err != nil {
		return "", err
	}
	at := len(src)
	if i := slices.IndexFunc(sections, func(s section) bool { return s.board >= 0 }); i >= 0 {
		at = sections[i].start
	}
	for _, s := range sections {
		if len(s.key) > 0 && s.key[0] == "providers" {
			at = s.end
		}
	}
	return insertSection(src, text, at), nil
}

// insertSection returns src with text, a section, after the line that ends
// at, or before the line that starts there.
func insertSection(src, text string, at int) string {
	if strings.HasPrefix(src[at:], "\n") {
		at++
	}
	eol := lineEnd(src)
	out := joinBlank(src[:at], text, eol)
	if strings.HasPrefix(src[at:], eol) {
		return out + src[at:]
	}
	return joinBlank(out, src[at:], eol)
}

// cutSections returns src without the sections that match, and their
// comments. Those between two sections of one board go with them.
func cutSections(src string, match func(section) bool) (string, error) {
	sections, err := parseSections(src)
	if err != nil {
		return "", err
	}
	end := -1 // of the board's section after this one, when that was reached
	for i, s := range slices.Backward(sections) {
		if s.header == "" || !match(s) {
			continue
		}
		if end < 0 {
			end = s.end
		}
		if s.board >= 0 && len(s.key) > 1 && sections[i-1].board == s.board {
			continue
		}
		src = cutLines(src, s.start, end)
		end = -1
	}
	return src, nil
}

// cutLines returns src without the lines from start to stop, and without the
// blank lines that this would leave twice or at the end.
func cutLines(src string, start, stop int) string {
	before, after := src[:start], strings.TrimPrefix(src[stop:], "\n")
	eol := lineEnd(src)
	switch {
	case strings.TrimSpace(after) == "":
		for strings.HasSuffix(before, eol+eol) {
			before = strings.TrimSuffix(before, eol)
		}
		return before
	case before == "" || strings.HasSuffix(before, eol+eol):
		for strings.HasPrefix(after, eol) {
			after = strings.TrimPrefix(after, eol)
		}
	}
	return before + after
}

// lineEnd is how src ends its lines.
func lineEnd(src string) string {
	if strings.Contains(src, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// joinBlank joins two parts of a file with a blank line between them.
func joinBlank(a, b, eol string) string {
	if a == "" || b == "" {
		return a + b
	}
	for !strings.HasSuffix(a, eol+eol) {
		a += eol
	}
	return a + b
}

// extent is where the expression n starts, after any indentation or
// brackets, and a position on its last line.
func extent(src string, n *unstable.Node) (start, stop int) {
	if n.Kind == unstable.Table || n.Kind == unstable.ArrayTable {
		for it := n.Key(); it.Next(); {
			raw := it.Node().Raw
			if stop == 0 {
				start = int(raw.Offset)
			}
			stop = int(raw.Offset + raw.Length)
		}
		return start, stop
	}
	return int(n.Raw.Offset), int(n.Raw.Offset + n.Raw.Length)
}

// foldKey returns key in lowercase for comparing, as decoding takes a
// setting's name in any case. The names of provider sections are kept: those
// differ by case.
func foldKey(key []string) []string {
	out := make([]string, len(key))
	for i, k := range key {
		out[i] = strings.ToLower(k)
	}
	if len(key) > 1 && out[0] == "providers" {
		out[1] = key[1]
	}
	return out
}

// keyOf is the key of n, decoded and as written.
func keyOf(src string, n *unstable.Node) (key, written []string) {
	for it := n.Key(); it.Next(); {
		k := it.Node()
		key = append(key, string(k.Data))
		written = append(written, src[k.Raw.Offset:k.Raw.Offset+k.Raw.Length])
	}
	return key, written
}

func commentText(n *unstable.Node) string { return strings.TrimRight(string(n.Data), " \t") }

func newKeyValue(src string, n *unstable.Node) keyValue {
	kv := keyValue{}
	kv.key, kv.keys = keyOf(src, n)
	kv.key = foldKey(kv.key)
	if it := n.Key(); it.Next() {
		kv.from = int(it.Node().Raw.Offset)
	}
	kv.start, kv.stop = valueSpan(src, n)
	kv.value = src[kv.start:kv.stop]
	v := n.Value()
	collectComments(v, &kv.inside)
	if v.Kind == unstable.InlineTable {
		for it := v.Children(); it.Next(); {
			if c := it.Node(); c.Kind == unstable.KeyValue {
				kv.table = append(kv.table, newKeyValue(src, c))
			}
		}
	}
	return kv
}

// valueSpan is where the value of n, a setting, starts and ends.
func valueSpan(src string, n *unstable.Node) (start, stop int) {
	for it := n.Key(); it.Next(); {
		start = int(it.Node().Raw.Offset + it.Node().Raw.Length)
	}
	stop = int(n.Raw.Offset + n.Raw.Length)
	rest := strings.TrimLeft(src[start:stop], " \t")
	rest = strings.TrimLeft(strings.TrimPrefix(rest, "="), " \t")
	return stop - len(rest), stop
}

func collectComments(n *unstable.Node, out *[]string) {
	for it := n.Children(); it.Next(); {
		c := it.Node()
		if c.Kind == unstable.Comment {
			*out = append(*out, commentText(c))
		}
		collectComments(c, out)
	}
}

// edit is new text for the bytes from start to stop.
type edit struct {
	start, stop int
	text        string
}

// rewriteKeys returns src with the edits that change asks for. change is
// called with the full, folded key of every setting, those in inline tables and
// lists included; name spans the last part of its key as written.
func rewriteKeys(src string, change func(key []string, name, value edit, text string) []edit) (string, error) {
	p := unstable.Parser{}
	p.Reset([]byte(src))
	var edits []edit
	var visit func(prefix []string, n *unstable.Node)
	visit = func(prefix []string, n *unstable.Node) {
		if n.Kind != unstable.KeyValue {
			for it := n.Children(); it.Next(); {
				visit(prefix, it.Node())
			}
			return
		}
		key, _ := keyOf(src, n)
		var name, value edit
		for it := n.Key(); it.Next(); {
			name.start = int(it.Node().Raw.Offset)
			name.stop = name.start + int(it.Node().Raw.Length)
		}
		value.start, value.stop = valueSpan(src, n)
		full := slices.Concat(prefix, key)
		edits = append(edits, change(foldKey(full), name, value, string(n.Value().Data))...)
		visit(full, n.Value())
	}
	var table []string
	for p.NextExpression() {
		switch n := p.Expression(); n.Kind {
		case unstable.Table, unstable.ArrayTable:
			table, _ = keyOf(src, n)
		case unstable.KeyValue:
			visit(table, n)
		}
	}
	if err := p.Error(); err != nil {
		return "", err
	}
	slices.SortFunc(edits, func(a, b edit) int { return a.start - b.start })
	var out strings.Builder
	at := 0
	for _, e := range edits {
		out.WriteString(src[at:e.start] + e.text)
		at = e.stop
	}
	return out.String() + src[at:], nil
}

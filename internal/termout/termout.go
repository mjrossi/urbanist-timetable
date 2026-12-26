// Package termout renders departures for a terminal, as aligned text or as
// JSON for scripts.
package termout

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// Board is what one query shows: the departures at one or more stops.
type Board struct {
	// Name is the configured board shown, or empty for stops given on the
	// command line.
	Name string
	// Source is the provider block, system or type that was queried, or a
	// comma-separated list of them, including fallbacks that answered.
	Source string
	// Title names the stops, or gives their IDs.
	Title string
	// At is when the board was fetched. Every time is shown in its zone.
	At time.Time
	// ShowZone names that zone beside the time, for a reader whose own
	// clock may differ.
	ShowZone bool
	Window   time.Duration
	// Departures are already filtered.
	Departures []transit.Departure
	// Partial is set when part of the data could not be loaded.
	Partial bool
	// Problems are the errors behind Partial and Fallbacks, for the footer
	// to name.
	Problems []error
	// Fallbacks name the fallback sources shown for stops whose own source
	// failed, such as "sched:BC".
	Fallbacks []string
	// Next is the first departure past Window, for a board with none in
	// it; zero if unknown.
	Next time.Time
}

// Options shape the text output.
type Options struct {
	// Color draws each line name on its line color, for terminals.
	Color bool
	// PerRow caps departures per row and Limit caps rows; zero means no cap.
	PerRow, Limit int
	// MinutesOnly keeps waits of an hour or more in minutes, instead of
	// giving the time of departure.
	MinutesOnly bool
	// ShowZone names the time zone on every board, as Board.ShowZone does
	// on one.
	ShowZone bool
}

// Text writes b as a title line, then one row per line and destination,
// soonest first, with minutes until each departure, or its time when it is
// an hour or more away.
func Text(w io.Writer, b Board, o Options) error {
	title := Clean(b.Title)
	clock := b.At.Format("15:04")
	if b.ShowZone || o.ShowZone {
		clock = b.At.Format("15:04 MST")
	}
	rows := transit.Group(b.Departures, o.Limit, o.PerRow)
	if len(rows) == 0 {
		next := ""
		if !b.Next.IsZero() {
			next = "; next at " + nextText(b.Next, b.At)
		}
		_, err := fmt.Fprintf(w, "%s  %s\nNo departures in the next %s%s\n%s", title, clock, windowText(b.Window), next, footer(b))
		return err
	}

	t := newTextTable(rows, b.At, o.MinutesOnly)

	var sb strings.Builder
	lines := make([]string, len(t.cells))
	rowW := 0
	for i, c := range t.cells {
		var row strings.Builder
		if o.Color {
			// A badge: the name padded inside its line color.
			row.WriteString(colored(" "+pad(c.line, t.lineW)+" ", rows[i].Line.Color) + " ")
		} else {
			row.WriteString(pad(c.line, t.lineW+2))
		}
		row.WriteString(pad(c.headsign, t.headW+2))
		for j, m := range c.mins {
			if j > 0 {
				row.WriteByte(' ')
			}
			row.WriteString(strings.Repeat(" ", t.minW[j]-len(m)) + m)
		}
		lines[i] = strings.TrimRight(row.String(), " ")
		rowW = max(rowW, visibleWidth(lines[i]))
	}
	gap := max(rowW-width(title)-len(clock), 2)
	sb.WriteString(title + strings.Repeat(" ", gap) + clock + "\n")
	for _, l := range lines {
		sb.WriteString(l + "\n")
	}
	if t.scheduleOnly {
		sb.WriteString("* = schedule only\n")
	}
	if t.canceled {
		sb.WriteString("x = canceled\n")
	}
	sb.WriteString(footer(b))
	_, err := io.WriteString(w, sb.String())
	return err
}

// textTable is the text of a board's rows, with the column widths and the
// legend entries they need.
type textTable struct {
	cells        []textCells
	lineW, headW int
	// minW is the width of each column of waits.
	minW                   []int
	scheduleOnly, canceled bool
}

type textCells struct {
	line, headsign string
	mins           []string
}

func newTextTable(rows []transit.Row, at time.Time, minutesOnly bool) textTable {
	var t textTable
	// A line and headsign served in two directions, such as a loop, would
	// print as two identical rows without the direction.
	type route struct {
		line     transit.Line
		headsign string
	}
	ways := map[route]int{}
	for _, r := range rows {
		ways[route{r.Line.Rider(), r.Headsign}]++
	}
	for _, r := range rows {
		c := textCells{line: Clean(cmp.Or(r.Line.ShortName, r.Line.ID)), headsign: Clean(r.Headsign)}
		if r.Direction != "" && ways[route{r.Line.Rider(), r.Headsign}] > 1 {
			c.headsign = strings.TrimSpace(c.headsign + " (" + Clean(r.Direction) + ")")
		}
		day := date(at)
		for i, d := range r.Departures {
			m := waitText(d, at, &day, minutesOnly)
			switch {
			case d.Status == transit.StatusCanceled:
				m += "x"
				t.canceled = true
			case !d.Realtime():
				m += "*"
				t.scheduleOnly = true
			}
			c.mins = append(c.mins, m)
			if i == len(t.minW) {
				t.minW = append(t.minW, 0)
			}
			t.minW[i] = max(t.minW[i], len(m))
		}
		t.lineW = max(t.lineW, width(c.line))
		t.headW = max(t.headW, width(c.headsign))
		t.cells = append(t.cells, c)
	}
	return t
}

// waitText is the wait for d: in minutes, or from an hour on as its time.
// day is the date the row has reached; a time on another date names its day
// and moves day on, so that a row reads "23:30 Sat 08:05 08:35".
func waitText(d transit.Departure, at time.Time, day *time.Time, minutesOnly bool) string {
	t := d.Time().In(at.Location())
	m := d.MinutesUntil(at)
	// Where clocks go back in between, a time can read as a shorter wait.
	_, before := at.Zone()
	_, after := t.Zone()
	if minutesOnly || m < 60 || m+(after-before)/60 < 60 {
		return strconv.Itoa(m)
	}
	if date(t).Equal(*day) {
		return t.Format("15:04")
	}
	*day = date(t)
	if day.Sub(date(at)) < 7*24*time.Hour {
		return t.Format("Mon 15:04")
	}
	return t.Format("Jan 2 15:04")
}

// nextText is next's time, with its day unless that is at's.
func nextText(next, at time.Time) string {
	next = next.In(at.Location())
	clock := next.Format("15:04")
	switch date(next).Sub(date(at)) {
	case 0:
		return clock
	case 24 * time.Hour:
		return clock + " tomorrow"
	}
	return clock + " on " + next.Format("Monday")
}

// date is t's calendar date as a time in UTC, where every day has 24 hours.
func date(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// colored draws name on color with a readable foreground, or returns it
// unchanged when color is not "#RRGGBB".
func colored(name, color string) string {
	color = transit.NormalizeColor(color)
	if color == "" {
		return name
	}
	r, _ := strconv.ParseUint(color[1:3], 16, 8)
	g, _ := strconv.ParseUint(color[3:5], 16, 8)
	bl, _ := strconv.ParseUint(color[5:7], 16, 8)
	fg := "255;255;255"
	if 299*r+587*g+114*bl > 150_000 {
		fg = "0;0;0"
	}
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm\x1b[38;2;%sm%s\x1b[0m", r, g, bl, fg, name)
}

// footer says on screen that data is missing and why, since warnings
// printed elsewhere can scroll away or be cleared by a redraw.
func footer(b Board) string {
	var sb strings.Builder
	problems := Sentences(b.Problems...)
	switch {
	case b.Partial && len(problems) == 0:
		sb.WriteString("Some data is missing: see the warning.\n")
	case b.Partial:
		sb.WriteString("Some data could not be loaded.\n")
	}
	if len(b.Fallbacks) > 0 {
		sb.WriteString("Stop source unavailable; showing " + strings.Join(b.Fallbacks, ", ") + ".\n")
	}
	for _, s := range problems {
		sb.WriteString(s + "\n")
	}
	return sb.String()
}

// Sentences are the distinct sentences of the upstream problems in errs,
// cleaned for a terminal. Problems that differ only in Instance, such as
// one per stop's path, read the same, so they are told once.
func Sentences(errs ...error) []string {
	var out []string
	for _, p := range problems(errs) {
		if s := Clean(p.Sentence()); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// problems are the distinct upstream problems in errs.
func problems(errs []error) []*transit.Problem {
	return transit.Problems(errors.Join(errs...))
}

// Clean removes control and format characters, because text from feeds and
// servers is not trusted: escape sequences in it would drive the terminal,
// and bidirectional overrides would reorder what it shows.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// width is how many columns a terminal gives s.
func width(s string) int {
	n := 0
	for _, r := range s {
		n += runeWidth(r)
	}
	return n
}

// runeWidth is 0 for marks drawn over the letter before them, 2 for the wide
// characters of East Asian scripts and emoji, and otherwise 1.
func runeWidth(r rune) int {
	switch {
	case unicode.In(r, unicode.Mn, unicode.Me):
		return 0
	case unicode.Is(wide, r):
		return 2
	}
	return 1
}

// wide approximates Unicode's East Asian Width classes W and F by block, since
// the standard library has no table of them and golang.org/x/text is not an
// approved module.
var wide = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x1100, Hi: 0x115F, Stride: 1}, // Hangul Jamo, leading consonants
		{Lo: 0x2E80, Hi: 0x303E, Stride: 1}, // CJK radicals and punctuation
		{Lo: 0x3041, Hi: 0xA4CF, Stride: 1}, // Kana to Yi, with CJK ideographs
		{Lo: 0xA960, Hi: 0xA97F, Stride: 1}, // Hangul Jamo Extended-A
		{Lo: 0xAC00, Hi: 0xD7A3, Stride: 1}, // Hangul syllables
		{Lo: 0xF900, Hi: 0xFAFF, Stride: 1}, // CJK compatibility ideographs
		{Lo: 0xFE30, Hi: 0xFE6F, Stride: 1}, // CJK compatibility forms
		{Lo: 0xFF01, Hi: 0xFF60, Stride: 1}, // Fullwidth forms
		{Lo: 0xFFE0, Hi: 0xFFE6, Stride: 1}, // Fullwidth signs
	},
	R32: []unicode.Range32{
		{Lo: 0x1F300, Hi: 0x1F64F, Stride: 1}, // Symbols and emoticons
		{Lo: 0x1F680, Hi: 0x1F6FF, Stride: 1}, // Transport
		{Lo: 0x1F900, Hi: 0x1F9FF, Stride: 1}, // More symbols
		{Lo: 0x20000, Hi: 0x3FFFD, Stride: 1}, // CJK extensions
	},
}

// visibleWidth is width without the escape sequences colored adds.
func visibleWidth(s string) int {
	n, inEscape := 0, false
	for _, r := range s {
		switch {
		case r == '\x1b':
			inEscape = true
		case inEscape:
			inEscape = r != 'm'
		default:
			n += runeWidth(r)
		}
	}
	return n
}

func pad(s string, n int) string { return s + strings.Repeat(" ", max(n-width(s), 0)) }

type jsonBoard struct {
	Board      string          `json:"board,omitempty"`
	Source     string          `json:"source"`
	At         time.Time       `json:"at"`
	Partial    bool            `json:"partial"`
	Fallbacks  []string        `json:"fallbacks,omitempty"`
	Problems   []jsonProblem   `json:"problems,omitempty"`
	Departures []jsonDeparture `json:"departures"`
	Next       time.Time       `json:"next,omitzero"`
}

// jsonProblem is a transit.Problem as RFC 9457 problem details. Its type,
// always "about:blank", is left out as the RFC allows.
type jsonProblem struct {
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Detail    string `json:"detail,omitempty"`
	Instance  string `json:"instance,omitempty"`
	Requested string `json:"requested,omitempty"`
	Hint      string `json:"hint,omitempty"`
	Retryable bool   `json:"retryable"`
}

type jsonLine struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
	Mode  string `json:"mode"`
}

type jsonDeparture struct {
	Stop      string     `json:"stop"`
	Line      jsonLine   `json:"line"`
	Headsign  string     `json:"headsign"`
	Direction string     `json:"direction,omitempty"`
	Scheduled time.Time  `json:"scheduled,omitzero"`
	Predicted *time.Time `json:"predicted,omitzero"`
	Status    string     `json:"status"`
	Minutes   int        `json:"minutes"`
}

// JSON writes b as one indented JSON object, departures soonest first. The
// shape may change before 1.0.
func JSON(w io.Writer, b Board) error {
	return WriteJSON(w, jsonFor(b))
}

// JSONList writes boards as an indented JSON array of the objects JSON
// writes.
func JSONList(w io.Writer, boards []Board) error {
	out := make([]jsonBoard, len(boards))
	for i, b := range boards {
		out[i] = jsonFor(b)
	}
	return WriteJSON(w, out)
}

// Stops writes stop search results as aligned ID and name columns, with
// numbered set to number them from 1 for a prompt, and after each name the
// lines lines gives for its stop and where they go, if any.
func Stops(w io.Writer, stops []transit.Stop, numbered bool, lines map[string][]transit.StopLine) {
	rows := make([][]string, len(stops))
	for i, s := range stops {
		rows[i] = []string{s.ID, s.Name, stopLineList(lines[s.ID])}
		if numbered {
			rows[i] = append([]string{"  " + strconv.Itoa(i+1)}, rows[i]...)
		}
	}
	Table(w, rows)
}

// maxLines caps the lines listed for one stop, so a busy station does not
// run off the screen.
const maxLines = 8

// stopLineList names lines by short name, or ID, each with where it goes,
// up to maxLines. Lines are set apart with semicolons when any has a
// headsign, since headsigns may hold commas.
func stopLineList(lines []transit.StopLine) string {
	sep := ", "
	if slices.ContainsFunc(lines, func(l transit.StopLine) bool { return len(l.Headsigns) > 0 }) {
		sep = "; "
	}
	var parts []string
	for _, l := range lines[:min(len(lines), maxLines)] {
		name := cmp.Or(l.Line.ShortName, l.Line.ID)
		parts = append(parts, name+destinations(name, l.Headsigns))
	}
	out := strings.Join(parts, sep)
	if len(lines) > maxLines {
		out += fmt.Sprintf(" and %d more lines", len(lines)-maxLines)
	}
	return out
}

// destinations is " to A", " to A or B", or " to A or B or N more",
// without line's name where a headsign starts with it, as some agencies'
// do. Headsigns are joined with "or" since they may hold commas.
func destinations(line string, headsigns []string) string {
	headsigns = slices.Clone(headsigns)
	for i, h := range headsigns {
		if rest, ok := strings.CutPrefix(h, line+" "); ok && rest != "" {
			headsigns[i] = rest
		}
	}
	slices.Sort(headsigns)
	headsigns = slices.Compact(headsigns)
	switch len(headsigns) {
	case 0:
		return ""
	case 1, 2:
		return " to " + strings.Join(headsigns, " or ")
	}
	return fmt.Sprintf(" to %s or %s or %d more", headsigns[0], headsigns[1], len(headsigns)-2)
}

// Table writes rows as columns two spaces apart, removing control
// characters from every cell, since cells may hold text from outside
// sources. The last column is not padded.
func Table(w io.Writer, rows [][]string) {
	var widths []int
	for _, r := range rows {
		for i, c := range r {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], width(Clean(c)))
		}
	}
	for _, r := range rows {
		var b strings.Builder
		for i, c := range r {
			if i == len(r)-1 {
				b.WriteString(Clean(c))
				break
			}
			b.WriteString(pad(Clean(c), widths[i]) + "  ")
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}
}

// StopsJSON writes stop search results as an indented JSON array.
func StopsJSON(w io.Writer, stops []transit.Stop) error {
	type jsonStop struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Station bool   `json:"station,omitempty"`
	}
	out := make([]jsonStop, len(stops))
	for i, s := range stops {
		out[i] = jsonStop{ID: s.ID, Name: s.Name, Station: s.Station}
	}
	return WriteJSON(w, out)
}

// WriteJSON writes v as indented JSON.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func jsonFor(b Board) jsonBoard {
	deps := slices.Clone(b.Departures)
	transit.SortByTime(deps)
	loc := b.At.Location()
	out := jsonBoard{Board: b.Name, Source: b.Source, At: b.At, Partial: b.Partial, Fallbacks: b.Fallbacks, Departures: []jsonDeparture{}, Next: b.Next.In(loc)}
	for _, p := range problems(b.Problems) {
		out.Problems = append(out.Problems, jsonProblem{Title: p.Title, Status: p.Status, Detail: p.Detail, Instance: p.Instance, Requested: p.Requested, Hint: p.Hint, Retryable: p.Retryable})
	}
	for _, d := range deps {
		predicted := d.Predicted
		if predicted != nil {
			t := predicted.In(loc)
			predicted = &t
		}
		out.Departures = append(out.Departures, jsonDeparture{
			Stop:      d.StopID,
			Line:      jsonLine{ID: d.Line.ID, Name: cmp.Or(d.Line.ShortName, d.Line.ID), Color: d.Line.Color, Mode: string(d.Line.Mode)},
			Headsign:  d.Headsign,
			Direction: d.Direction,
			Scheduled: d.Scheduled.In(loc),
			Predicted: predicted,
			Status:    string(d.Status),
			Minutes:   d.MinutesUntil(b.At),
		})
	}
	return out
}

// LineNames lists the distinct lines of deps, cleaned for a terminal and
// sorted.
func LineNames(deps []transit.Departure) []string {
	var names []string
	for _, d := range deps {
		// A feed without its schedule can leave a line without a name.
		if n := Clean(cmp.Or(d.Line.ShortName, d.Line.ID)); n != "" && n != "unknown" {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// windowText is d in minutes, or in hours when it is two or more whole ones.
func windowText(d time.Duration) string {
	if d >= 2*time.Hour && d%time.Hour == 0 {
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes()))
}

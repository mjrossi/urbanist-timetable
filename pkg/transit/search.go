package transit

import (
	"slices"
	"strings"
	"unicode"

	"github.com/mjrossi/urbanist-timetable/internal/fold"
)

// shortForms are the abbreviations schedules use in stop names, by the word
// a rider would type.
var shortForms = map[string][]string{
	"avenue": {"av", "ave"}, "boulevard": {"blvd"}, "center": {"ctr"},
	"centre": {"ctr"}, //nolint:misspell // British stop names
	"drive":  {"dr"}, "fort": {"ft"}, "heights": {"hts"}, "highway": {"hwy"}, "junction": {"jct"},
	"lane": {"ln"}, "mount": {"mt"}, "parkway": {"pkwy"}, "place": {"pl"}, "road": {"rd"},
	"saint": {"st"}, "square": {"sq"}, "station": {"sta", "stn"}, "street": {"st"},
	"terminal": {"term"}, "turnpike": {"tpke"},
}

// MatchesSearch reports whether every word of search appears in name,
// ignoring case and common Latin accents. A word may match inside a word of
// name, so "bahnhof" finds "Hauptbahnhof", and "square" and "sq" find each
// other. An empty search matches nothing.
func MatchesSearch(name, search string) bool {
	words := strings.Fields(fold.String(search))
	if len(words) == 0 {
		return false
	}
	n := fold.String(name)
	inName := strings.FieldsFunc(n, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		if !strings.Contains(n, w) && !matchesShortForm(inName, w) {
			return false
		}
	}
	return true
}

// matchesShortForm reports whether a word of name abbreviates w, or is what
// w abbreviates. Only whole words count: "st" is inside too many others.
func matchesShortForm(name []string, w string) bool {
	return slices.ContainsFunc(name, func(n string) bool {
		return slices.Contains(shortForms[w], n) || slices.Contains(shortForms[n], w)
	})
}

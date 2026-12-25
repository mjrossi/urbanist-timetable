package transit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/mjrossi/urbanist-timetable/internal/fold"
)

// shortForms groups the ways one word is written in stop names.
var shortForms = [][]string{
	{"avenue", "ave", "av"},
	{"bahnhof", "bhf", "bf"},
	{"boulevard", "blvd"},
	{"center", "centre", "ctr"}, //nolint:misspell // British stop names
	{"drive", "dr"},
	{"fort", "ft"},
	{"hauptbahnhof", "hbf"},
	{"heights", "hts"},
	{"highway", "hwy"},
	{"junction", "jct"},
	{"lane", "ln"},
	{"mount", "mt"},
	{"parkway", "pkwy"},
	{"place", "pl"},
	{"road", "rd"},
	{"square", "sq"},
	{"station", "stn", "sta"},
	{"street", "st"},
	{"terminal", "term"},
	{"turnpike", "tpke"},
}

// connectors join the streets of a corner, which each agency writes its own
// way.
var connectors = []string{"and", "at", "und"}

// saintAbbreviated finds "St" where it is Saint: before a name, and not
// after a number, as in "42 St Station".
var saintAbbreviated = regexp.MustCompile(`(^|[a-z.),/@&] |[-/(])st\.? +[a-z]`)

// umlauts spells out the letters that fold.String reduces to one, for
// people whose keyboard lacks them.
var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ø", "oe", "å", "aa")

// MatchesSearch reports whether every word of search appears in name,
// ignoring case, common Latin accents, and words such as "and" that join
// the streets of a corner. A word may match inside a word of name, so
// "bahnhof" finds "Hauptbahnhof", and a common short form matches the whole
// word, so "square" and "Sq" find each other. An empty search matches
// nothing.
func MatchesSearch(name, search string) bool {
	words := strings.Fields(fold.String(search))
	if len(words) == 0 {
		return false
	}
	n := searchName{folded: fold.String(name), name: name}
	matched := false
	for _, w := range words {
		if slices.Contains(connectors, w) && len(words) > 1 {
			continue
		}
		parts := splitWords(w)
		if len(parts) == 0 {
			continue
		}
		if !strings.Contains(n.folded, w) && slices.ContainsFunc(parts, func(part string) bool { return !n.has(part) }) {
			return false
		}
		matched = true
	}
	return matched
}

// searchName is a stop's name as MatchesSearch looks through it.
type searchName struct {
	name, folded string
}

func (n searchName) has(w string) bool {
	if strings.Contains(n.folded, w) || w == "saint" && saintAbbreviated.MatchString(n.folded) {
		return true
	}
	// German writes the street into the name: "Hermannstr." is
	// "Hermannstraße".
	if stem, ok := strings.CutSuffix(w, "strasse"); ok {
		if slices.ContainsFunc(append(splitWords(n.folded), splitWords(n.spelledOut())...), func(have string) bool { return strings.HasSuffix(have, stem+"str") }) {
			return true
		}
	}
	// Only whole words count: "st" is inside too many others.
	for _, group := range shortForms {
		if slices.Contains(group, w) {
			return n.hasWord(func(have string) bool { return slices.Contains(group, have) })
		}
	}
	return strings.Contains(n.spelledOut(), w)
}

// spelledOut is the name folded with its umlauts as two letters.
func (n searchName) spelledOut() string {
	return fold.String(umlauts.Replace(strings.ToLower(n.name)))
}

func (n searchName) hasWord(match func(string) bool) bool {
	return slices.ContainsFunc(splitWords(n.folded), match)
}

func splitWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

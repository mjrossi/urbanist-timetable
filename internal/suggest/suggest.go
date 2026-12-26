// Package suggest finds what a mistyped name or search was meant to be.
package suggest

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mjrossi/urbanist-timetable/internal/fold"
)

// minPrefix is how much of a name says which one was meant.
const minPrefix = 3

// Closest returns the shortest candidate that name is the start of, else the
// one most like it, or "" when none is close enough to be a likely typo.
func Closest(name string, candidates []string) string {
	name = strings.ToLower(name)
	whole := ""
	for _, c := range candidates {
		if len(name) >= minPrefix && strings.HasPrefix(strings.ToLower(c), name) && (whole == "" || len(c) < len(whole)) {
			whole = c
		}
	}
	if whole != "" {
		return whole
	}
	best, bestDist := "", -1
	for _, c := range candidates {
		d := distance(name, strings.ToLower(c))
		if d < bestDist || bestDist < 0 {
			best, bestDist = c, d
		}
	}
	if bestDist < 0 || bestDist > max(2, len(name)/3) {
		return ""
	}
	return best
}

// minWord is the shortest word Word corrects, and longWord the shortest that
// may be two edits away. Words of a search are compared with thousands, so a
// looser limit would find one for any word.
const (
	minWord  = 4
	longWord = 6
)

// Word returns the one of known that word is probably a typo of, or "". It is
// "" too when word starts one of known, since a search finds that. known are
// Words.
func Word(word string, known []string) string {
	word = fold.String(word)
	if !Correctable(word) {
		return ""
	}
	limit := 1
	if utf8.RuneCountInString(word) >= longWord {
		limit = 2
	}
	best, bestDist := "", limit+1
	for _, k := range known {
		if strings.HasPrefix(k, word) {
			return ""
		}
		if d := distance(word, k); d < bestDist {
			best, bestDist = k, d
		}
	}
	return best
}

// Correctable reports whether Word considers word: long enough to tell, and
// without digits, which make it a number or an ID.
func Correctable(word string) bool {
	return utf8.RuneCountInString(word) >= minWord && !strings.ContainsFunc(word, unicode.IsDigit)
}

// Words splits text into its words, lowercase and without accents.
func Words(text string) []string {
	return strings.FieldsFunc(fold.String(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// distance is the edit distance between a and b, by rune: letters added,
// dropped or changed, and neighbors swapped, the commonest slip in typing.
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

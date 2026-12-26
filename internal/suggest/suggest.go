// Package suggest finds what a mistyped name or search was meant to be.
package suggest

import (
	"slices"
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

// minWord is the shortest word that Search corrects, and longWord the shortest
// that may be two edits away. Words of a search are compared with thousands,
// so a looser limit turns real names into others: with two edits, "bruges" is
// "buses".
const (
	minWord  = 4
	longWord = 8
)

// Search returns search with its mistyped words replaced by the closest in
// texts, or "" when there are none or the result finds none of texts. A word
// that finds a text by itself is not mistyped.
func Search(search string, texts []string, finds func(text, search string) bool) string {
	found := func(s string) bool {
		return slices.ContainsFunc(texts, func(t string) bool { return finds(t, s) })
	}
	var known []string
	for _, t := range texts {
		known = append(known, Words(t)...)
	}
	words := Words(search)
	changed := false
	for i, w := range words {
		if !Correctable(w) || found(w) {
			continue
		}
		if fix := closestWord(w, known); fix != "" {
			words[i], changed = fix, true
		}
	}
	corrected := strings.Join(words, " ")
	if !changed || !found(corrected) {
		return ""
	}
	return corrected
}

// Correctable reports whether Search tries to correct word: long enough to
// tell, and without digits, which make it a number or an ID.
func Correctable(word string) bool {
	return utf8.RuneCountInString(word) >= minWord && !strings.ContainsFunc(word, unicode.IsDigit)
}

// closestWord returns the one of known that word is probably a typo of, or "".
func closestWord(word string, known []string) string {
	limit := 1
	if utf8.RuneCountInString(word) >= longWord {
		limit = 2
	}
	best, bestDist := "", limit+1
	for _, k := range known {
		if !Correctable(k) {
			continue
		}
		if d := distance(word, k); d < bestDist {
			best, bestDist = k, d
		}
	}
	return best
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

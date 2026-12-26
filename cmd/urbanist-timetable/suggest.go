package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mjrossi/urbanist-timetable/internal/suggest"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// didYouMean is "; did you mean X?" for the candidate closest to name, or
// "" when none is close.
func didYouMean(name string, candidates []string) string {
	if s := suggest.Closest(name, candidates); s != "" {
		return fmt.Sprintf("; did you mean %q?", s)
	}
	return ""
}

// noMatches is the line for a search that found nothing: found with the
// corrected search, or else with advice.
func noMatches(found, corrected, advice string) string {
	if corrected != "" {
		return fmt.Sprintf("%s; did you mean %q?", found, termout.Clean(corrected))
	}
	return found + "; " + advice
}

// suggestPrefix is how much of a word suggestStops searches for.
const suggestPrefix = 4

// suggestStops returns search with its longest word corrected, or "" when
// that finds no stop. It looks for the word among the stops that match its
// first letters: one more search, since each can cost a request against a
// quota. A failure only loses the suggestion.
func suggestStops(ctx context.Context, searcher transit.StopSearcher, search string) string {
	words := suggest.Words(search)
	longest := 0
	for i, w := range words {
		if utf8.RuneCountInString(w) > utf8.RuneCountInString(words[longest]) {
			longest = i
		}
	}
	if len(words) == 0 || !suggest.Correctable(words[longest]) {
		return ""
	}
	stops, _ := searcher.SearchStops(ctx, string([]rune(words[longest])[:suggestPrefix]))
	var known []string
	for _, s := range stops {
		known = append(known, suggest.Words(s.Name)...)
	}
	word := suggest.Word(words[longest], known)
	if word == "" {
		return ""
	}
	words[longest] = word
	corrected := strings.Join(words, " ")
	if !slices.ContainsFunc(stops, func(s transit.Stop) bool { return transit.MatchesSearch(s.Name, corrected) }) {
		return ""
	}
	return corrected
}

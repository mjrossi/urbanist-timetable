package main

import (
	"context"
	"fmt"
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

// noMatches says that a search found nothing, with the search that was
// probably meant, if any, and advice.
func noMatches(found, corrected, advice string) string {
	if corrected != "" {
		return fmt.Sprintf("%s; did you mean %q? Or %s", found, termout.Clean(corrected), advice)
	}
	return found + "; " + advice
}

// suggestPrefix is how much of a word suggestStops searches for.
const suggestPrefix = 4

// suggestStops returns search with its mistyped words corrected, or "" when
// that finds no stop or p cannot search. It knows only the stops that match
// the first letters of the longest word: one more search, since each can cost
// a request against a quota. A failure only loses the suggestion.
func suggestStops(ctx context.Context, p transit.Provider, search string) string {
	longest := ""
	for _, w := range suggest.Words(search) {
		if utf8.RuneCountInString(w) > utf8.RuneCountInString(longest) {
			longest = w
		}
	}
	searcher, ok := p.(transit.StopSearcher)
	if !ok || !suggest.Correctable(longest) {
		return ""
	}
	prefix := []rune(longest)
	stops, _ := searcher.SearchStops(ctx, string(prefix[:min(len(prefix), suggestPrefix)]))
	names := make([]string, len(stops))
	for i, s := range stops {
		names[i] = s.Name
	}
	return suggest.Search(search, names, transit.MatchesSearch)
}

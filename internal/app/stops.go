package app

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mjrossi/urbanist-timetable/internal/fold"
	"github.com/mjrossi/urbanist-timetable/internal/suggest"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// RankStops puts the stops that search names first, then those whose names
// start with it, those that have its words, and those found in another way,
// such as by a station's address.
func RankStops(stops []transit.Stop, search string) {
	words := fold.String(strings.TrimSpace(search))
	rank := func(s transit.Stop) int {
		name := fold.String(s.Name)
		switch {
		case name == words || strings.EqualFold(s.ID, words):
			return 0
		case strings.HasPrefix(name, words):
			return 1
		case transit.MatchesSearch(s.Name, search):
			return 2
		}
		return 3
	}
	slices.SortStableFunc(stops, func(a, b transit.Stop) int { return rank(a) - rank(b) })
}

// suggestPrefix is how much of a word SuggestStops searches for.
const suggestPrefix = 4

// SuggestStops returns search with its mistyped words corrected, or "" when
// that finds no stop or p cannot search. It knows only the stops that match
// the first letters of the longest word: one more search, since each can cost
// a request against a quota. A failure only loses the suggestion.
func SuggestStops(ctx context.Context, p transit.Provider, search string) string {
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

// maxLinedStops caps the stops SharedNameLines asks about: each can cost
// a request against a quota.
const maxLinedStops = 10

// SharedNameLines asks p which lines serve the stops whose names repeat,
// such as one stop per side of a street, and where they go from each, so
// they can be told apart. It gives nothing when p cannot tell, or the
// names are all different; a failure only loses the hint.
func SharedNameLines(ctx context.Context, p transit.Provider, stops []transit.Stop, now time.Time) map[string][]transit.StopLine {
	liner, ok := p.(transit.StopLiner)
	if !ok {
		return nil
	}
	count := map[string]int{}
	for _, s := range stops {
		count[fold.String(s.Name)]++
	}
	var ids []string
	for _, s := range stops {
		if count[fold.String(s.Name)] > 1 && len(ids) < maxLinedStops {
			ids = append(ids, s.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	lines, _ := liner.StopLines(ctx, ids, now)
	return lines
}

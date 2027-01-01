package main

import (
	"fmt"

	"github.com/mjrossi/urbanist-timetable/internal/suggest"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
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

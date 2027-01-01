// Package display is what every way to show departures shares: what there is to
// show, and making its text safe and readable. The terminal (termout) and the
// API build on it.
package display

import (
	"cmp"
	"slices"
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
	At     time.Time
	Window time.Duration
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

// NextText is next's time, with its day unless that is at's.
func NextText(next, at time.Time) string {
	next = next.In(at.Location())
	clock := next.Format("15:04")
	switch Day(next).Sub(Day(at)) {
	case 0:
		return clock
	case 24 * time.Hour:
		return clock + " tomorrow"
	}
	return clock + " on " + next.Format("Monday")
}

// Day is t's calendar date as a time in UTC, where every day has 24 hours.
func Day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Clean removes control and format characters, because text from feeds and
// servers is not trusted: escape sequences in it would drive a terminal, and
// bidirectional overrides would reorder what is shown.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// LineNames lists the distinct lines of deps, cleaned and sorted.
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

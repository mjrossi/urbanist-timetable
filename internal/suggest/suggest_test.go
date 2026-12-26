package suggest_test

import (
	"strings"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/suggest"
)

func TestClosest(t *testing.T) {
	names := []string{"departures", "stops", "systems", "config", "clock"}
	tests := map[string]string{
		"departuers": "departures",
		"sytems":     "systems",
		"Clock":      "clock",
		"weather":    "",
		"depart":     "departures",
		"st":         "",
		"":           "",
	}
	for in, want := range tests {
		if got := suggest.Closest(in, names); got != want {
			t.Errorf("Closest(%q) = %q, want %q", in, got, want)
		}
	}
}

// A swap of neighbors is one edit, so it beats a candidate two edits away.
func TestClosestPrefersASwap(t *testing.T) {
	if got := suggest.Closest("hmoe", []string{"mode", "home"}); got != "home" {
		t.Errorf("Closest = %q, want home", got)
	}
}

func TestSearch(t *testing.T) {
	texts := []string{"Embarcadero", "Harvard Sq", "Harvard Squire Rd", "São Sebastião (Main)", "Line 7000", "Per Buses"}
	finds := func(text, search string) bool {
		if search == "square" {
			return strings.Contains(text, "Sq") // as stop search does
		}
		for _, w := range suggest.Words(search) {
			if !strings.Contains(strings.Join(suggest.Words(text), " "), w) {
				return false
			}
		}
		return true
	}
	tests := map[string]string{
		"embarcodero":       "embarcadero",
		"embracadreo":       "embarcadero", // two edits in a long word
		"harvrad":           "harvard",
		"Harvrad Sqiure":    "harvard squire", // every word
		"square":            "",               // finds "Sq"
		"sebastio":          "sebastiao",
		"embarc":            "", // the start of a known word
		"mian":              "main",
		"mxxn":              "", // two edits, too many for a short word
		"bruges":            "",
		"perm":              "", // "per" is too short to be sure of
		"san":               "", // too short to tell
		"7001":              "", // a number is not a typo
		"weather":           "",
		"embarcodero nowhr": "", // corrected, it still finds nothing
		"":                  "",
	}
	for in, want := range tests {
		if got := suggest.Search(in, texts, finds); got != want {
			t.Errorf("Search(%q) = %q, want %q", in, got, want)
		}
	}
}

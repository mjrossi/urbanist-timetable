package suggest_test

import (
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

func TestWord(t *testing.T) {
	known := suggest.Words("Embarcadero; Harvard Sq, São Sebastião (Main) Line 7000")
	tests := map[string]string{
		"embarcodero": "embarcadero",
		"harvrad":     "harvard",
		"Sebastiao":   "", // right but for the accent, which searches ignore
		"sebastio":    "sebastiao",
		"embarc":      "", // the start of a known word
		"mian":        "main",
		"mxxn":        "", // two edits, too many for a short word
		"mainn":       "main",
		"san":         "", // too short to tell
		"7001":        "", // a number is not a typo
		"weather":     "",
		"":            "",
	}
	for in, want := range tests {
		if got := suggest.Word(in, known); got != want {
			t.Errorf("Word(%q) = %q, want %q", in, got, want)
		}
	}
}

package app

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// countingSearcher finds stops as the providers do, and counts the searches.
type countingSearcher struct {
	transit.Provider
	names    []string
	searches int
}

func (s *countingSearcher) SearchStops(_ context.Context, search string) ([]transit.Stop, error) {
	s.searches++
	var out []transit.Stop
	for _, n := range s.names {
		if transit.MatchesSearch(n, search) {
			out = append(out, transit.Stop{ID: n, Name: n})
		}
	}
	return out, nil
}

func TestSuggestStops(t *testing.T) {
	names := []string{"Embarcadero", "Harvard Sq @ Garden St", "Harvard Ave", "Cais do Sodré"}
	tests := map[string]struct {
		want     string
		searches int
	}{
		"embarcodero":     {"embarcadero", 1},
		"harvrad square":  {"harvard square", 1},
		"harvrad gardne":  {"harvard garden", 1},
		"harvrad station": {"", 1}, // corrected, it still finds nothing
		"nowhere":         {"", 1},
		"xyz":             {"", 0},
		"70061":           {"", 0},
	}
	for search, tt := range tests {
		s := &countingSearcher{names: names}
		if got := SuggestStops(t.Context(), s, search); got != tt.want || s.searches != tt.searches {
			t.Errorf("SuggestStops(%q) = %q after %d searches, want %q after %d", search, got, s.searches, tt.want, tt.searches)
		}
	}
}

// linerSource records which stops it is asked for lines about.
type linerSource struct {
	transit.Provider
	asked *[]string
}

func (s linerSource) StopLines(_ context.Context, ids []string, _ time.Time) (map[string][]transit.StopLine, error) {
	*s.asked = append(*s.asked, ids...)
	out := map[string][]transit.StopLine{}
	for _, id := range ids {
		out[id] = []transit.StopLine{{Line: transit.Line{ID: "L" + id, ShortName: "L" + id}}}
	}
	return out, nil
}

func TestSharedNameLinesAsksOnlyAboutRepeatedNames(t *testing.T) {
	var asked []string
	stops := []transit.Stop{{ID: "1", Name: "Pike St"}, {ID: "2", Name: "Market"}, {ID: "3", Name: "PIKE ST"}}
	got := SharedNameLines(t.Context(), linerSource{asked: &asked}, stops, time.Now())
	if diff := cmp.Diff([]string{"1", "3"}, asked); diff != "" {
		t.Errorf("asked (-want +got):\n%s", diff)
	}
	if len(got) != 2 {
		t.Errorf("lines %v", got)
	}
	asked = nil
	many := make([]transit.Stop, maxLinedStops+1)
	for i := range many {
		many[i] = transit.Stop{ID: strconv.Itoa(i), Name: "Hub"}
	}
	SharedNameLines(t.Context(), linerSource{asked: &asked}, many, time.Now())
	if len(asked) != maxLinedStops {
		t.Errorf("asked about %d stops, want at most %d", len(asked), maxLinedStops)
	}
	if got := SharedNameLines(t.Context(), &countingSearcher{}, stops, time.Now()); got != nil {
		t.Errorf("a provider without StopLines gave %v", got)
	}
}

func TestRankStops(t *testing.T) {
	stops := []transit.Stop{{ID: "a", Name: "Beverly"}, {ID: "b", Name: "Cedar Park Street"}, {ID: "c", Name: "Park Street Station"}, {ID: "d", Name: "Park Street"}, {ID: "e", Name: "park street"}}
	RankStops(stops, "Park Street")
	var got strings.Builder
	for _, s := range stops {
		got.WriteString(s.ID)
	}
	if got.String() != "decba" {
		t.Errorf("order %s, want decba", got.String())
	}
}

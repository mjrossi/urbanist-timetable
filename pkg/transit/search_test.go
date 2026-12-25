package transit_test

import (
	"testing"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func TestMatchesSearch(t *testing.T) {
	tests := []struct {
		name, search string
		want         bool
	}{
		{"Cais do Sodré (Metro)", "cais sodre", true},
		{"Cais do Sodré (Metro)", "SODRÉ metro", true},
		{"São Sebastião", "sao sebastiao", true},
		{"Baixa/Chiado", "chiado baixa", true},
		{"Baixa/Chiado", "chiado rossio", false},
		{"Rautatientori", "tori", true},
		{"King's Cross St. Pancras", "kings cross", true},
		{"Times Sq-42 St", "times square", true},
		{"Times Sq-42 St", "Times Square 42 Street", true},
		{"Eastern Parkway", "eastern pkwy", true},
		{"Atlantic Av-Barclays Ctr", "atlantic ave", true},
		{"Times Sq-42 St", "times sq.", true},
		{"St George", "st. george", true},
		{"St. Paul's", "saint pauls", true},
		{"Kings Cross St Pancras", "saint pancras", true},
		{"103 St", "saint", false},
		{"137 St-City College", "saint", false},
		{"42 St Station", "saint", false},
		{"West End", "saint", false},
		{"S+U Warschauer Str. (Berlin)", "Warschauer Straße", true},
		{"U Hermannstr. (Berlin)", "hermannstrasse", true},
		{"Mariahilfer Straße", "mariahilfer str.", true},
		{"Müllerstr.", "muellerstrasse", true},
		{"Müllerstr.", "müllerstraße", true},
		{"Müllerstraße", "muellerstr", true},
		{"Australia", "straße", false},
		{"S+U Berlin Hauptbahnhof", "berlin hbf", true},
		{"S Schönhauser Allee", "schoenhauser allee", true},
		{"Harvard Ave @ Commonwealth Ave", "harvard ave and commonwealth", true},
		{"Barrington St Before Duke St", "barrington&duke", true},
		{"Harvard Ave @ Commonwealth Ave", "harvard & commonwealth", true},
		{"Strand", "and", true},
		{"Alameda", "&", false},
		{"Eastbourne", "street", false},
		{"Alameda", "", false},
		{"Alameda", "   ", false},
	}
	for _, tt := range tests {
		if got := transit.MatchesSearch(tt.name, tt.search); got != tt.want {
			t.Errorf("MatchesSearch(%q, %q) = %v, want %v", tt.name, tt.search, got, tt.want)
		}
	}
}

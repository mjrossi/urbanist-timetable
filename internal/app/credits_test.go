package app

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// published is a provider whose data names its publisher.
type published string

func (published) Departures(context.Context, transit.Query) ([]transit.Departure, error) {
	return nil, nil
}
func (p published) Publisher() string { return string(p) }

const bus = "[providers.bus]\nstatic_url = \"https://example.org/g.zip\"\n"

func creditApp() *App {
	return &App{Now: func() time.Time { return time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC) }}
}

func TestCredits(t *testing.T) {
	const terms, tl = "https://example.org/terms", "https://www.transit.land/terms"
	unstated := transit.Credit{Text: "Data from bus. License not stated: ask the agency before reusing it."}
	tests := map[string]struct {
		src   string
		p     transit.Provider
		names []string
		want  []transit.Credit
	}{
		"a verified system": {names: []string{"bart"}, want: []transit.Credit{{Text: "Data from BART.", URL: "https://www.bart.gov/schedules/developers/developer-license-agreement", Label: "Terms"}}},
		"this year":         {names: []string{"hsl"}, want: []transit.Credit{{Text: "© HSL 2027.", URL: "https://www.hsl.fi/en/opendata", Label: "Terms"}}},
		"the same system twice": {
			src: "[providers.a]\nsystem = \"bart\"\n", names: []string{"a", "bart"},
			want: []transit.Credit{{Text: "Data from BART.", URL: "https://www.bart.gov/schedules/developers/developer-license-agreement", Label: "Terms"}},
		},
		"a credit of the person's own": {
			src: bus + "credit = \"Thanks to the bus.\"\nlicense = \"" + terms + "\"\n", names: []string{"bus"},
			want: []transit.Credit{{Text: "Thanks to the bus.", URL: terms, Label: "License"}},
		},
		"a license's address": {
			src: bus + "license = \"" + terms + "\"\n", p: published("Example Bus Co."), names: []string{"bus"},
			want: []transit.Credit{{Text: "Data from Example Bus Co.", URL: terms, Label: "License"}},
		},
		"a license's identifier": {
			src: bus + "license = \"CC-BY-4.0\"\n", p: published("Example Bus"), names: []string{"bus"},
			want: []transit.Credit{{Text: "Data from Example Bus, licensed CC-BY-4.0.", URL: "https://spdx.org/licenses/CC-BY-4.0.html", Label: "License"}},
		},
		"no license": {
			src: bus, p: published("Example Bus"), names: []string{"bus"},
			want: []transit.Credit{{Text: "Data from Example Bus. License not stated: ask the agency before reusing it."}},
		},
		"not loaded yet": {src: bus, p: published(""), names: []string{"bus"}, want: []transit.Credit{unstated}},
		"no provider":    {src: bus, names: []string{"bus"}, want: []transit.Credit{unstated}},
		"through Transitland": {
			src: "[providers.bus]\ntype = \"transitland\"\nfeed = \"f-x\"\n", names: []string{"bus"},
			want: []transit.Credit{{Text: "Data from bus, through Transitland.", URL: tl, Label: "Transitland terms"}},
		},
		"through Transitland, with a credit": {
			src: "[providers.bus]\ntype = \"transitland\"\nfeed = \"f-x\"\ncredit = \"Data from X, through Transitland.\"\n", names: []string{"bus"},
			want: []transit.Credit{{Text: "Data from X, through Transitland.", URL: tl, Label: "Transitland terms"}},
		},
		"generated departures": {src: demoBoards, names: []string{"demo"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			provs := map[string]transit.Provider{}
			if tt.p != nil {
				provs["bus"] = tt.p
			}
			got := creditApp().Credits(decode(t, tt.src), provs, tt.names)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("credits (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSystemCredit(t *testing.T) {
	sys := directory.System{ID: "mdb-1", Agency: "Town Transit", Source: directory.SourceMobilityDB}
	b := directory.Block{Type: "gtfsrt", Options: map[string]any{"static_url": "https://example.org/g.zip"}, License: "CC0-1.0"}
	want := []transit.Credit{{Text: "Data from Town Transit, licensed CC0-1.0.", URL: "https://spdx.org/licenses/CC0-1.0.html", Label: "License"}}
	if diff := cmp.Diff(want, creditApp().SystemCredits(sys, b)); diff != "" {
		t.Errorf("credits (-want +got):\n%s", diff)
	}
}

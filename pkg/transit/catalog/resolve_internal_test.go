package catalog

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestResolveWithoutSystemOrType(t *testing.T) {
	mbta, ok := Get("mbta")
	if !ok {
		t.Fatal("mbta is not in the catalog")
	}
	tests := map[string]struct {
		name     string
		settings map[string]any
		typ      string
		opts     Options
	}{
		"feed addresses":            {"carris", map[string]any{"static_url": "u"}, "gtfsrt", Options{"static_url": "u"}},
		"realtime addresses":        {"carris", map[string]any{"realtime_urls": []any{"u"}}, "gtfsrt", Options{"realtime_urls": []any{"u"}}},
		"named after a system":      {"mbta", map[string]any{}, mbta.Provider, mbta.Merge(nil)},
		"a system, with a setting":  {"mbta", map[string]any{"timetable": false}, mbta.Provider, mbta.Merge(map[string]any{"timetable": false})},
		"named after a type":        {"demo", map[string]any{}, "demo", Options{}},
		"a type written out":        {"mbta", map[string]any{"type": "tfl", "app_key": "k"}, "tfl", Options{"app_key": "k"}},
		"addresses beside a system": {"x", map[string]any{"system": "mbta", "static_url": "u"}, mbta.Provider, mbta.Merge(map[string]any{"static_url": "u"})},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			typ, opts, err := Resolve(tt.name, tt.settings)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.opts, opts); typ != tt.typ || diff != "" {
				t.Errorf("type %q, want %q; options (-want +got):\n%s", typ, tt.typ, diff)
			}
		})
	}
}

package app

import "testing"

func TestViaOf(t *testing.T) {
	for name, tt := range map[string]struct {
		block    string
		settings map[string]any
		want     Via
	}{
		"verified, GTFS":        {"mbta", nil, ViaFeeds},
		"verified, own API":     {"metro-lisboa", nil, ViaService},
		"section of a verified": {"metro", map[string]any{"system": "metro-lisboa"}, ViaService},
		"schedule":              {"carris", map[string]any{"static_url": "https://example.org/g.zip"}, ViaSchedule},
		"no feeds":              {"carris", map[string]any{"static_url": "https://example.org/g.zip", "realtime_urls": []any{}}, ViaSchedule},
		"feeds in a file":       {"bus", map[string]any{"realtime_urls": []any{"https://example.org/rt"}}, ViaFeeds},
		"feeds of a directory":  {"", map[string]any{"type": "gtfsrt", "realtime_urls": []string{"https://example.org/rt"}}, ViaFeeds},
		"Transitland":           {"ferry", map[string]any{"type": "transitland"}, ViaTransitland},
		"demo":                  {"demo", nil, ViaDemo},
	} {
		if got := ViaOf(tt.block, tt.settings); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

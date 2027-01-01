package app

import "github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"

// Via is how a system's departures and stops are obtained.
type Via string

// The ways to obtain them.
const (
	// ViaSchedule is a GTFS schedule without live times.
	ViaSchedule Via = "schedule"
	// ViaFeeds is GTFS with live feeds.
	ViaFeeds Via = "feeds"
	// ViaService is an agency's own API.
	ViaService Via = "service"
	// ViaTransitland counts requests against a monthly limit.
	ViaTransitland Via = "transitland"
	// ViaDemo is made up.
	ViaDemo Via = "demo"
)

// ViaOf tells how the [providers] section called name, or the verified system
// called that, is read. It makes no request.
func ViaOf(name string, settings map[string]any) Via {
	id, typ := catalog.Identify(name, settings)
	urls := settings["realtime_urls"]
	if sys, ok := catalog.Get(id); ok {
		typ, urls = sys.Provider, sys.Merge(settings)["realtime_urls"]
	}
	switch typ {
	case "transitland":
		return ViaTransitland
	case "demo":
		return ViaDemo
	case "gtfsrt":
		switch list := urls.(type) {
		case []any:
			if len(list) > 0 {
				return ViaFeeds
			}
		case []string:
			if len(list) > 0 {
				return ViaFeeds
			}
		}
		return ViaSchedule
	}
	return ViaService
}

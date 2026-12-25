package upstream

import "time"

// Zone loads the IANA time zone a source names. ok is false for an unknown
// name, and for the two that time.LoadLocation reads as something else: ""
// as UTC and "Local" as this machine's zone.
func Zone(name string) (loc *time.Location, ok bool) {
	if name == "" || name == "Local" {
		return nil, false
	}
	loc, err := time.LoadLocation(name)
	return loc, err == nil
}

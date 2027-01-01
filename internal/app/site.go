package app

import (
	"fmt"
	"slices"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// SiteKeys finds in from only the variables that the verified systems read, for
// a program whose boards are written by others. unset are those that a system
// needs and from lacks.
func SiteKeys(systems []string, from config.Lookup) (keys config.Lookup, unset []string, err error) {
	var read []string
	find := func(name string) (string, bool) {
		if !slices.Contains(read, name) {
			return "", false
		}
		v, ok := from(name)
		return v, ok && v != ""
	}
	for _, id := range systems {
		sys, ok := catalog.Get(id)
		if !ok {
			return nil, nil, fmt.Errorf("%q is not a verified system", id)
		}
		for _, option := range sys.EnvOptions() {
			name := sys.EnvName(option)
			read = append(read, name)
			if _, ok := find(name); !ok && slices.Contains(sys.RequiredOptions, option) && !slices.Contains(unset, name) {
				unset = append(unset, name)
			}
		}
	}
	return find, unset, nil
}

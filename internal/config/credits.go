package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// SourceCredit is what a [providers] section says about whose data it reads.
type SourceCredit struct {
	// Credit is the sentence to show, or empty for one made from the data.
	Credit string
	// License is a web address or an SPDX identifier, or empty.
	License string
}

// Credit is what the section called block says about its data.
func (f *File) Credit(block string) SourceCredit { return f.credits[block] }

// takeCredits moves the settings about credits out of the sections, since
// providers reject settings that are not theirs.
func (f *File) takeCredits() error {
	var errs []error
	take := func(name, key string) string {
		v, ok := f.cfg.Providers[name][key]
		if !ok {
			return ""
		}
		delete(f.cfg.Providers[name], key)
		s, ok := v.(string)
		if !ok {
			errs = append(errs, fmt.Errorf("providers.%s: %s must be text", name, key))
		}
		return s
	}
	f.credits = map[string]SourceCredit{}
	for _, name := range slices.Sorted(maps.Keys(f.cfg.Providers)) {
		c := SourceCredit{Credit: take(name, "credit"), License: take(name, "license")}
		if c.License != "" && !catalog.ValidLicense(c.License) {
			errs = append(errs, fmt.Errorf("providers.%s: license must be a web address or an SPDX identifier, such as CC-BY-4.0", name))
			c.License = ""
		}
		if c != (SourceCredit{}) {
			f.credits[name] = c
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

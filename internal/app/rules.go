package app

import (
	"fmt"
	"slices"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// Rules limit which systems an App uses. The zero value allows all there are.
type Rules struct {
	// Only, unless nil, lists the verified systems that may be used. Systems
	// from a directory are then refused.
	Only []string
	// NoSections refuses the [providers] sections of a file, whose addresses
	// this computer would fetch.
	NoSections bool
}

// NotOfferedError is a system that the rules do not allow.
type NotOfferedError struct{ ID string }

func (e *NotOfferedError) Error() string {
	return fmt.Sprintf("the system %q is not offered here", e.ID)
}

// Offered lists the verified systems that may be used, in catalog order.
func (a *App) Offered() ([]catalog.System, error) {
	all, err := catalog.All()
	if err != nil || a.Rules.Only == nil {
		return all, err
	}
	return slices.DeleteFunc(slices.Clone(all), func(s catalog.System) bool { return !slices.Contains(a.Rules.Only, s.ID) }), nil
}

// allowed says why the system that file means by name may not be used, or nil.
func (a *App) allowed(file *config.File, name string) error {
	settings, written := file.Blocks()[name]
	if !written {
		return a.allowedSystem(name)
	}
	if a.Rules.NoSections {
		return &NotOfferedError{ID: name}
	}
	if id, _ := catalog.Identify(name, settings); id != "" && a.allowedSystem(id) != nil {
		return &NotOfferedError{ID: name}
	}
	return nil
}

// allowedSystem is allowed for the ID of a system.
func (a *App) allowedSystem(id string) error {
	if a.Rules.Only == nil || slices.Contains(a.Rules.Only, id) {
		return nil
	}
	if _, verified := catalog.Get(id); verified || directory.IsID(id) {
		return &NotOfferedError{ID: id}
	}
	return a.unknownSystem(id)
}

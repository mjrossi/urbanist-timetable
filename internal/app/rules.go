package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// Rules limit what an App does. The zero value allows all there is. A file that
// is not trusted needs every one: Only does not look at the addresses in its
// sections.
type Rules struct {
	// Only, unless nil, lists the verified systems that may be used. Systems
	// from a directory are then refused.
	Only []string
	// NoSections refuses the [providers] sections of a file, whose addresses
	// this computer would fetch.
	NoSections bool
	// NoClock refuses the settings of a clock.
	NoClock bool
}

// Allows refuses values that set what the rules leave out.
func (r Rules) Allows(values ...Values) error {
	for _, v := range values {
		for key := range v {
			if r.NoClock && strings.HasPrefix(key, "clock.") {
				return notHere("clock")
			}
		}
	}
	return nil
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

// Search finds systems that may be used, as Directory.Search does.
func (a *App) Search(ctx context.Context, words string) (directory.Results, error) {
	if a.Rules.Only == nil {
		return a.Dir.Search(ctx, words)
	}
	systems, err := a.Offered()
	if err != nil {
		return directory.Results{}, err
	}
	return directory.SearchCatalog(systems, words), nil
}

// Allowed says why the system that file means by name may not be used, or nil.
func (a *App) Allowed(file *config.File, name string) error {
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

// allowedSystem is Allowed for the ID of a system.
func (a *App) allowedSystem(id string) error {
	_, verified := catalog.Get(id)
	if a.Rules.Only == nil || verified && slices.Contains(a.Rules.Only, id) {
		return nil
	}
	if verified || directory.IsID(id) {
		return &NotOfferedError{ID: id}
	}
	return a.unknownSystem(id)
}

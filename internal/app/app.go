package app

import (
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/providers"
)

// App is what the operations share.
type App struct {
	// ConfigPath is the configuration file, for operations that change it.
	ConfigPath string
	// Dir finds systems.
	Dir *directory.Directory
	// Options configure every provider opened.
	Options []providers.Option
	Now     func() time.Time
}

// Opener opens providers with the App's options.
func (a *App) Opener() source.Opener {
	return source.Opener{Dir: a.Dir, Options: a.Options}
}

package app

import (
	"os"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/config"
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
	// Env finds the systems' keys. Nil reads the environment.
	Env config.Lookup
	// Rules limit which systems may be used.
	Rules Rules
	// Pool shares open systems among configurations and searches, for a program
	// that keeps running. Nil opens each anew.
	Pool *source.Pool

	hold *source.Hold
}

func (a *App) env() config.Lookup {
	if a.Env == nil {
		return os.LookupEnv
	}
	return a.Env
}

// Opener opens providers with the App's options.
func (a *App) Opener() source.Opener {
	return source.Opener{Dir: a.Dir, Options: a.Options, Env: a.env(), Hold: a.hold}
}

// Holding returns an App whose systems come from the Pool, and stay open there
// until release.
func (a *App) Holding() (held *App, release func()) {
	if a.Pool == nil {
		return a, func() {}
	}
	c := *a
	c.hold = a.Pool.Hold()
	return &c, c.hold.Close
}

package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/mjrossi/urbanist-timetable/internal/atomicfile"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// File is the configuration file as it was read before a change.
type File struct {
	*config.File
	Path string
	// Text is what the file holds, or the start of a new one.
	Text   string
	Exists bool
}

// ErrDanglingLink reports a configuration file that is a link to nothing, where
// no file can be created.
var ErrDanglingLink = errors.New("a link to a file that does not exist")

// ReadForChange reads the configuration file, which must be valid and in the
// format that changes are written in. One that does not exist is no error.
func (a *App) ReadForChange() (File, error) {
	f := File{Path: a.ConfigPath, Text: configedit.Header}
	b, err := os.ReadFile(f.Path)
	switch {
	case err == nil:
		f.Text, f.Exists = string(b), true
	case !errors.Is(err, fs.ErrNotExist):
		return File{}, err
	default:
		if _, err := os.Lstat(f.Path); err == nil {
			return File{}, fmt.Errorf("%s: %w", f.Path, ErrDanglingLink)
		}
	}
	file, err := config.Decode([]byte(f.Text))
	if err == nil && file.Old() {
		return File{}, fmt.Errorf("%s: %w", f.Path, configedit.ErrOldFormat)
	}
	if err := configedit.Check(f.Text); err != nil {
		return File{}, fmt.Errorf("fix %s first: %w", f.Path, err)
	}
	f.File = file
	return f, err
}

// Save writes text to the file, or creates it. If the file is no longer as f
// was read, it is left alone and the error wraps configedit.ErrChanged. Every
// error is a *NotSavedError.
func (f File) Save(text string) error {
	var err error
	if f.Exists {
		err = configedit.Replace(f.Path, f.Text, text)
	} else if err = configedit.Create(f.Path, text); errors.Is(err, fs.ErrExist) {
		err = configedit.ErrChanged
	}
	if err != nil {
		return &NotSavedError{Path: f.Path, Err: err}
	}
	return nil
}

// CanSave reports why the configuration file could not be written, as far as
// can be told without writing it.
func (a *App) CanSave() error {
	path := a.ConfigPath
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if abs, err := filepath.Abs(path); err == nil && atomicfile.Mounted(abs) {
		return atomicfile.ErrMounted
	}
	// Save makes the folders that are missing.
	dir := filepath.Dir(path)
	for {
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) || filepath.Dir(dir) == dir {
			return atomicfile.CanWrite(dir)
		}
		dir = filepath.Dir(dir)
	}
}

// NotSavedError reports a file that could not be written.
type NotSavedError struct {
	Path string
	Err  error
}

func (e *NotSavedError) Error() string { return "could not save " + e.Path + ": " + e.Err.Error() }
func (e *NotSavedError) Unwrap() error { return e.Err }

// StopCheck is what checking a new board's stops found. They could not be
// checked when OpenErr is set or Provider is nil.
type StopCheck struct {
	fetch.StopCheck
	// Provider is the board's system, or its schedule alone when Missing, its
	// variables that are not set, is not empty.
	Provider transit.Provider
	Missing  []string
	OpenErr  error
}

// CheckStops looks for the stops and lines of b, a board to add to file.
func (a *App) CheckStops(ctx context.Context, file *config.File, b configedit.Board) (StopCheck, error) {
	var c StopCheck
	c.Provider, c.Missing, c.OpenErr = a.OpenNew(ctx, file, b.System, b.Block)
	if c.OpenErr != nil || c.Provider == nil {
		return c, ctx.Err()
	}
	var err error
	c.StopCheck, err = fetch.CheckStops(ctx, c.Provider, a.Now(), config.DefaultWindow, b.Stops, b.Lines)
	return c, err
}

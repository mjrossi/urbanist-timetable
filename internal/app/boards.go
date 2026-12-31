// Package app is what a user interface does with systems, stops, boards and the
// configuration file. It returns results and errors, and leaves showing them
// to the caller.
package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// SchedulerBoard is what a runner needs for b, whose stops are read from provs,
// the providers by block name.
func SchedulerBoard(cfg *config.Config, b config.Board, provs map[string]transit.Provider) (scheduler.Board, error) {
	sb := scheduler.Board{
		Name:         b.Name,
		PollInterval: b.Clock.PollInterval.D(),
		Window:       b.Window.D(),
		MaxStale:     b.Clock.MaxStale.D(),
		PerRow:       b.PerRow,
		Active:       b.Active,
		Quiet:        cfg.Quiet,
		Location:     b.Location(),
	}
	source := func(provider, stop string, f transit.Filter) (scheduler.Source, error) {
		p, ok := provs[provider]
		if !ok {
			return scheduler.Source{}, fmt.Errorf("board %s: provider %q not built", b.Name, provider)
		}
		return scheduler.Source{Name: provider + ":" + stop, Provider: p, StopID: stop, Filter: f}, nil
	}
	for _, s := range b.Stops {
		src, err := source(s.System, s.ID, s.Filter())
		if err != nil {
			return scheduler.Board{}, err
		}
		if fb := s.Fallback; fb != nil {
			fsrc, err := source(fb.System, fb.ID, s.FallbackFilter())
			if err != nil {
				return scheduler.Board{}, err
			}
			src.Fallback = &fsrc
		}
		sb.Sources = append(sb.Sources, src)
	}
	return sb, nil
}

// SavedBoard is a board in the configuration, and what to fetch for it.
type SavedBoard struct {
	Config config.Board
	Fetch  fetch.Board
	// PerRow caps the departures in a row.
	PerRow int
}

// ScheduleOnly is a system that is read without its live times, because Vars
// are not set in the environment.
type ScheduleOnly struct {
	System string
	Vars   []string
}

// ErrNoBoards reports a configuration without boards.
var ErrNoBoards = errors.New("no saved boards")

// UnknownBoardError is a board that the configuration, whose boards are Names,
// lacks.
type UnknownBoardError struct {
	Name  string
	Names []string
}

func (e *UnknownBoardError) Error() string { return fmt.Sprintf("no board named %q", e.Name) }

// Saved is a configuration's boards with their providers open, for a program
// that keeps running.
type Saved struct {
	Boards []SavedBoard
	// Providers are by section name, shared by the boards that read them.
	Providers map[string]transit.Provider
	Notes     []ScheduleOnly
	// Broken says why a section could not be opened. Its provider always fails.
	Broken map[string]error
	opened map[string]opened
	// earlier is what worked before a section that does not work now, so that
	// undoing a mistake loads nothing again.
	earlier map[string]opened
}

// opened is a provider and the settings it was opened with.
type opened struct {
	provider transit.Provider
	settings map[string]any
	// limited is set for one that could not be opened, or lacks keys.
	limited bool
}

// OpenSaved opens every board of file. A source that cannot be opened fails
// only the boards that read it. Providers of prev whose settings are the same
// are used again, with what they have loaded.
func (a *App) OpenSaved(file *config.File, prev Saved) (Saved, error) {
	return a.open(file, nil, true, prev)
}

// Boards returns the boards of file called names, or every board when names is
// nil. It builds only the providers they use, and systems whose keys are not
// set stop no other. notes are set with an error too.
func (a *App) Boards(file *config.File, names []string) (boards []SavedBoard, notes []ScheduleOnly, err error) {
	s, err := a.open(file, names, false, Saved{})
	return s.Boards, s.Notes, err
}

// open opens the boards called names, or all of them when names is nil. With
// tolerant, a source that cannot be opened becomes one that always fails.
func (a *App) open(file *config.File, names []string, tolerant bool, prev Saved) (Saved, error) {
	cfg, missing, err := file.ConfigWithoutKeys(os.LookupEnv)
	if err != nil {
		return Saved{}, err
	}
	saved := cfg.Boards
	if names != nil {
		saved = nil
	}
	for _, name := range names {
		i := slices.IndexFunc(cfg.Boards, func(b config.Board) bool { return b.Name == name })
		if i < 0 {
			return Saved{}, &UnknownBoardError{Name: name, Names: file.BoardNames()}
		}
		saved = append(saved, cfg.Boards[i])
	}
	if len(saved) == 0 {
		return Saved{}, ErrNoBoards
	}
	blocks := blocksFor(cfg, saved)
	out := Saved{Broken: map[string]error{}, opened: map[string]opened{}, earlier: map[string]opened{}}
	for name, settings := range blocks {
		for _, o := range []opened{prev.opened[name], prev.earlier[name]} {
			if o.provider != nil && reflect.DeepEqual(o.settings, settings) {
				out.opened[name] = o
				break
			}
		}
	}
	toOpen := maps.Clone(blocks)
	maps.DeleteFunc(toOpen, func(name string, _ map[string]any) bool { return out.opened[name].provider != nil })
	provs, notes, err := a.openWithoutKeys(toOpen, missing, tolerant, out.Broken)
	out.Providers, out.Notes = provs, notes
	if err != nil {
		return out, err
	}
	for name, settings := range blocks {
		o, kept := out.opened[name]
		if kept {
			provs[name] = o.provider
			if err := prev.Broken[name]; o.limited && err != nil {
				out.Broken[name] = err
			}
			for _, n := range prev.Notes {
				if o.limited && n.System == name {
					out.Notes = append(out.Notes, n)
				}
			}
		} else {
			o = opened{provs[name], settings, out.Broken[name] != nil || len(missing[name]) > 0}
			out.opened[name] = o
		}
		if !o.limited {
			continue
		}
		if worked := prev.opened[name]; worked.provider != nil && !worked.limited {
			out.earlier[name] = worked
		} else if worked, ok := prev.earlier[name]; ok {
			out.earlier[name] = worked
		}
	}
	slices.SortFunc(out.Notes, func(a, b ScheduleOnly) int { return strings.Compare(a.System, b.System) })
	for _, b := range saved {
		sb, err := SchedulerBoard(cfg, b, provs)
		if err != nil {
			return out, err
		}
		out.Boards = append(out.Boards, savedBoard(b, sb))
	}
	return out, nil
}

// openWithoutKeys opens blocks. One whose keys are missing gives its schedule,
// or fails only the boards that read it. With tolerant, why one cannot be opened
// goes in failed.
func (a *App) openWithoutKeys(blocks map[string]map[string]any, missing map[string][]string, tolerant bool, failed map[string]error) (map[string]transit.Provider, []ScheduleOnly, error) {
	o := a.Opener()
	var notes []ScheduleOnly
	keyless := map[string]transit.Provider{}
	for _, name := range slices.Sorted(maps.Keys(blocks)) {
		vars := missing[name]
		if len(vars) == 0 {
			continue
		}
		p, hasSchedule, err := o.OpenWithoutKeys(name, blocks[name], vars)
		if err != nil && tolerant {
			failed[name] = err
			p, err = &broken{err}, nil
		}
		if err != nil {
			return nil, notes, err
		}
		if hasSchedule {
			notes = append(notes, ScheduleOnly{System: name, Vars: vars})
		}
		keyless[name] = p
		delete(blocks, name)
	}
	if tolerant {
		for name, settings := range blocks {
			one, err := o.OpenBlocks(map[string]map[string]any{name: settings})
			if err != nil {
				failed[name] = err
				one = map[string]transit.Provider{name: &broken{err}}
			}
			maps.Copy(keyless, one)
		}
		return keyless, notes, nil
	}
	provs, err := o.OpenBlocks(blocks)
	if err != nil {
		return nil, notes, err
	}
	maps.Copy(provs, keyless)
	return provs, notes, nil
}

// broken is a source that could not be opened.
type broken struct{ err error }

func (b *broken) Departures(context.Context, transit.Query) ([]transit.Departure, error) {
	return nil, b.err
}

func (b *broken) SearchStops(context.Context, string) ([]transit.Stop, error) { return nil, b.err }

// blocksFor is the provider blocks that boards read, so a query does not
// build the others.
func blocksFor(cfg *config.Config, boards []config.Board) map[string]map[string]any {
	used := map[string]map[string]any{}
	for _, b := range boards {
		for _, s := range b.Stops {
			used[s.System] = cfg.Providers[s.System]
			if fb := s.Fallback; fb != nil {
				used[fb.System] = cfg.Providers[fb.System]
			}
		}
	}
	return used
}

// savedBoard is what to fetch for b, built as sb.
func savedBoard(b config.Board, sb scheduler.Board) SavedBoard {
	fb := fetch.Board{Name: sb.Name, Stops: sb.Sources, Window: sb.Window, FallbackBlocks: map[string]string{}}
	for i, s := range b.Stops {
		fb.Sources = append(fb.Sources, s.System)
		if fallback := fb.Stops[i].Fallback; fallback != nil {
			fb.FallbackBlocks[fallback.Name] = s.Fallback.System
		}
	}
	return SavedBoard{Config: b, Fetch: fb, PerRow: sb.PerRow}
}

// StopsBoard is what to fetch for stops of source, which p reads, that are not
// saved as a board.
func StopsBoard(source string, p transit.Provider, stops []string, f transit.Filter, window time.Duration) fetch.Board {
	b := fetch.Board{Sources: []string{source}, Window: window}
	for _, stop := range stops {
		b.Stops = append(b.Stops, scheduler.Source{Name: source + ":" + stop, Provider: p, StopID: stop, Filter: f})
	}
	return b
}

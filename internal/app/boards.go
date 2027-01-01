// Package app is what a user interface does with systems, stops, boards and the
// configuration file. It returns results and errors, and leaves showing them
// to the caller.
package app

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// SchedulerBoard is what a runner needs for b, whose stops are read from provs,
// the providers by block name.
func SchedulerBoard(cfg *config.Config, b config.Board, provs map[string]transit.Provider) (scheduler.Board, error) {
	sb := scheduler.Board{
		Name:         b.Name,
		PollInterval: b.Clock.PollInterval.D(),
		Window:       b.Window.D(),
		MaxStale:     b.Clock.KeepOldFor.D(),
		PerRow:       b.PerRow,
		Active:       b.Active,
		Quiet:        cfg.Quiet,
		Location:     b.Location(),
	}
	sourceFor := func(provider, stop string, f transit.Filter) (scheduler.Source, error) {
		p, ok := provs[provider]
		if !ok {
			return scheduler.Source{}, fmt.Errorf("board %s: provider %q not built", b.Name, provider)
		}
		return scheduler.Source{Name: provider + ":" + stop, Provider: p, StopID: stop, Filter: f}, nil
	}
	for _, s := range b.Stops {
		src, err := sourceFor(s.System, s.ID, s.Filter())
		if err != nil {
			return scheduler.Board{}, err
		}
		if fb := s.Fallback; fb != nil {
			fsrc, err := sourceFor(fb.System, fb.ID, s.FallbackFilter())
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
	// missing are the variables of its keys that are not set. scheduleOnly is
	// set when it gives its schedule without them.
	missing      []string
	scheduleOnly bool
	// err is why it could not be opened. provider then always fails.
	err error
	// hold keeps it open in the App's Pool, and is nil without one.
	hold *source.Hold
}

// limited reports one that could not be opened, or lacks keys.
func (o opened) limited() bool { return o.err != nil || len(o.missing) > 0 }

// OpenSaved opens every board of file. A source that cannot be opened fails
// only the boards that read it. Providers of prev whose settings are the same
// are used again, with what they have loaded. Without an error the result takes
// prev's place, and only the result needs a Close.
func (a *App) OpenSaved(file *config.File, prev Saved) (Saved, error) {
	s, err := a.open(file, nil, true, prev)
	if err != nil {
		s.closeExcept(prev)
		return s, err
	}
	prev.closeExcept(s)
	return s, nil
}

// Close lets go of the systems that s holds open in the App's Pool. What still
// reads them can go on.
func (s Saved) Close() { s.closeExcept(Saved{}) }

func (s Saved) closeExcept(kept Saved) {
	// Not by provider: under another name, kept has its own hold on the same.
	keep := map[*source.Hold]bool{}
	for _, all := range []map[string]opened{kept.opened, kept.earlier} {
		for _, o := range all {
			keep[o.hold] = true
		}
	}
	for _, all := range []map[string]opened{s.opened, s.earlier} {
		for _, o := range all {
			if !keep[o.hold] {
				o.hold.Close()
			}
		}
	}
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
	cfg, missing, err := file.ConfigWithoutKeys(a.env())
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
	out := Saved{Providers: map[string]transit.Provider{}, Broken: map[string]error{}, opened: map[string]opened{}, earlier: map[string]opened{}}
	toOpen := blocksFor(cfg, saved)
	for _, name := range slices.Sorted(maps.Keys(toOpen)) {
		err := a.Allowed(file, name)
		if err == nil {
			continue
		}
		if !tolerant {
			return Saved{}, err
		}
		out.opened[name] = opened{provider: source.Failing(err), settings: toOpen[name], err: err}
		delete(toOpen, name)
	}
	for name, settings := range toOpen {
		for _, o := range []opened{prev.opened[name], prev.earlier[name]} {
			// Settings do not tell a section that was refused from a system that is
			// offered.
			var refused *NotOfferedError
			if o.provider != nil && !errors.As(o.err, &refused) && reflect.DeepEqual(o.settings, settings) {
				out.opened[name] = o
				delete(toOpen, name)
				break
			}
		}
	}
	err = a.openWithoutKeys(toOpen, missing, tolerant, out.opened)
	for _, name := range slices.Sorted(maps.Keys(out.opened)) {
		o := out.opened[name]
		out.Providers[name] = o.provider
		if o.err != nil {
			out.Broken[name] = o.err
		}
		if o.scheduleOnly {
			out.Notes = append(out.Notes, ScheduleOnly{System: name, Vars: o.missing})
		}
		if !o.limited() {
			continue
		}
		for _, e := range []opened{prev.opened[name], prev.earlier[name]} {
			if e.provider != nil && !e.limited() {
				out.earlier[name] = e
				break
			}
		}
	}
	if err != nil {
		return out, err
	}
	for _, b := range saved {
		sb, err := SchedulerBoard(cfg, b, out.Providers)
		if err != nil {
			return out, err
		}
		out.Boards = append(out.Boards, savedBoard(b, sb))
	}
	return out, nil
}

// OpenBoards opens the systems that cfg's boards read. missing lists the
// variables that sections lack, as from config.File.ConfigForClock: those give
// what works without them. An App with Rules refuses, since cfg does not tell
// which sections are the file's own.
func (a *App) OpenBoards(cfg *config.Config, missing map[string][]string) (map[string]transit.Provider, error) {
	if a.Rules.Only != nil || a.Rules.NoSections {
		return nil, errors.New("the systems of a clock cannot be limited")
	}
	all := map[string]opened{}
	if err := a.openWithoutKeys(blocksFor(cfg, cfg.Boards), missing, false, all); err != nil {
		return nil, err
	}
	out := make(map[string]transit.Provider, len(all))
	for name, o := range all {
		out[name] = o.provider
	}
	return out, nil
}

// openWithoutKeys opens blocks into out. One whose keys are missing gives its
// schedule, or fails only the boards that read it.
func (a *App) openWithoutKeys(blocks map[string]map[string]any, missing map[string][]string, tolerant bool, out map[string]opened) error {
	names := slices.SortedFunc(maps.Keys(blocks), func(x, y string) int {
		// Those without keys first, so that a mistake elsewhere does not keep
		// them from being told.
		return cmp.Or(cmp.Compare(min(len(missing[y]), 1), min(len(missing[x]), 1)), strings.Compare(x, y))
	})
	for _, name := range names {
		held := a
		if tolerant {
			// Only OpenSaved's result can be closed.
			held, _ = a.Holding()
		}
		o := opened{settings: blocks[name], missing: missing[name], hold: held.hold}
		if len(o.missing) > 0 {
			o.provider, o.scheduleOnly, o.err = held.Opener().OpenWithoutKeys(name, o.settings, o.missing)
		} else {
			var provs map[string]transit.Provider
			provs, o.err = held.Opener().OpenBlocks(map[string]map[string]any{name: o.settings})
			o.provider = provs[name]
		}
		if o.err != nil {
			if !tolerant {
				return o.err
			}
			o.provider = source.Failing(o.err)
		}
		out[name] = o
	}
	return nil
}

// blocksFor is the provider blocks that boards read, so a query does not
// build the others.
func blocksFor(cfg *config.Config, boards []config.Board) map[string]map[string]any {
	used := map[string]map[string]any{}
	for _, b := range boards {
		for _, name := range b.Systems() {
			used[name] = cfg.Providers[name]
		}
	}
	return used
}

// SameProviders reports whether b reads the same open providers in x and y.
func SameProviders(b config.Board, x, y map[string]transit.Provider) bool {
	for _, s := range b.Stops {
		if x[s.System] != y[s.System] {
			return false
		}
		if fb := s.Fallback; fb != nil && x[fb.System] != y[fb.System] {
			return false
		}
	}
	return true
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
	return SavedBoard{Config: b, Fetch: fb}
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

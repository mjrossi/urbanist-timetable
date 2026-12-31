// Package app is what a user interface does with systems, stops, boards and the
// configuration file. It returns results and errors, and leaves showing them
// to the caller.
package app

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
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

// Boards returns the boards of file called names, or every board when names is
// nil. It builds only the providers they use, and systems whose keys are not
// set stop no other. notes are set with an error too.
func (a *App) Boards(file *config.File, names []string) (boards []SavedBoard, notes []ScheduleOnly, err error) {
	cfg, missing, err := file.ConfigWithoutKeys(os.LookupEnv)
	if err != nil {
		return nil, nil, err
	}
	saved := cfg.Boards
	if names != nil {
		saved = nil
	}
	for _, name := range names {
		i := slices.IndexFunc(cfg.Boards, func(b config.Board) bool { return b.Name == name })
		if i < 0 {
			return nil, nil, &UnknownBoardError{Name: name, Names: file.BoardNames()}
		}
		saved = append(saved, cfg.Boards[i])
	}
	if len(saved) == 0 {
		return nil, nil, ErrNoBoards
	}
	provs, notes, err := a.openWithoutKeys(blocksFor(cfg, saved), missing)
	if err != nil {
		return nil, notes, err
	}
	for _, b := range saved {
		sb, err := SchedulerBoard(cfg, b, provs)
		if err != nil {
			return nil, notes, err
		}
		boards = append(boards, savedBoard(b, sb))
	}
	return boards, notes, nil
}

// openWithoutKeys opens blocks. One whose keys are missing gives its schedule,
// or fails only the boards that read it.
func (a *App) openWithoutKeys(blocks map[string]map[string]any, missing map[string][]string) (map[string]transit.Provider, []ScheduleOnly, error) {
	o := a.Opener()
	var notes []ScheduleOnly
	keyless := map[string]transit.Provider{}
	for _, name := range slices.Sorted(maps.Keys(blocks)) {
		vars := missing[name]
		if len(vars) == 0 {
			continue
		}
		p, hasSchedule, err := o.OpenWithoutKeys(name, blocks[name], vars)
		if err != nil {
			return nil, notes, err
		}
		if hasSchedule {
			notes = append(notes, ScheduleOnly{System: name, Vars: vars})
		}
		keyless[name] = p
		delete(blocks, name)
	}
	provs, err := o.OpenBlocks(blocks)
	if err != nil {
		return nil, notes, err
	}
	maps.Copy(provs, keyless)
	return provs, notes, nil
}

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

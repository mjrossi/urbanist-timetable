// Package app is what a user interface does with systems, stops, boards and the
// configuration file. It returns results and errors, and leaves showing them
// to the caller.
package app

import (
	"fmt"

	"github.com/mjrossi/urbanist-timetable/internal/config"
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

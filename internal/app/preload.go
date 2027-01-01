package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// Preload loads the stops and schedules of systems into the Pool, and keeps
// them there until ctx ends.
func (a *App) Preload(ctx context.Context, systems []string, log *slog.Logger) {
	held, release := a.Holding()
	defer release()
	began := time.Now()
	failed := map[string]bool{}
	// One at a time, since reading a schedule takes more memory than keeping it.
	for left := systems; len(left) > 0; {
		var again []string
		for _, id := range left {
			err := held.load(ctx, id)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				again = append(again, id)
				if !failed[id] {
					log.WarnContext(ctx, "a system could not be loaded, and is tried again", logs.System(id), logs.Err(err))
				}
				failed[id] = true
			case failed[id]:
				log.InfoContext(ctx, "the system is loaded now", logs.System(id))
			}
		}
		if left = again; len(left) == 0 {
			break
		}
		// The provider decides how soon its agency is asked again. Until then
		// it only repeats the error.
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
	log.InfoContext(ctx, "all systems are loaded", slog.Duration("took", time.Since(began).Round(time.Second)))
	<-ctx.Done()
}

func (a *App) load(ctx context.Context, system string) error {
	p, _, err := a.OpenNamed(ctx, &config.File{}, system)
	if err != nil {
		return err
	}
	stops, ok := p.(transit.StopSearcher)
	if !ok {
		return fmt.Errorf("%s has no stops to load", system)
	}
	// Any search loads the schedule.
	_, err = stops.SearchStops(ctx, "station")
	if partial := (*transit.PartialError)(nil); errors.As(err, &partial) {
		return nil
	}
	return err
}

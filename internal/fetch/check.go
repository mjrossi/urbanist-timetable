package fetch

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// StopCheck is what a provider says about the stops of a board not saved
// yet.
type StopCheck struct {
	// UnknownErr is set when the source does not know a stop, and Unknown is
	// the first such stop. The other fields are then empty.
	Unknown    string
	UnknownErr error
	// Unchecked are the failures that leave open whether a stop exists.
	Unchecked []error
	// AbsentLines are the lines asked for that no departure is on. It is
	// empty unless every stop answered in full.
	AbsentLines []string
	Departures  []transit.Departure
}

// CheckStops asks p for departures at stops, to tell whether they exist and
// lines leave from them. Its error is only ctx's.
func CheckStops(ctx context.Context, p transit.Provider, now time.Time, window time.Duration, stops []transit.Stop, lines []string) (StopCheck, error) {
	// Asked for together, stops share one read of a schedule.
	deps, errs := make([][]transit.Departure, len(stops)), make([]error, len(stops))
	var wg sync.WaitGroup
	for i, s := range stops {
		wg.Go(func() {
			deps[i], errs[i] = p.Departures(ctx, transit.Query{StopID: s.ID, Now: now, Window: window})
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return StopCheck{}, ctx.Err()
	}
	if i := slices.IndexFunc(errs, func(err error) bool { return errors.Is(err, transit.ErrUnknownStop) }); i >= 0 {
		return StopCheck{Unknown: stops[i].ID, UnknownErr: errs[i]}, nil
	}
	c := StopCheck{Departures: slices.Concat(deps...)}
	complete := true
	for i, err := range errs {
		if err != nil {
			complete = false
			// Departures show that the stop exists, even beside a problem.
			if len(deps[i]) == 0 {
				c.Unchecked = append(c.Unchecked, &ContextError{"could not check stop " + stops[i].ID, err})
			}
		}
	}
	if complete {
		c.AbsentLines = AbsentLines(lines, c.Departures)
	}
	return c, nil
}

// AbsentLines lists the lines that none of deps is on, or nothing when
// there are no departures to tell by.
func AbsentLines(lines []string, deps []transit.Departure) []string {
	if len(deps) == 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(lines), func(l string) bool {
		return len(transit.Filter{Lines: []string{l}, KeepCanceled: true}.Apply(time.Time{}, deps)) > 0
	})
}

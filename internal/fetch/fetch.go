// Package fetch gets a board's departures once, for a terminal. The clock's
// polling, with its cache and backoff, is in package scheduler.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// Board is what to fetch.
type Board struct {
	// Name is the configured board, or empty for stops on the command line.
	Name string
	// Sources names the provider blocks, systems or types queried.
	Sources []string
	// FallbackBlocks names the provider block of each fallback, by the
	// fallback's Name.
	FallbackBlocks map[string]string
	Stops          []scheduler.Source
	Window         time.Duration
}

// Result is what a fetch found.
type Result struct {
	Board termout.Board
	// Err is set only when every stop failed.
	Err error
	// UnknownStops reports that Err is only stops the source does not know.
	UnknownStops bool
	// Warnings are problems that left something to show, in stop order.
	Warnings []error
	// Answered lists the stops that answered, themselves or by fallback.
	Answered []string
	// Hidden is how many departures the filters left out, when that left
	// none, and HiddenLines the lines they were on.
	Hidden      int
	HiddenLines []string
	// ByDirection reports that a filter asked for directions, and
	// HiddenDirections the ones it could have asked for, if any.
	ByDirection      bool
	HiddenDirections []Direction
	// HiddenHeadsigns are the destinations a headsign filter could have
	// asked for.
	HiddenHeadsigns []string
}

// Direction is a direction as its source names it, which can be a bare
// number, and where its departures go.
type Direction struct {
	Name      string
	Headsigns []string
}

// ContextError names what Err happened to, such as a board or a stop.
type ContextError struct {
	Context string
	Err     error
}

func (e *ContextError) Error() string { return e.Context + ": " + e.Err.Error() }
func (e *ContextError) Unwrap() error { return e.Err }

// All fetches every board at the same time.
func All(ctx context.Context, now time.Time, log *slog.Logger, boards []Board) []Result {
	results := make([]Result, len(boards))
	var wg sync.WaitGroup
	for i, b := range boards {
		wg.Go(func() { results[i] = b.fetch(ctx, now, log.With(slog.String("board", b.Name))) })
	}
	wg.Wait()
	return results
}

func (b Board) fetch(ctx context.Context, now time.Time, log *slog.Logger) Result {
	r := Result{Board: termout.Board{Name: b.Name, At: now, Window: b.Window}}
	sources := slices.Clone(b.Sources)
	var (
		failed   []error
		unknown  int
		hidden   int
		narrowed bool
		seen     []transit.Departure
	)
	results := make([]stopResult, len(b.Stops))
	// shown is the source that answered for each stop, for the title; a
	// stop that failed keeps only its ID.
	shown := make([]scheduler.Source, len(b.Stops))
	var wg sync.WaitGroup
	for i, s := range b.Stops {
		wg.Go(func() { results[i] = b.fetchStop(ctx, now, log, s) })
	}
	wg.Wait()
	for i, s := range b.Stops {
		deps, err := results[i].deps, results[i].err
		shown[i] = scheduler.Source{StopID: s.StopID}
		if perr := results[i].primaryErr; perr != nil {
			used := results[i].used
			r.Warnings = append(r.Warnings, &ContextError{fmt.Sprintf("stop %s (showing %s)", s.StopID, used.Name), perr})
			r.Board.Fallbacks = append(r.Board.Fallbacks, used.Name)
			r.Board.Problems = append(r.Board.Problems, perr)
			if block, ok := b.FallbackBlocks[used.Name]; ok {
				sources = append(sources, block)
			}
			s = used
		}
		var partial *transit.PartialError
		switch {
		case errors.As(err, &partial):
			r.Board.Partial = true
			r.Board.Problems = append(r.Board.Problems, err)
			r.Warnings = append(r.Warnings, &ContextError{"stop " + s.StopID, err})
		case err != nil:
			if errors.Is(err, transit.ErrUnknownStop) {
				unknown++
			}
			failed = append(failed, &ContextError{"stop " + s.StopID, err})
			continue
		}
		shown[i] = s
		r.Answered = append(r.Answered, b.Stops[i].StopID)
		kept := s.Filter.Apply(now, deps)
		hidden += len(deps) - len(kept)
		narrowed = narrowed || s.Filter.Narrows()
		seen = append(seen, deps...)
		r.Board.Departures = append(r.Board.Departures, kept...)
	}
	r.Board.Source = strings.Join(unique(sources), ", ")
	if len(failed) == len(b.Stops) {
		r.Err = errors.Join(failed...)
		r.UnknownStops = unknown == len(b.Stops)
		return r
	}
	if len(failed) > 0 {
		r.Board.Partial = true
		r.Board.Problems = append(r.Board.Problems, failed...)
		r.Warnings = append(r.Warnings, failed...)
	}
	r.Board.Title = title(ctx, now, b.Name, shown)
	if len(r.Board.Departures) == 0 {
		r.Board.Next = next(ctx, now, log, shown)
		if narrowed && hidden > 0 {
			r.Hidden, r.HiddenLines = hidden, termout.LineNames(seen)
			r.ByDirection = slices.ContainsFunc(shown, func(s scheduler.Source) bool { return len(s.Filter.Directions) > 0 })
			r.HiddenDirections, r.HiddenHeadsigns = alternatives(now, shown, results)
		}
	}
	times := []time.Time{now}
	if !r.Board.Next.IsZero() {
		times = append(times, r.Board.Next)
	}
	for _, d := range r.Board.Departures {
		times = append(times, d.Time())
	}
	loc, ok := timezone(ctx, times, shown)
	r.Board.At = now.In(loc)
	r.Board.ShowZone = !ok || !sameClock(loc, now.Location(), times)
	return r
}

// alternatives lists what the direction and headsign filters of stops could
// have asked for, among the departures their other filters keep.
func alternatives(now time.Time, stops []scheduler.Source, results []stopResult) (directions []Direction, headsigns []string) {
	going := map[string][]string{}
	for i, s := range stops {
		if f := s.Filter; len(f.Directions) > 0 {
			f.Directions = nil
			for _, d := range f.Apply(now, results[i].deps) {
				if d.Direction != "" {
					going[d.Direction] = append(going[d.Direction], d.Headsign)
				}
			}
		}
		if f := s.Filter; len(f.Headsigns) > 0 {
			f.Headsigns = nil
			for _, d := range f.Apply(now, results[i].deps) {
				headsigns = append(headsigns, d.Headsign)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(going)) {
		directions = append(directions, Direction{Name: name, Headsigns: named(going[name])})
	}
	return directions, named(headsigns)
}

// named is ss without repeats or empty strings, in order.
func named(ss []string) []string {
	slices.Sort(ss)
	return slices.DeleteFunc(slices.Compact(ss), func(s string) bool { return s == "" })
}

// next returns the soonest departure past the window at the stops that
// answered, or zero if none is known. A failed look-ahead only loses the
// hint, so it is logged, not shown.
func next(ctx context.Context, now time.Time, log *slog.Logger, stops []scheduler.Source) time.Time {
	found := make([]time.Time, len(stops))
	var wg sync.WaitGroup
	for i, s := range stops {
		if s.Provider == nil {
			continue
		}
		wg.Go(func() {
			d, ok, err := transit.Next(ctx, s.Provider, s.StopID, now, s.Filter)
			log.DebugContext(ctx, "looked ahead", slog.String("stop", s.Name), slog.Bool("found", ok), slog.Any("err", err))
			if ok {
				found[i] = d.Time()
			}
		})
	}
	wg.Wait()
	var next time.Time
	for _, t := range found {
		if !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	return next
}

// stopResult is what one stop answered.
type stopResult struct {
	deps []transit.Departure
	err  error
	// used is the fallback when it stood in for the stop, otherwise the
	// stop itself.
	used scheduler.Source
	// primaryErr is the stop's own failure when its fallback stood in.
	primaryErr error
}

// fetchStop fetches s, and its fallback when s fails outright. A partial
// result from s is kept: it is still the stop's own data.
func (b Board) fetchStop(ctx context.Context, now time.Time, log *slog.Logger, s scheduler.Source) stopResult {
	deps, err := b.fetchSource(ctx, now, log, s, "fetched stop")
	var partial *transit.PartialError
	if err == nil || errors.As(err, &partial) || s.Fallback == nil || ctx.Err() != nil {
		return stopResult{deps: deps, err: err, used: s}
	}
	fb := *s.Fallback
	fdeps, ferr := b.fetchSource(ctx, now, log, fb, "fetched fallback")
	if ferr != nil && !errors.As(ferr, &partial) {
		return stopResult{deps: deps, err: errors.Join(err, fmt.Errorf("fallback %s: %w", fb.Name, ferr)), used: s}
	}
	return stopResult{deps: fdeps, err: ferr, used: fb, primaryErr: err}
}

func (b Board) fetchSource(ctx context.Context, now time.Time, log *slog.Logger, s scheduler.Source, msg string) ([]transit.Departure, error) {
	start := time.Now()
	deps, err := s.Provider.Departures(ctx, transit.Query{StopID: s.StopID, Now: now, Window: b.Window})
	log.DebugContext(ctx, msg, slog.String("stop", s.Name),
		slog.Int("departures", len(deps)), slog.Duration("took", time.Since(start).Round(time.Millisecond)), slog.Any("err", err))
	return deps, err
}

// title names a board's stops where the provider already holds names, and
// gives IDs otherwise; a name is not worth a search or a metered request.
// A configured board's name comes first.
func title(ctx context.Context, now time.Time, board string, stops []scheduler.Source) string {
	names := make([]string, len(stops))
	for i, s := range stops {
		names[i] = s.StopID
		if namer, ok := s.Provider.(transit.StopNamer); ok {
			if n, ok := namer.StopName(ctx, s.StopID, now); ok {
				names[i] = n
			}
		}
	}
	t := strings.Join(slices.Compact(names), " / ")
	if board != "" {
		t = board + ": " + t
	}
	return t
}

// timezone is the zone of the stops that answered. ok is false, with the
// reader's own zone, when one of theirs is unknown or their clocks differ at
// any of times, the first of which is now on the reader's clock.
func timezone(ctx context.Context, times []time.Time, stops []scheduler.Source) (loc *time.Location, ok bool) {
	now := times[0]
	for _, s := range stops {
		if s.Provider == nil {
			continue
		}
		zoner, ok := s.Provider.(transit.StopTimezoner)
		if !ok {
			return now.Location(), false
		}
		l, ok := zoner.StopTimezone(ctx, s.StopID, now)
		if !ok || loc != nil && !sameClock(l, loc, times) {
			return now.Location(), false
		}
		if loc == nil {
			loc = l
		}
	}
	if loc == nil {
		return now.Location(), false
	}
	return loc, true
}

// sameClock reports whether clocks in a and b agree at each of times.
func sameClock(a, b *time.Location, times []time.Time) bool {
	return !slices.ContainsFunc(times, func(t time.Time) bool {
		_, inA := t.In(a).Zone()
		_, inB := t.In(b).Zone()
		return inA != inB
	})
}

// unique drops repeats, keeping the first of each.
func unique(ss []string) []string {
	var out []string
	for _, s := range ss {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

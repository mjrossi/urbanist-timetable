package transit

import (
	"context"
	"errors"
	"time"
)

// Lookahead is how far ahead Next looks: far enough to reach the first
// departure after a night without service.
const Lookahead = 24 * time.Hour

// Next returns the first departure at stopID within Lookahead of now that
// passes f, for a display that has nothing to show in its own window. ok
// is false when none does. A partial result still answers, since a list
// that was cut off still begins with the first departure.
func Next(ctx context.Context, p Provider, stopID string, now time.Time, f Filter) (d Departure, ok bool, err error) {
	deps, err := p.Departures(ctx, Query{StopID: stopID, Now: now, Window: Lookahead})
	var partial *PartialError
	if err != nil && !errors.As(err, &partial) {
		return Departure{}, false, err
	}
	kept := f.Apply(now, deps)
	if len(kept) == 0 {
		return Departure{}, false, err
	}
	SortByTime(kept)
	return kept[0], true, nil
}

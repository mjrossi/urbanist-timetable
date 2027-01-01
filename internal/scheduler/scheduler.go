// Package scheduler polls providers for each board and hands the result to
// an Output, such as the clock.
package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// maxBackoff caps how long a failing source waits between attempts.
const maxBackoff = 10 * time.Minute

// lookAheadRetry is how long a stop waits to look ahead again after finding
// nothing, since a day without service rarely changes within minutes, and a
// look-ahead can cost a metered request.
const lookAheadRetry = 15 * time.Minute

// Output receives each board's snapshots.
type Output interface {
	// Publish shows a board's latest snapshot. It is called on every tick
	// that has usable data, so it also restores an output that lost state.
	Publish(ctx context.Context, snap Snapshot) error
	// Withdraw hides a board, outside its active hours or in quiet hours.
	Withdraw(ctx context.Context, board string) error
}

// Snapshot is one board's state after a tick.
type Snapshot struct {
	Board string
	// At is when the tick ran, in the board's location.
	At time.Time
	// PerRow caps departures per row in Rows; zero means no cap.
	PerRow  int
	Sources []SourceResult
}

// SourceResult is one stop's data and health in a snapshot.
type SourceResult struct {
	Name   string
	StopID string
	// FetchedAt is the last successful fetch, or zero if none.
	FetchedAt time.Time
	// Failing reports that the latest fetch failed, so Departures are as
	// old as FetchedAt.
	Failing bool
	// Partial is the problem the latest fetch reported alongside its
	// departures, or empty for a complete result.
	Partial string
	// Usable reports whether Departures are fresh enough to show: fetched,
	// and no older than the board's keep_old_for.
	Usable bool
	// Departures are the cached, unfiltered departures; nil when not
	// Usable.
	Departures []transit.Departure
	Filter     transit.Filter
	// Fallback reports that the stop had no usable data, so this result is
	// its fallback's: Name, StopID and the rest are the fallback's.
	Fallback bool
	// Next is the first departure past the board's window that passes
	// Filter, found when nothing in the window does; zero if unknown.
	Next time.Time
}

// Rows filters every usable source at now and groups the result into rows.
// Departures from a failing source lose their prediction: it is as old as
// the last good fetch, so it is no longer live, though it stays the best
// estimate of the time.
func (s Snapshot) Rows(now time.Time) []transit.Row {
	var deps []transit.Departure
	for _, src := range s.Sources {
		if !src.Usable {
			continue
		}
		// Filter at display time so cached departures that have left, or
		// are now within the walk time, drop out.
		kept := src.Filter.Apply(now, src.Departures)
		if src.Failing {
			for j, d := range kept {
				kept[j].Scheduled, kept[j].Predicted, kept[j].AsOf = d.Time(), nil, time.Time{}
			}
		}
		deps = append(deps, kept...)
	}
	return transit.Group(deps, 0, s.PerRow)
}

// Next returns the soonest departure after now that a usable source found
// past the window, for a board with no rows to show, in now's location.
func (s Snapshot) Next(now time.Time) (time.Time, bool) {
	var next time.Time
	for _, src := range s.Sources {
		if src.Usable && src.Next.After(now) && (next.IsZero() || src.Next.Before(next)) {
			next = src.Next
		}
	}
	return next.In(now.Location()), !next.IsZero()
}

// Source is one stop on a board.
type Source struct {
	Name     string // for logs, such as "demo:baixa-chiado"
	Provider transit.Provider
	StopID   string
	Filter   transit.Filter
	// Fallback stands in for the source while it has no usable data. Its
	// own Fallback is ignored.
	Fallback *Source
}

// Board is everything one runner needs.
type Board struct {
	Name         string
	Sources      []Source
	PollInterval time.Duration
	Window       time.Duration
	MaxStale     time.Duration
	PerRow       int
	// Active reports whether the board should be shown at t. Nil means
	// always.
	Active func(t time.Time) bool
	// Quiet reports whether every board is hidden at t, whatever Active
	// says. Nil means never.
	Quiet    func(t time.Time) bool
	Location *time.Location
}

type sourceState struct {
	deps      []transit.Departure
	fetchedAt time.Time
	failures  int
	// failed is the last failure reported, as partial is.
	failed      string
	nextAttempt time.Time
	// partial is the last partial-result problem reported, so a lasting
	// one is logged when it starts and ends rather than every poll.
	partial string
	// fallback is the state of the source's fallback, if it has one.
	fallback *sourceState
	// onFallback is set while the fallback stands in, so switching is
	// logged once each way.
	onFallback bool
	// next is the first departure past the window, from the last
	// look-ahead, and nextLook the earliest time to look again after
	// one found nothing.
	next, nextLook time.Time
}

// phase is a board's last logged state, so a lasting one is logged when it
// starts rather than every tick.
type phase int

const (
	phaseNone phase = iota
	phaseShown
	phaseNoData
	phasePublishFailed
	phaseInactive
	phaseQuiet
)

// Runner drives one board. Create it with NewRunner.
type Runner struct {
	board Board
	out   Output
	log   *slog.Logger
	now   func() time.Time

	state []sourceState
	shown bool
	phase phase
	// refused is what the output last refused, as logged, until it takes
	// something.
	refused string
}

// NewRunner returns a runner. now may be nil for the wall clock.
func NewRunner(b Board, out Output, log *slog.Logger, now func() time.Time) *Runner {
	if now == nil {
		now = time.Now
	}
	if b.Location == nil {
		b.Location = time.Local
	}
	return &Runner{
		board: b,
		out:   out,
		log:   log.With(logs.Board(b.Name)),
		now:   now,
		state: newStates(b.Sources),
	}
}

// Shown reports whether the output may be showing the board. Call it only while
// Run is not running.
func (r *Runner) Shown() bool { return r.shown }

// TakeOver has r answer for what old showed, so that it hides the board when
// that is due. Call it before Run, once old's has returned.
func (r *Runner) TakeOver(old *Runner) { r.shown = old.shown }

func newStates(srcs []Source) []sourceState {
	out := make([]sourceState, len(srcs))
	for i, src := range srcs {
		if src.Fallback != nil {
			out[i].fallback = &sourceState{}
		}
	}
	return out
}

// Run ticks every poll interval until ctx is done.
func (r *Runner) Run(ctx context.Context) error {
	t := time.NewTicker(r.board.PollInterval)
	defer t.Stop()
	for {
		r.Tick(ctx)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Tick runs one cycle: outside active hours and in quiet hours it withdraws
// the board; otherwise it refreshes due sources and publishes a snapshot.
// Errors are logged, not returned, because the next tick retries.
func (r *Runner) Tick(ctx context.Context) {
	now := r.now().In(r.board.Location)

	if p := r.hidden(now); p != phaseNone {
		r.hide(ctx, p)
		return
	}

	snap, ok := r.Snapshot(ctx, now)
	// A slow fetch, such as a first schedule download, can outlast the hours
	// it started in.
	if p := r.hidden(r.now().In(r.board.Location)); p != phaseNone && ctx.Err() == nil {
		r.hide(ctx, p)
		return
	}
	if !ok {
		// Every source failed with nothing fresh enough to reuse. Showing
		// "No departures" would be a lie, so nothing is published; on the
		// clock, the app's lifetime removes it.
		if r.phase != phaseNoData && ctx.Err() == nil {
			r.phase = phaseNoData
			r.log.WarnContext(ctx, "no usable data; board not updated")
		}
		return
	}
	// Set even if publishing fails, since the output may have applied it.
	r.shown = true
	if err := r.out.Publish(ctx, snap); err != nil {
		if ctx.Err() != nil {
			return
		}
		r.phase = phasePublishFailed
		r.noteRefusal(ctx, "the clock did not take the board", err)
		return
	}
	r.refused = ""
	first := r.phase != phaseShown
	r.phase = phaseShown
	if !first && !r.log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	rows := slog.Int("rows", len(snap.Rows(now)))
	if first {
		r.log.InfoContext(ctx, "board shown", rows)
	}
	r.log.DebugContext(ctx, "published", rows)
}

// hidden returns the phase that hides the board at now, or phaseNone.
func (r *Runner) hidden(now time.Time) phase {
	switch {
	case r.board.Quiet != nil && r.board.Quiet(now):
		return phaseQuiet
	case r.board.Active != nil && !r.board.Active(now):
		return phaseInactive
	}
	return phaseNone
}

// hide withdraws the board, once unless that fails.
func (r *Runner) hide(ctx context.Context, p phase) {
	reason := "quiet hours"
	if p == phaseInactive {
		reason = "outside active hours"
	}
	if r.shown {
		if err := r.out.Withdraw(ctx, r.board.Name); err != nil {
			if ctx.Err() == nil {
				r.noteRefusal(ctx, "the board could not be hidden", err, slog.String("reason", reason))
			}
			return
		}
		r.refused = ""
		r.shown = false
	}
	if r.phase != p {
		r.phase = p
		r.log.InfoContext(ctx, "board hidden", slog.String("reason", reason))
	}
}

// noteRefusal logs msg and why the output refused, unless that was logged last: a
// clock that is off refuses at every tick.
func (r *Runner) noteRefusal(ctx context.Context, msg string, err error, attrs ...any) {
	if what := msg + ": " + logs.Text(err); what != r.refused {
		r.refused = what
		r.log.WarnContext(ctx, msg, append(attrs, logs.Err(err))...)
	}
}

// Snapshot refreshes due sources and returns the board's state. ok is false
// when no source has usable data.
func (r *Runner) Snapshot(ctx context.Context, now time.Time) (snap Snapshot, ok bool) {
	snap = Snapshot{Board: r.board.Name, At: now, PerRow: r.board.PerRow}
	// Sources refresh together, so stops on one provider can share a
	// download or a pass over its schedule. Each touches only its own state.
	var wg sync.WaitGroup
	for i, src := range r.board.Sources {
		if st := &r.state[i]; !now.Before(st.nextAttempt) {
			wg.Go(func() { r.refresh(ctx, src, st, now) })
		}
	}
	wg.Wait()
	// Fallbacks refresh only for stops whose own data is unusable, after
	// their primary has had its chance this tick.
	for i, src := range r.board.Sources {
		st := &r.state[i]
		if fb := st.fallback; fb != nil && !r.usable(st, now) && !now.Before(fb.nextAttempt) {
			wg.Go(func() { r.refresh(ctx, *src.Fallback, fb, now) })
		}
	}
	wg.Wait()
	r.lookAheads(ctx, now)
	for i, src := range r.board.Sources {
		st := &r.state[i]
		used, ust, fallback := r.standing(i, now)
		res := r.result(used, ust, now)
		res.Fallback = fallback
		r.noteFallback(ctx, src, st, fallback, r.usable(st, now))
		ok = ok || res.Usable
		snap.Sources = append(snap.Sources, res)
	}
	return snap, ok
}

// standing returns the source whose data shows for stop i, and its state:
// the fallback when only it is usable, otherwise the stop itself.
func (r *Runner) standing(i int, now time.Time) (src Source, st *sourceState, fallback bool) {
	src, st = r.board.Sources[i], &r.state[i]
	if fb := st.fallback; fb != nil && !r.usable(st, now) && r.usable(fb, now) {
		return *src.Fallback, fb, true
	}
	return src, st, false
}

// lookAheads finds the next departure for stops with nothing in the
// window, but only while the whole board is empty: a board with rows never
// shows it, and each look-ahead is a request.
func (r *Runner) lookAheads(ctx context.Context, now time.Time) {
	type stop struct {
		src Source
		st  *sourceState
	}
	var empty []stop
	boardEmpty := true
	for i := range r.board.Sources {
		src, st, _ := r.standing(i, now)
		if !r.usable(st, now) {
			continue
		}
		if r.settle(src, st, now) {
			empty = append(empty, stop{src, st})
		} else {
			boardEmpty = false
		}
	}
	if !boardEmpty {
		return
	}
	var wg sync.WaitGroup
	for _, s := range empty {
		if !s.st.next.After(now) && !now.Before(s.st.nextLook) {
			wg.Go(func() { r.lookAhead(ctx, s.src, s.st, now) })
		}
	}
	wg.Wait()
}

// settle reports whether st has nothing left in the window. It forgets the
// last look-ahead once the window has departures again, or once a fetch
// has covered the departure it found without returning it, so a trip
// canceled since does not linger.
func (r *Runner) settle(src Source, st *sourceState, now time.Time) (empty bool) {
	if len(src.Filter.Apply(now, st.deps)) > 0 {
		st.next, st.nextLook = time.Time{}, time.Time{}
		return false
	}
	if st.next.After(now) && r.covered(st, st.next) {
		st.next = time.Time{}
	}
	return true
}

// covered reports whether st's last fetch reached t.
func (r *Runner) covered(st *sourceState, t time.Time) bool {
	return !t.After(st.fetchedAt.Add(r.board.Window))
}

func (r *Runner) lookAhead(ctx context.Context, src Source, st *sourceState, now time.Time) {
	d, ok, err := transit.Next(ctx, src.Provider, src.StopID, now, src.Filter)
	// A departure the board's own, more current fetch reached and did not
	// return is not trusted: looking again at once would find it again.
	if ok && !r.covered(st, d.Time()) {
		st.next = d.Time()
		return
	}
	st.next, st.nextLook = time.Time{}, now.Add(lookAheadRetry)
	if err != nil && ctx.Err() == nil {
		r.log.DebugContext(ctx, "could not look ahead", logs.Stop(src.Name), logs.Err(err))
	}
}

func (r *Runner) usable(st *sourceState, now time.Time) bool {
	return !st.fetchedAt.IsZero() && now.Sub(st.fetchedAt) <= r.board.MaxStale
}

func (r *Runner) result(src Source, st *sourceState, now time.Time) SourceResult {
	res := SourceResult{
		Name:      src.Name,
		StopID:    src.StopID,
		FetchedAt: st.fetchedAt,
		Failing:   st.failures > 0,
		Partial:   st.partial,
		Usable:    r.usable(st, now),
		Filter:    src.Filter,
	}
	if res.Usable {
		res.Departures = st.deps
		if st.next.After(now) {
			res.Next = st.next
		}
	}
	return res
}

// noteFallback logs when a source's fallback starts or stops standing in.
// A fallback that goes stale while the primary is still down is not
// logged as ended: the board's "no usable data" warning covers it.
func (r *Runner) noteFallback(ctx context.Context, src Source, st *sourceState, on, primaryUsable bool) {
	if on == st.onFallback || ctx.Err() != nil {
		return
	}
	st.onFallback = on
	attrs := []any{logs.Stop(src.Name), slog.String("fallback", src.Fallback.Name)}
	switch {
	case on:
		r.log.InfoContext(ctx, "using fallback", attrs...)
	case primaryUsable:
		r.log.InfoContext(ctx, "fallback ended", attrs...)
	}
}

func (r *Runner) refresh(ctx context.Context, src Source, st *sourceState, now time.Time) {
	began := time.Now()
	deps, err := src.Provider.Departures(ctx, transit.Query{
		StopID: src.StopID,
		Now:    now,
		Window: r.board.Window,
	})
	var partial *transit.PartialError
	if errors.As(err, &partial) {
		r.notePartial(ctx, src, st, partial.Err)
		err = nil
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		st.failures++
		wait := min(r.board.PollInterval<<min(st.failures, 6), maxBackoff)
		st.nextAttempt = now.Add(wait)
		level := slog.LevelWarn
		if text := logs.Text(err); text == st.failed {
			level = slog.LevelDebug
		} else {
			st.failed = text
		}
		r.log.Log(ctx, level, "departures not fetched",
			logs.Stop(src.Name),
			slog.Int("failures", st.failures),
			slog.Duration("retry_in", wait),
			logs.Err(err))
		return
	}
	if partial == nil {
		r.notePartial(ctx, src, st, nil)
	}
	if st.failures > 0 {
		r.log.InfoContext(ctx, "departures fetched again", logs.Stop(src.Name))
	}
	r.log.DebugContext(ctx, "fetched departures",
		logs.Stop(src.Name),
		slog.Int("departures", len(deps)),
		slog.Duration("took", time.Since(began)))
	st.deps, st.fetchedAt, st.failures, st.failed, st.nextAttempt = deps, now, 0, "", time.Time{}
}

// notePartial logs when a source's partial-result problem appears,
// changes or clears; problem is nil for a complete result.
func (r *Runner) notePartial(ctx context.Context, src Source, st *sourceState, problem error) {
	msg := logs.Text(problem)
	if msg == st.partial {
		return
	}
	if problem == nil {
		r.log.InfoContext(ctx, "departures complete again", logs.Stop(src.Name))
	} else {
		r.log.WarnContext(ctx, "departures incomplete", logs.Stop(src.Name), logs.Err(problem))
	}
	st.partial = msg
}

// RunAll runs every runner until ctx is done.
func RunAll(ctx context.Context, runners []*Runner) error {
	var wg sync.WaitGroup
	for _, r := range runners {
		wg.Go(func() { _ = r.Run(ctx) })
	}
	wg.Wait()
	return ctx.Err()
}

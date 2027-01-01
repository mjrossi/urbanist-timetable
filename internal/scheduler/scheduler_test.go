package scheduler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

var start = time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)

type fakeProvider struct {
	err error
	// partial, if set, comes back as a *transit.PartialError with the
	// departures.
	partial error
	// live gives every departure a prediction.
	live bool
	// empty returns no departures and no error.
	empty bool
	// line is the departures' line ID; empty means "azul".
	line  string
	calls int
	// later, if set, is a departure that far after start, which only a
	// look-ahead past the board's window reaches. lookAheadErr fails
	// look-aheads, and lookAheads counts them.
	later        time.Duration
	lookAheadErr error
	lookAheads   int
	// during, if set, runs while a fetch is in progress.
	during func()
}

func (p *fakeProvider) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	p.calls++
	if p.during != nil {
		p.during()
	}
	if p.err != nil {
		return nil, p.err
	}
	if q.Window == transit.Lookahead {
		p.lookAheads++
		if p.lookAheadErr != nil {
			return nil, p.lookAheadErr
		}
		if at := start.Add(p.later); p.later > 0 && q.Contains(at) {
			line := transit.Line{ID: p.line}
			if line.ID == "" {
				line.ID = "azul"
			}
			return []transit.Departure{{Line: line, StopID: q.StopID, Scheduled: at, Status: transit.StatusScheduled}}, nil
		}
		return nil, nil
	}
	if p.empty {
		return nil, nil
	}
	var err error
	if p.partial != nil {
		err = &transit.PartialError{Err: p.partial}
	}
	id := p.line
	if id == "" {
		id = "azul"
	}
	line := transit.Line{ID: id, ShortName: id, Mode: transit.ModeMetro}
	var out []transit.Departure
	for _, m := range []int{2, 6, 10} {
		d := transit.Departure{
			Line: line, Headsign: "Santa Apolónia", StopID: q.StopID,
			Scheduled: start.Add(time.Duration(m) * time.Minute), Status: transit.StatusScheduled,
		}
		if p.live {
			late := d.Scheduled.Add(time.Minute)
			d.Predicted, d.AsOf = &late, q.Now
		}
		out = append(out, d)
	}
	return out, err
}

type fakeOutput struct {
	pushes      []scheduler.Snapshot
	withdrawals int
	err         error
}

func (o *fakeOutput) Publish(_ context.Context, snap scheduler.Snapshot) error {
	if o.err != nil {
		return o.err
	}
	o.pushes = append(o.pushes, snap)
	return nil
}

func (o *fakeOutput) Withdraw(context.Context, string) error {
	o.withdrawals++
	return o.err
}

type harness struct {
	now    time.Time
	prov   *fakeProvider
	out    *fakeOutput
	runner *scheduler.Runner
	logs   *logRecorder
	quiet  bool
}

// logRecorder keeps the messages of records at info and above in msgs, with
// their reason if they have one, and the rest in debug.
type logRecorder struct {
	msgs  []string
	debug []string
}

func (l *logRecorder) Enabled(context.Context, slog.Level) bool { return true }

func (l *logRecorder) Handle(_ context.Context, r slog.Record) error {
	msg := r.Message
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "reason" {
			msg += ": " + a.Value.String()
		}
		return true
	})
	if r.Level < slog.LevelInfo {
		l.debug = append(l.debug, msg)
	} else {
		l.msgs = append(l.msgs, msg)
	}
	return nil
}

func (l *logRecorder) WithAttrs([]slog.Attr) slog.Handler { return l }

func (l *logRecorder) WithGroup(string) slog.Handler { return l }

func newHarness(active func(time.Time) bool) *harness {
	h := &harness{now: start, prov: &fakeProvider{}, out: &fakeOutput{}, logs: &logRecorder{}}
	b := scheduler.Board{
		Name:         "metro",
		Sources:      []scheduler.Source{{Name: "fake:s1", Provider: h.prov, StopID: "s1"}},
		PollInterval: time.Minute,
		Window:       time.Hour,
		MaxStale:     5 * time.Minute,
		PerRow:       3,
		Active:       active,
		Quiet:        func(time.Time) bool { return h.quiet },
		Location:     time.UTC,
	}
	h.runner = scheduler.NewRunner(b, h.out, slog.New(h.logs), func() time.Time { return h.now })
	return h
}

// minutes returns the minutes until each departure in a snapshot's first
// row, as the clock would show them.
func minutes(snap scheduler.Snapshot) []int {
	rows := snap.Rows(snap.At)
	if len(rows) == 0 {
		return nil
	}
	var out []int
	for _, d := range rows[0].Departures {
		out = append(out, d.MinutesUntil(snap.At))
	}
	return out
}

func TestPublishesSnapshot(t *testing.T) {
	h := newHarness(nil)
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 1 {
		t.Fatalf("pushes = %d, want 1", len(h.out.pushes))
	}
	snap := h.out.pushes[0]
	if snap.Board != "metro" || !snap.At.Equal(start) {
		t.Errorf("snapshot board %q at %s", snap.Board, snap.At)
	}
	if diff := cmp.Diff([]int{2, 6, 10}, minutes(snap)); diff != "" {
		t.Errorf("minutes (-want +got):\n%s", diff)
	}
}

func TestReusesLastGoodDataThenGivesUp(t *testing.T) {
	h := newHarness(nil)
	h.runner.Tick(t.Context())

	h.prov.err = errors.New("upstream down")
	h.now = start.Add(3 * time.Minute)
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 2 {
		t.Fatalf("pushes = %d, want 2 (cached data)", len(h.out.pushes))
	}
	// The 08:02 departure has left; minutes count from the new time.
	if diff := cmp.Diff([]int{3, 7}, minutes(h.out.pushes[1])); diff != "" {
		t.Errorf("minutes (-want +got):\n%s", diff)
	}

	// Past MaxStale, nothing is published.
	h.now = start.Add(6 * time.Minute)
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 2 {
		t.Fatalf("pushes = %d, want still 2 once data is stale", len(h.out.pushes))
	}
}

func TestFailingSourceIsDimmed(t *testing.T) {
	h := newHarness(nil)
	h.prov.live = true
	snap, _ := h.runner.Snapshot(t.Context(), h.now)
	if d := snap.Rows(h.now)[0].Departures[0]; !d.Realtime() {
		t.Fatalf("fresh departure %+v, want realtime", d)
	}

	h.prov.err = errors.New("upstream down")
	h.now = start.Add(time.Minute)
	snap, ok := h.runner.Snapshot(t.Context(), h.now)
	if !ok {
		t.Fatal("cached data not used")
	}
	src := snap.Sources[0]
	if !src.Failing || !src.Usable || !src.FetchedAt.Equal(start) {
		t.Errorf("source = failing %v usable %v fetched %s, want failing, usable, fetched at start",
			src.Failing, src.Usable, src.FetchedAt)
	}
	dimmed := snap.Rows(h.now)[0].Departures[0]
	if dimmed.Realtime() || !dimmed.AsOf.IsZero() {
		t.Errorf("dimmed departure %+v, want schedule-only", dimmed)
	}
	// The prediction stays the best estimate of the time.
	if want := start.Add(3 * time.Minute); !dimmed.Time().Equal(want) {
		t.Errorf("time = %s, want %s", dimmed.Time(), want)
	}

	h.prov.err = nil
	h.now = start.Add(3 * time.Minute)
	snap, _ = h.runner.Snapshot(t.Context(), h.now)
	if snap.Sources[0].Failing || !snap.Rows(h.now)[0].Departures[0].Realtime() {
		t.Error("source not live again after recovery")
	}
}

func TestBacksOffFailingSource(t *testing.T) {
	h := newHarness(nil)
	h.prov.err = errors.New("upstream down")
	h.runner.Tick(t.Context()) // fails, retry in 2m
	h.now = start.Add(time.Minute)
	h.runner.Tick(t.Context()) // skipped
	if h.prov.calls != 1 {
		t.Fatalf("calls = %d, want 1 during backoff", h.prov.calls)
	}
	h.now = start.Add(2 * time.Minute)
	h.runner.Tick(t.Context()) // retried, fails, retry in 4m
	h.now = start.Add(5 * time.Minute)
	h.runner.Tick(t.Context()) // skipped
	if h.prov.calls != 2 {
		t.Fatalf("calls = %d, want 2", h.prov.calls)
	}
	h.prov.err = nil
	h.now = start.Add(6 * time.Minute)
	h.runner.Tick(t.Context())
	if h.prov.calls != 3 || len(h.out.pushes) != 1 {
		t.Fatalf("calls = %d pushes = %d, want 3 and 1 after recovery", h.prov.calls, len(h.out.pushes))
	}
}

func TestRemovesAppOutsideActiveHours(t *testing.T) {
	active := true
	h := newHarness(func(time.Time) bool { return active })
	h.runner.Tick(t.Context())
	active = false
	h.runner.Tick(t.Context())
	h.runner.Tick(t.Context())
	if h.out.withdrawals != 1 {
		t.Errorf("withdrawals = %d, want 1", h.out.withdrawals)
	}
	if h.prov.calls != 1 {
		t.Errorf("calls = %d, want no fetching outside active hours", h.prov.calls)
	}
}

func TestPushFailureIsRetriedNextTick(t *testing.T) {
	h := newHarness(nil)
	h.out.err = errors.New("output offline")
	h.runner.Tick(t.Context())
	h.out.err = nil
	h.now = start.Add(time.Minute)
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 1 {
		t.Errorf("pushes = %d, want 1", len(h.out.pushes))
	}
}

func TestPartialResultsArePushedAndLoggedOnChange(t *testing.T) {
	h := newHarness(nil)
	h.prov.partial = errors.New("one feed down")
	for i := range 3 {
		h.now = start.Add(time.Duration(i) * time.Minute)
		h.runner.Tick(t.Context())
	}
	if len(h.out.pushes) != 3 {
		t.Errorf("pushes = %d, want every partial result pushed", len(h.out.pushes))
	}
	h.prov.partial = nil
	h.now = start.Add(3 * time.Minute)
	h.runner.Tick(t.Context())

	want := []string{"departures incomplete", "board shown", "departures complete again"}
	if !slices.Equal(h.logs.msgs, want) {
		t.Errorf("logs = %q, want %q", h.logs.msgs, want)
	}
}

func TestProblemsAreLoggedAsFields(t *testing.T) {
	prov := &fakeProvider{}
	b := scheduler.Board{
		Name:         "metro",
		Sources:      []scheduler.Source{{Name: "fake:s1", Provider: prov, StopID: "s1"}},
		PollInterval: time.Minute,
		Window:       time.Hour,
		MaxStale:     5 * time.Minute,
		Location:     time.UTC,
	}
	var out bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn}))
	refused := &transit.Problem{Status: 403, Title: "Forbidden", Instance: "https://feeds.example.org/rt", Hint: "check api_key"}
	for name, set := range map[string]func(){
		"partial": func() { prov.partial = fmt.Errorf("trips: %w", refused) },
		"failure": func() { prov.err = fmt.Errorf("trips: %w", refused) },
	} {
		t.Run(name, func(t *testing.T) {
			prov.partial, prov.err = nil, nil
			set()
			out.Reset()
			scheduler.NewRunner(b, &fakeOutput{}, log, func() time.Time { return start }).Tick(t.Context())
			var rec struct {
				Problems map[string]map[string]any `json:"problems"`
			}
			if err := json.Unmarshal(bytes.SplitN(out.Bytes(), []byte("\n"), 2)[0], &rec); err != nil {
				t.Fatalf("%v: %s", err, out.String())
			}
			want := map[string]map[string]any{"0": {"status": 403.0, "title": "Forbidden", "instance": "https://feeds.example.org/rt", "hint": "check api_key", "retryable": false}}
			if diff := cmp.Diff(want, rec.Problems); diff != "" {
				t.Errorf("problems (-want +got):\n%s\nlog: %s", diff, out.String())
			}
		})
	}
}

func TestLogsBoardStateOnChange(t *testing.T) {
	h := newHarness(nil)
	tick := func(after time.Duration) {
		h.now = start.Add(after)
		h.runner.Tick(t.Context())
	}
	tick(0)
	tick(time.Minute)

	h.prov.err = errors.New("upstream down")
	tick(2 * time.Minute)
	tick(20 * time.Minute) // past MaxStale
	tick(21 * time.Minute) // still backing off: not logged again
	h.prov.err = nil
	tick(40 * time.Minute)

	want := []string{
		"board shown",
		"departures not fetched",
		"no usable data; board not updated",
		"departures fetched again",
		"board shown",
	}
	if diff := cmp.Diff(want, h.logs.msgs); diff != "" {
		t.Errorf("logs (-want +got):\n%s", diff)
	}
}

func TestLogsPublishRecovery(t *testing.T) {
	h := newHarness(nil)
	h.runner.Tick(t.Context())
	h.out.err = errors.New("output offline")
	h.now = start.Add(time.Minute)
	h.runner.Tick(t.Context())
	h.now = start.Add(2 * time.Minute)
	h.runner.Tick(t.Context())
	h.out.err = errors.New("wrong password")
	h.now = start.Add(3 * time.Minute)
	h.runner.Tick(t.Context())
	h.out.err = nil
	h.now = start.Add(4 * time.Minute)
	h.runner.Tick(t.Context())

	want := []string{"board shown", "the clock did not take the board", "the clock did not take the board", "board shown"}
	if diff := cmp.Diff(want, h.logs.msgs); diff != "" {
		t.Errorf("logs (-want +got):\n%s", diff)
	}
}

func TestLogsStartOutsideActiveHours(t *testing.T) {
	h := newHarness(func(time.Time) bool { return false })
	h.runner.Tick(t.Context())
	h.runner.Tick(t.Context())
	if diff := cmp.Diff([]string{"board hidden: outside active hours"}, h.logs.msgs); diff != "" {
		t.Errorf("logs (-want +got):\n%s", diff)
	}
	if h.out.withdrawals != 0 {
		t.Errorf("withdrawals = %d, want 0 for a board never shown", h.out.withdrawals)
	}
}

func TestEveryPollIsLoggedAtDebug(t *testing.T) {
	h := newHarness(nil)
	h.runner.Tick(t.Context())
	h.now = start.Add(time.Minute)
	h.runner.Tick(t.Context())
	want := []string{"fetched departures", "published", "fetched departures", "published"}
	if diff := cmp.Diff(want, h.logs.debug); diff != "" {
		t.Errorf("debug logs (-want +got):\n%s", diff)
	}
}

func TestShutdownDuringFetchIsNotLoggedAsNoData(t *testing.T) {
	h := newHarness(nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.prov.err = context.Canceled
	h.runner.Tick(ctx)
	if len(h.logs.msgs) != 0 {
		t.Errorf("logs = %q, want none while stopping", h.logs.msgs)
	}
}

// Cached data is still usable after an interrupted fetch, so the tick goes on
// to publish with a context that is already done.
func TestShutdownDuringPublishIsNotLogged(t *testing.T) {
	h := newHarness(nil)
	h.runner.Tick(t.Context())
	h.logs.msgs = nil

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.prov.err = context.Canceled
	h.out.err = context.Canceled
	h.now = start.Add(time.Minute)
	h.runner.Tick(ctx)
	if len(h.logs.msgs) != 0 {
		t.Errorf("logs = %q, want none while stopping", h.logs.msgs)
	}
}

func TestShutdownDuringWithdrawIsNotLogged(t *testing.T) {
	active := true
	h := newHarness(func(time.Time) bool { return active })
	h.runner.Tick(t.Context())
	h.logs.msgs = nil

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	active = false
	h.out.err = context.Canceled
	h.runner.Tick(ctx)
	if h.out.withdrawals != 1 || len(h.logs.msgs) != 0 {
		t.Errorf("withdrawals = %d, logs = %q; want 1 and none", h.out.withdrawals, h.logs.msgs)
	}
}

func TestQuietHoursStopAllActivity(t *testing.T) {
	active := true
	h := newHarness(func(time.Time) bool { return active })
	h.runner.Tick(t.Context())
	h.quiet = true
	for i := range 5 {
		h.now = start.Add(time.Duration(i+1) * time.Minute)
		h.runner.Tick(t.Context())
	}
	if h.prov.calls != 1 || len(h.out.pushes) != 1 || h.out.withdrawals != 1 {
		t.Errorf("calls = %d, pushes = %d, withdrawals = %d; want 1 each", h.prov.calls, len(h.out.pushes), h.out.withdrawals)
	}
	// Already hidden, so nothing more is sent when active hours end too.
	h.quiet, active = false, false
	h.runner.Tick(t.Context())
	active = true
	h.runner.Tick(t.Context())
	if h.prov.calls != 2 || len(h.out.pushes) != 2 || h.out.withdrawals != 1 {
		t.Errorf("calls = %d, pushes = %d, withdrawals = %d; want 2, 2 and 1", h.prov.calls, len(h.out.pushes), h.out.withdrawals)
	}
	want := []string{
		"board shown",
		"board hidden: quiet hours",
		"board hidden: outside active hours",
		"board shown",
	}
	if diff := cmp.Diff(want, h.logs.msgs); diff != "" {
		t.Errorf("logs (-want +got):\n%s", diff)
	}
}

// A fetch can take minutes, so the window is checked again before publishing.
func TestWindowStartingDuringFetch(t *testing.T) {
	tests := map[string]struct {
		window func(h *harness, active *bool)
		reason string
	}{
		"quiet hours":          {func(h *harness, _ *bool) { h.quiet = true }, "quiet hours"},
		"outside active hours": {func(_ *harness, active *bool) { *active = false }, "outside active hours"},
	}
	for name, tt := range tests {
		for _, shown := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, shown %v", name, shown), func(t *testing.T) {
				active := true
				h := newHarness(func(time.Time) bool { return active })
				want := 0
				if shown {
					h.runner.Tick(t.Context())
					want = 1
				}
				h.prov.during = func() { tt.window(h, &active) }
				h.runner.Tick(t.Context())
				if len(h.out.pushes) != want || h.out.withdrawals != want {
					t.Errorf("pushes = %d, withdrawals = %d; want %d each", len(h.out.pushes), h.out.withdrawals, want)
				}
				if got, want := h.logs.msgs[len(h.logs.msgs)-1], "board hidden: "+tt.reason; got != want {
					t.Errorf("last log = %q, want %q", got, want)
				}
			})
		}
	}
}

// Closing the window is judged by the time after the fetch, in the board's
// own zone.
func TestWindowIsRecheckedWithTheCurrentTime(t *testing.T) {
	end := start.Add(5 * time.Minute)
	h := newHarness(func(t time.Time) bool { return t.Before(end) })
	h.prov.during = func() { h.now = end }
	h.runner.Tick(t.Context())
	if len(h.out.pushes) != 0 {
		t.Errorf("pushes = %d, want 0 after active hours ended during the fetch", len(h.out.pushes))
	}
}

// A push that reports an error may still have been applied.
func TestFailedPublishIsWithdrawn(t *testing.T) {
	h := newHarness(nil)
	h.out.err = errors.New("timeout")
	h.runner.Tick(t.Context())
	h.out.err = nil
	h.quiet = true
	h.runner.Tick(t.Context())
	h.runner.Tick(t.Context())
	if h.out.withdrawals != 1 {
		t.Errorf("withdrawals = %d, want 1", h.out.withdrawals)
	}
}

func TestStartInQuietHoursSendsNothing(t *testing.T) {
	h := newHarness(nil)
	h.quiet = true
	h.runner.Tick(t.Context())
	if h.prov.calls != 0 || len(h.out.pushes) != 0 || h.out.withdrawals != 0 {
		t.Errorf("calls = %d, pushes = %d, withdrawals = %d; want none", h.prov.calls, len(h.out.pushes), h.out.withdrawals)
	}
}

func TestFailedWithdrawIsRetried(t *testing.T) {
	h := newHarness(nil)
	h.runner.Tick(t.Context())
	h.quiet = true
	h.out.err = errors.New("output offline")
	h.runner.Tick(t.Context())
	h.runner.Tick(t.Context())
	h.out.err = nil
	h.runner.Tick(t.Context())
	h.runner.Tick(t.Context())
	want := []string{"board shown", "the board could not be hidden: quiet hours", "board hidden: quiet hours"}
	if diff := cmp.Diff(want, h.logs.msgs); diff != "" {
		t.Errorf("logs (-want +got):\n%s", diff)
	}
	if h.out.withdrawals != 3 {
		t.Errorf("withdrawals = %d, want 3", h.out.withdrawals)
	}
}

func TestTakeOver(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	at := func() time.Time { return start }
	board := scheduler.Board{Name: "metro", PollInterval: time.Minute, Window: time.Hour, MaxStale: time.Minute, Sources: []scheduler.Source{{Name: "a", Provider: &fakeProvider{}, StopID: "s1"}}}
	old := scheduler.NewRunner(board, &fakeOutput{}, log, at)
	if old.Shown() {
		t.Error("shown before it ran")
	}
	old.Tick(t.Context())
	if !old.Shown() {
		t.Error("not shown after a push")
	}
	board.Active = func(time.Time) bool { return false }
	for _, tookOver := range []bool{true, false} {
		out := &fakeOutput{}
		r := scheduler.NewRunner(board, out, log, at)
		if tookOver {
			r.TakeOver(old)
		}
		r.Tick(t.Context())
		if got := out.withdrawals == 1; got != tookOver {
			t.Errorf("took over = %t, withdrawals = %d", tookOver, out.withdrawals)
		}
	}
}

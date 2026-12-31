// Package clockout is the scheduler output that renders boards for an
// AWTRIX NG clock and pushes them as apps.
package clockout

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/scheduler"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
)

// Pusher sends apps to the clock. *awtrix.Client implements it.
type Pusher interface {
	PushApp(ctx context.Context, name string, app awtrix.App) error
	ExpireApp(ctx context.Context, name string) error
}

// Board is how one board appears on the clock.
type Board struct {
	Render render.Options
	// Lifetime is how long the clock keeps the app without a fresh push.
	Lifetime time.Duration
	// Duration is how long the app is shown per rotation; zero uses the
	// clock's setting.
	Duration time.Duration
}

// Output implements scheduler.Output for one clock. Each board is pushed as
// an app named after the board.
type Output struct {
	mu     sync.Mutex
	pusher Pusher
	boards map[string]Board
	// ends is when the app of each board's last push leaves the clock by
	// itself, or zero for never. A failed push counts, since the clock may
	// have applied it.
	ends map[string]time.Time
	// sent is whether the clock has taken a push, and failing whether it did
	// not take the last one.
	sent, failing bool
}

var _ scheduler.Output = (*Output)(nil)

// New returns an output for the given boards, keyed by board name. pusher
// may be nil when the output is used only to build apps.
func New(pusher Pusher, boards map[string]Board) *Output {
	return &Output{pusher: pusher, boards: boards, ends: map[string]time.Time{}}
}

// Set replaces the connection to the same clock, and the boards.
func (o *Output) Set(pusher Pusher, boards map[string]Board) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.pusher, o.boards = pusher, boards
}

func (o *Output) current() (Pusher, map[string]Board) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.pusher, o.boards
}

// App renders a snapshot into the payload pushed to the clock.
func (o *Output) App(snap scheduler.Snapshot) (awtrix.App, error) {
	_, boards := o.current()
	b, ok := boards[snap.Board]
	if !ok {
		return awtrix.App{}, fmt.Errorf("clock: no settings for board %q", snap.Board)
	}
	var layout *awtrix.Layout
	if rows := snap.Rows(snap.At); len(rows) > 0 {
		layout = render.TC002(rows, snap.At, b.Render)
	} else {
		next, _ := snap.Next(snap.At)
		layout = render.Empty(next, b.Render)
	}
	return awtrix.App{
		DurationMs:     int(b.Duration / time.Millisecond),
		LifetimeMs:     int(b.Lifetime / time.Millisecond),
		LifetimeExpiry: awtrix.ExpiryRemove,
		Layout:         layout,
	}, nil
}

// errNoPusher is returned by Publish and Withdraw on an output built
// without a pusher, which can only build apps.
var errNoPusher = errors.New("clock: output has no pusher")

// Publish implements scheduler.Output.
func (o *Output) Publish(ctx context.Context, snap scheduler.Snapshot) error {
	pusher, _ := o.current()
	if pusher == nil {
		return errNoPusher
	}
	app, err := o.App(snap)
	if err != nil {
		return err
	}
	err = pusher.PushApp(ctx, snap.Board, app)
	var end time.Time
	if app.LifetimeMs > 0 {
		end = time.Now().Add(time.Duration(app.LifetimeMs) * time.Millisecond)
	}
	o.mu.Lock()
	o.ends[snap.Board] = end
	if err == nil || ctx.Err() == nil {
		o.sent, o.failing = o.sent || err == nil, err != nil
	}
	o.mu.Unlock()
	return err
}

// Delivery reports whether the clock has taken a push, and whether it did not
// take the last one.
func (o *Output) Delivery() (sent, failing bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.sent, o.failing
}

// Withdraw implements scheduler.Output. Once the app's lifetime has passed it
// has left the clock by itself, so nothing is sent.
func (o *Output) Withdraw(ctx context.Context, board string) error {
	pusher, _ := o.current()
	if pusher == nil {
		return errNoPusher
	}
	if o.expired(board) {
		return nil
	}
	return pusher.ExpireApp(ctx, board)
}

func (o *Output) expired(board string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	end := o.ends[board]
	return !end.IsZero() && time.Now().After(end)
}

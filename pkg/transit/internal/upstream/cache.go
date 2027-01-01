// Package upstream holds what providers share for reading upstream APIs: a
// cache for loaded data, URL validation, and HTTP client and redirect handling.
package upstream

import (
	"context"
	"errors"
	"sync"
	"time"
)

// slack is how early a Get can come and still load again. Tickers are not
// exact, and without it a poll due just as the data expires but delivered a
// moment early would put the load off by a whole poll interval.
const slack = time.Second

// Policy sets when a Cache loads again. TTL and Retry end a second early, so
// that polls spaced exactly that far apart load every time.
type Policy struct {
	// TTL is how long a successful load stays fresh.
	TTL time.Duration
	// Retry is how long a failed load is reported before loading again.
	// Zero loads again on the next Get.
	Retry time.Duration
	// RetryOnlyWithData applies Retry only while earlier data is served:
	// with none, every Get loads again, leaving backoff to the caller.
	RetryOnlyWithData bool
	// Background refreshes stale data without waiting for it: callers get
	// the earlier data while the load runs. Callers still wait when there
	// is no earlier data. It requires Timeout, because a background load
	// outlives the caller that started it and nothing else stops it.
	Background bool
	// Timeout bounds each load; zero leaves it to the caller's context.
	Timeout time.Duration
}

// Cache holds one value loaded from upstream. It is safe for concurrent
// use, and concurrent callers share one load: boards sharing a provider
// poll it at the same moment.
//
// Times come from callers, never the wall clock, so providers stay
// reproducible. Callers read their time before reaching the cache, so one
// can arrive with a time slightly before another's load; such a time still
// counts as fresh. A time more than TTL before the last load counts as
// expired, so a clock stepped back cannot keep data fresh indefinitely.
type Cache[T any] struct {
	policy Policy
	load   func(context.Context, time.Time) (T, error)
	// expires, when set, ends a value's freshness before TTL does.
	expires func(val T, loadedAt time.Time) time.Time
	// onWait, when set by tests, runs as a caller starts waiting for a load.
	onWait func()

	mu       sync.Mutex
	val      T
	has      bool
	loadedAt time.Time
	// err is the latest failed load, cleared by a success.
	err      error
	failedAt time.Time
	inflight *call[T]
}

type call[T any] struct {
	done chan struct{}
	val  T
	err  error
	// discarded is set when the load ended because its caller's context did, so
	// its outcome says nothing about upstream and waiters load again.
	discarded bool
}

// NewCache returns an empty cache that fills itself with load. It panics if
// p sets Background without a Timeout.
func NewCache[T any](p Policy, load func(context.Context) (T, error)) *Cache[T] {
	return NewCacheAt(p, func(ctx context.Context, _ time.Time) (T, error) { return load(ctx) })
}

// NewCacheAt is NewCache for a load that needs the time of the Get that
// started it.
func NewCacheAt[T any](p Policy, load func(context.Context, time.Time) (T, error)) *Cache[T] {
	if p.Background && p.Timeout <= 0 {
		panic("upstream: Policy.Background requires a Timeout")
	}
	return &Cache[T]{policy: p, load: load}
}

// ExpireWith lets the value itself end its freshness before TTL: it stays
// fresh until expires returns, or for TTL if that is zero. Call it before
// the first Get.
func (c *Cache[T]) ExpireWith(expires func(val T, loadedAt time.Time) time.Time) *Cache[T] {
	c.expires = expires
	return c
}

// Get returns the latest successfully loaded value, the zero value if none,
// and the error of the latest load if it failed. A failure keeps the
// earlier value. If ctx is done while waiting for a load, Get returns
// ctx.Err().
func (c *Cache[T]) Get(ctx context.Context, now time.Time) (T, error) {
	c.mu.Lock()
	for {
		fresh := c.has && within(now, c.loadedAt, c.policy.TTL) && !c.expired(now)
		backingOff := c.err != nil && (c.has || !c.policy.RetryOnlyWithData) && within(now, c.failedAt, c.policy.Retry)
		if fresh || backingOff {
			val, err := c.val, c.err
			c.mu.Unlock()
			return val, err
		}
		cl := c.inflight
		if cl == nil {
			break
		}
		if c.policy.Background && c.has {
			val, err := c.val, c.err
			c.mu.Unlock()
			return val, err
		}
		c.mu.Unlock()
		if c.onWait != nil {
			c.onWait()
		}
		select {
		case <-cl.done:
		case <-ctx.Done():
			c.mu.Lock()
			val := c.val
			c.mu.Unlock()
			return val, ctx.Err()
		}
		if !cl.discarded {
			return cl.val, cl.err
		}
		c.mu.Lock()
	}
	cl := &call[T]{done: make(chan struct{})}
	c.inflight = cl
	if c.policy.Background && c.has {
		val, err := c.val, c.err
		c.mu.Unlock()
		// Detached so the refresh outlives the poll that started it.
		go c.run(context.WithoutCancel(ctx), now, cl)
		return val, err
	}
	c.mu.Unlock()
	c.run(ctx, now, cl)
	return cl.val, cl.err
}

// expired reports whether the value has ended its own freshness. Like TTL,
// it ends a second early.
func (c *Cache[T]) expired(now time.Time) bool {
	if c.expires == nil {
		return false
	}
	until := c.expires(c.val, c.loadedAt)
	return !until.IsZero() && !now.Before(until.Add(-slack))
}

// Wait blocks until the load in flight, if any, has finished.
func (c *Cache[T]) Wait() {
	c.mu.Lock()
	cl := c.inflight
	c.mu.Unlock()
	if cl != nil {
		<-cl.done
	}
}

func (c *Cache[T]) run(ctx context.Context, now time.Time, cl *call[T]) {
	caller := ctx
	if c.policy.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.policy.Timeout)
		defer cancel()
	}
	val, err := c.load(ctx, now)

	c.mu.Lock()
	defer c.mu.Unlock()
	var stale *StaleError
	switch {
	case err == nil:
		c.val, c.has, c.loadedAt, c.err = val, true, now, nil
	case errors.As(err, &stale):
		// loadedAt stays as it was, so the stale value never counts as fresh.
		if !c.has {
			c.val, c.has = val, true
		}
		c.err, c.failedAt = err, now
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded) && caller.Err() != nil:
		// The caller left, not upstream: nothing to back off from.
		cl.discarded = true
	default:
		c.err, c.failedAt = err, now
	}
	cl.val, cl.err = c.val, err
	c.inflight = nil
	close(cl.done)
}

// StaleError is returned by a load that could not refresh its data but
// returns an older copy with the error. The cache keeps that copy if it has
// nothing better, reports the error, and retries after Policy.Retry.
type StaleError struct {
	Err error
}

func (e *StaleError) Error() string { return e.Err.Error() }

func (e *StaleError) Unwrap() error { return e.Err }

func within(now, since time.Time, d time.Duration) bool {
	age := now.Sub(since)
	return age > -d && age < d-slack
}

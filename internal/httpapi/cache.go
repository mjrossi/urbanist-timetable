package httpapi

import (
	"context"
	"sync"
	"time"
)

// loadTimeout bounds work that goes on after its reader left. It is longer than
// the 10 minutes a provider allows a schedule download, since cutting one short
// would fail it for the clock too.
const loadTimeout = 12 * time.Minute

// call is work that several requests wait for.
type call[T any] struct {
	done chan struct{}
	// The fields below are set once done is closed.
	v   T
	err error
	// when is wall time: the monotonic clock stops while a computer sleeps.
	when time.Time

	// before is the answer that this one replaces. The memo's mu guards it.
	before *call[T]
}

// start runs load apart from ctx's cancellation, and then finished.
func start[T any](ctx context.Context, load func(context.Context) (T, error), finished func(*call[T])) *call[T] {
	c := &call[T]{done: make(chan struct{})}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loadTimeout)
		defer cancel()
		c.v, c.err = load(ctx)
		c.when = time.Now().Round(0)
		finished(c)
		close(c.done)
	}()
	return c
}

func (c *call[T]) wait(ctx context.Context) (T, error) {
	select {
	case <-c.done:
		return c.v, c.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

func (c *call[T]) finished() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// memo keeps answers for ttl, so that more open pages cost upstream servers
// little more than one does. Errors are not kept.
type memo[T any] struct {
	ttl time.Duration
	// keep is how long an answer can stand in for a newer one that is slow to
	// come. Zero means not at all.
	keep time.Duration
	// limit caps the answers kept.
	limit int

	mu      sync.Mutex
	entries map[string]*call[T]
}

func newMemo[T any](ttl time.Duration, limit int) *memo[T] {
	return &memo[T]{ttl: ttl, limit: limit, entries: map[string]*call[T]{}}
}

func (m *memo[T]) get(ctx context.Context, key string, load func(context.Context) (T, error)) (T, error) {
	m.mu.Lock()
	c, ok := m.entries[key]
	if !ok || c.finished() && m.old(c) {
		before := c
		delete(m.entries, key)
		m.makeRoom()
		c = start(ctx, load, func(c *call[T]) {
			if c.err != nil {
				m.drop(key, c)
			}
		})
		if before != nil {
			before.before = nil
			c.before = before
		}
		m.entries[key] = c
	}
	m.mu.Unlock()
	return c.wait(ctx)
}

// last returns the answer for key from before the one that is loading, unless
// it is too old to stand in for it.
func (m *memo[T]) last(key string) (v T, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.entries[key]
	if c == nil || c.before == nil || c.before.err != nil || olderThan(c.before, m.keep) {
		return v, false
	}
	return c.before.v, true
}

// old reports whether c, which has finished, is too old to use.
func (m *memo[T]) old(c *call[T]) bool { return olderThan(c, m.ttl) }

// olderThan is also true for an answer from the future, after the clock was
// set back.
func olderThan[T any](c *call[T], limit time.Duration) bool {
	age := time.Since(c.when)
	return age < 0 || age >= limit
}

// adopt takes over the answer for key from another memo, or the wait for it. Its
// load must not fail, since only the other would drop the error.
func (m *memo[T]) adopt(from *memo[T], key string) {
	from.mu.Lock()
	c := from.entries[key]
	from.mu.Unlock()
	if c == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[key] = c
}

// forget drops the answer for key.
func (m *memo[T]) forget(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.entries[key]; c != nil && c.finished() {
		delete(m.entries, key)
	}
}

func (m *memo[T]) drop(key string, c *call[T]) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[key] == c {
		delete(m.entries, key)
	}
}

// makeRoom drops answers that are of no more use, and the oldest when still full.
func (m *memo[T]) makeRoom() {
	var oldest string
	var when time.Time
	for k, c := range m.entries {
		switch {
		case !c.finished():
		case olderThan(c, max(m.ttl, m.keep)):
			delete(m.entries, k)
		case when.IsZero() || c.when.Before(when):
			oldest, when = k, c.when
		}
	}
	if len(m.entries) >= m.limit && !when.IsZero() {
		delete(m.entries, oldest)
	}
}

const (
	// maxSystems and idleTime bound the systems kept open for searches, since
	// each can hold a schedule in memory.
	maxSystems = 4
	idleTime   = 15 * time.Minute
)

// pool keeps the systems that searches opened.
type pool struct {
	mu      sync.Mutex
	systems map[string]*pooled
}

type pooled struct {
	call *call[*system]
	used time.Time
	idle *time.Timer

	// system is set once it is open. The pool's mu guards it and dropped.
	system  *system
	dropped bool
}

// drop lets go of the system, now or as soon as it is open.
func (e *pooled) drop() {
	if e.dropped {
		return
	}
	e.dropped = true
	e.idle.Stop()
	if e.system != nil {
		e.system.release()
	}
}

func newPool() *pool { return &pool{systems: map[string]*pooled{}} }

func (p *pool) get(ctx context.Context, id string, open func(ctx context.Context, id string) (*system, error)) (*system, error) {
	p.mu.Lock()
	e, ok := p.systems[id]
	if !ok {
		p.makeRoom()
		e = &pooled{}
		e.idle = time.AfterFunc(idleTime, func() { p.drop(id, e) })
		e.call = start(ctx, func(ctx context.Context) (*system, error) { return open(ctx, id) }, func(c *call[*system]) {
			if c.err != nil {
				p.drop(id, e)
				return
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			e.system = c.v
			if e.dropped {
				e.system.release()
			}
		})
		p.systems[id] = e
	}
	e.used = time.Now()
	e.idle.Reset(idleTime)
	p.mu.Unlock()
	return e.call.wait(ctx)
}

func (p *pool) drop(id string, e *pooled) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e.drop()
	if p.systems[id] == e {
		delete(p.systems, id)
	}
}

// makeRoom drops the system used least recently when the pool is full.
func (p *pool) makeRoom() {
	if len(p.systems) < maxSystems {
		return
	}
	var oldest string
	for id, e := range p.systems {
		if oldest == "" || e.used.Before(p.systems[oldest].used) {
			oldest = id
		}
	}
	p.systems[oldest].drop()
	delete(p.systems, oldest)
}

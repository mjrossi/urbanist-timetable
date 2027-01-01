package source

import (
	"sync"

	"github.com/pelletier/go-toml/v2"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// Pool keeps one provider for each system and its settings, for as long as
// something holds it. The zero value is ready. Every Opener that uses a Pool
// must have the same Options.
type Pool struct {
	mu sync.Mutex
	// entries are by type and settings. Those can hold secrets, so a key must
	// not reach an error or the log.
	entries map[string]*entry
}

type entry struct {
	provider transit.Provider
	holds    int
}

// Hold returns a new, empty hold on p.
func (p *Pool) Hold() *Hold { return &Hold{pool: p, keys: map[string]bool{}} }

// Hold keeps what was opened through it open, until Close.
type Hold struct {
	pool *Pool
	// keys are the entries it holds. The pool's mu guards them.
	keys map[string]bool
}

// Close lets go. Closing twice, or a nil Hold, does nothing.
func (h *Hold) Close() {
	if h == nil {
		return
	}
	h.pool.mu.Lock()
	defer h.pool.mu.Unlock()
	for k := range h.keys {
		e := h.pool.entries[k]
		if e.holds--; e.holds == 0 {
			delete(h.pool.entries, k)
		}
	}
	clear(h.keys)
}

// open returns the provider of typ with options, built by build unless the pool
// has it. Building makes no request, so others can wait for it.
func (h *Hold) open(typ string, options map[string]any, build func() (transit.Provider, error)) (transit.Provider, error) {
	// As catalog.Options.Decode reads them, so that equal keys open the same.
	b, err := toml.Marshal(options)
	if err != nil {
		// No provider takes such a value, and its own error says so better.
		return build()
	}
	key := typ + "\n" + string(b)
	h.pool.mu.Lock()
	defer h.pool.mu.Unlock()
	e := h.pool.entries[key]
	if e == nil {
		p, err := build()
		if err != nil {
			return nil, err
		}
		if h.pool.entries == nil {
			h.pool.entries = map[string]*entry{}
		}
		e = &entry{provider: p}
		h.pool.entries[key] = e
	}
	if !h.keys[key] {
		h.keys[key] = true
		e.holds++
	}
	return e.provider, nil
}

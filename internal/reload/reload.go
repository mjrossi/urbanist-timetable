// Package reload notices when a file changes.
package reload

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"sync"
	"time"
)

const defaultEvery = 5 * time.Second

// Watcher reads a file at intervals. Notifications of the operating system
// would be quicker, but they do not reach a container's mounts everywhere.
type Watcher struct {
	Path string
	// Every is the time between reads; zero means 5 seconds.
	Every time.Duration
	// Changed gets the file's contents, or why it cannot be read.
	// fs.ErrNotExist means it is gone.
	Changed func(b []byte, err error)

	// mu has calls of Changed take turns, each with what the file has then.
	mu       sync.Mutex
	reported version
	last     version
}

// Run calls Changed with what the file has now, then for each change, until
// ctx is done. A change counts once two reads in a row agree, since an editor
// may still be writing.
func (w *Watcher) Run(ctx context.Context) {
	w.mu.Lock()
	b, err := os.ReadFile(w.Path)
	w.report(b, err)
	w.mu.Unlock()

	every := w.Every
	if every == 0 {
		every = defaultEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		w.check()
	}
}

func (w *Watcher) check() {
	w.mu.Lock()
	defer w.mu.Unlock()
	b, err := os.ReadFile(w.Path)
	v := versionOf(b, err)
	if v == w.last && v != w.reported {
		w.report(b, err)
	}
	w.last = v
}

func (w *Watcher) report(b []byte, err error) {
	w.reported = versionOf(b, err)
	w.last = w.reported
	w.Changed(b, err)
}

// Look calls Changed at once if the file is not as last reported, for a caller
// that knows it to be whole.
func (w *Watcher) Look() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if b, err := os.ReadFile(w.Path); versionOf(b, err) != w.reported {
		w.report(b, err)
	}
}

// version tells contents apart, and only the kinds of failure.
type version struct {
	sum          [sha256.Size]byte
	gone, failed bool
}

func versionOf(b []byte, err error) version {
	if err != nil {
		return version{gone: errors.Is(err, fs.ErrNotExist), failed: true}
	}
	return version{sum: sha256.Sum256(b)}
}

// Package reload notices when a file changes.
package reload

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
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
}

// Run calls Changed with what the file has now, then for each change, until
// ctx is done. A change counts once two reads in a row agree, since an editor
// may still be writing.
func (w Watcher) Run(ctx context.Context) {
	b, err := os.ReadFile(w.Path)
	reported := versionOf(b, err)
	last := reported
	w.Changed(b, err)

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
		b, err := os.ReadFile(w.Path)
		v := versionOf(b, err)
		if v == last && v != reported {
			reported = v
			w.Changed(b, err)
		}
		last = v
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

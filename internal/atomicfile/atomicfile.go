// Package atomicfile replaces files in one step, so a reader or a crash
// never finds half of one.
package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Write puts b in the file at path through a flushed temporary file beside
// it and a rename. The directory must exist. A symbolic link at path is
// replaced, not followed.
func Write(path string, b []byte, perm fs.FileMode) error {
	return WriteIf(path, b, perm, func() error { return nil })
}

// CanWrite reports whether files in dir can be written as Write does.
func CanWrite(dir string) error {
	tmp, err := os.CreateTemp(dir, ".urbanist-timetable.*")
	if err != nil {
		return err
	}
	return errors.Join(tmp.Close(), os.Remove(tmp.Name()))
}

// WriteIf is Write, unless check fails: then path is left alone. check runs
// last, just before the rename, to leave another writer the least time to
// come between.
func WriteIf(path string, b []byte, perm fs.FileMode, check func() error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	err = os.Rename(tmp.Name(), path)
	if errors.Is(err, syscall.EBUSY) {
		return errors.Join(ErrMounted, err)
	}
	return err
}

// Package recent remembers the systems and stops that searches found, so
// shell completion can offer them without a request.
package recent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

const fileName = "recent.json"

// The caps keep the file small, and completion lists short enough to read.
const (
	maxSystems = 50
	maxStops   = 50
	maxSources = 20
)

// Entry is a system or stop ID and its name, which may be empty.
type Entry struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Recent is what the file holds, each list most recent first.
type Recent struct {
	SystemList []Entry `json:"systems,omitempty"`
	// Sources lists stop lists most recently used first, so the least
	// recently used one is dropped at the cap.
	Sources []SourceStops `json:"sources,omitempty"`
}

// SourceStops is the stops found for one source.
type SourceStops struct {
	Source string  `json:"source"`
	Stops  []Entry `json:"stops"`
}

// Load reads the file in dir. A missing or unreadable file, or an empty dir
// (the cache is off), gives nothing: what it holds is only a hint.
func Load(dir string) Recent {
	var r Recent
	if dir == "" {
		return r
	}
	b, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return Recent{}
	}
	return r
}

// Systems lists the remembered systems, most recent first.
func (r Recent) Systems() []Entry { return r.SystemList }

// Stops lists the stops remembered for source, most recent first.
func (r Recent) Stops(source string) []Entry {
	for _, s := range r.Sources {
		if s.Source == source {
			return s.Stops
		}
	}
	return nil
}

// AddSystems puts es at the front of the systems in dir's file. Two
// processes writing at once can lose one's additions, which a hint file
// can afford.
func AddSystems(dir string, es []Entry) error {
	if dir == "" || len(es) == 0 {
		return nil
	}
	r := Load(dir)
	r.SystemList = prepend(r.SystemList, es, maxSystems)
	return save(dir, r)
}

// AddStops puts es at the front of source's stops in dir's file, and
// source at the front of the sources.
func AddStops(dir, source string, es []Entry) error {
	if dir == "" || len(es) == 0 {
		return nil
	}
	r := Load(dir)
	stops := prepend(r.Stops(source), es, maxStops)
	r.Sources = slices.DeleteFunc(r.Sources, func(s SourceStops) bool { return s.Source == source })
	r.Sources = slices.Insert(r.Sources, 0, SourceStops{Source: source, Stops: stops})
	r.Sources = r.Sources[:min(len(r.Sources), maxSources)]
	return save(dir, r)
}

// prepend puts es before old, keeping the first of each ID, and a name
// from old where the new entry has none, then cuts the list to n.
func prepend(old, es []Entry, n int) []Entry {
	names := map[string]string{}
	for _, e := range old {
		names[e.ID] = e.Name
	}
	seen := map[string]bool{}
	var out []Entry
	for _, e := range slices.Concat(es, old) {
		if e.ID == "" || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		if e.Name == "" {
			e.Name = names[e.ID]
		}
		out = append(out, e)
	}
	return out[:min(len(out), n)]
}

// save writes r through a temporary file, so a reader never sees half of
// it.
func save(dir string, r Recent) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".recent-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(b)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, fileName))
}

// Clear deletes the file in dir, returning the bytes freed.
func Clear(dir string) (int64, error) {
	path := filepath.Join(dir, fileName)
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := os.Remove(path); err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

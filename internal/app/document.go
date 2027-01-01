package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

// The limits of CheckDocument. A long window makes a list of every departure in
// it, for each stop.
const (
	MaxBoards   = 20
	MaxStops    = 10
	MaxPerRow   = 20
	MaxAhead    = 24 * time.Hour
	MaxDocument = 64 << 10
)

// size is what the limits of a document count.
type size struct {
	bytes, boards, stops, perRow int
	window, walkTime             time.Duration
}

var limits = size{MaxDocument, MaxBoards, MaxStops, MaxPerRow, MaxAhead, MaxAhead}

// limitsFrom lets boards that were saved before a limit was lowered stay as
// large as they are in old, so that they can be changed one at a time.
func limitsFrom(old string) size {
	file, err := config.Decode([]byte(old))
	if err != nil {
		return limits
	}
	was := measure(file)
	return size{
		max(limits.bytes, len(old)), max(limits.boards, was.boards), max(limits.stops, was.stops), max(limits.perRow, was.perRow),
		max(limits.window, was.window), max(limits.walkTime, was.walkTime),
	}
}

// measure finds the largest of each in file, apart from its bytes.
func measure(file *config.File) size {
	var out size
	for _, b := range file.Boards() {
		out.boards++
		out.stops = max(out.stops, len(b.Stops))
		out.perRow = max(out.perRow, b.PerRow)
		out.window = max(out.window, b.Window.D())
		for _, s := range append([]config.Stop{b.Stop}, b.Stops...) {
			out.walkTime = max(out.walkTime, s.WalkTime.D())
		}
	}
	return out
}

// boardKeys are what a board may have. A stop in its list may too, but not a
// list of its own.
var boardKeys = []string{"name", "window", "per_row", "stops", "system", "stop", "lines", "destinations", "directions", "walk_time", "keep_canceled"}

var errUnreadable = &SettingError{"boards", "your boards cannot be read"}

// CheckDocument says why text, which someone not trusted may have written,
// cannot be their boards: it may hold boards and how to show them, and nothing
// that names an address, a variable or a clock. old is the text that it
// replaces, or empty. An error is a *SettingError.
func CheckDocument(text, old string) error {
	most := limitsFrom(old)
	if len(text) > most.bytes {
		return &SettingError{"boards", "your boards take too much space"}
	}
	// As written: what is read into a config.File does not show an empty section,
	// and is slow to find many unknown settings.
	var doc map[string]any
	if err := toml.Unmarshal([]byte(text), &doc); err != nil {
		return errUnreadable
	}
	seen := false
	for key, v := range doc {
		// Reading a file ignores case too.
		switch key = strings.ToLower(key); key {
		case "long_waits", "show_timezone":
		case "boards":
			if seen {
				return errUnreadable
			}
			seen = true
			if err := checkTables(v, "boards", most); err != nil {
				return err
			}
		default:
			return notHere(key)
		}
	}
	if strings.Contains(text, "${") || hasVariable(doc) {
		return &SettingError{"boards", "leave out ${"}
	}
	if configedit.Check(text) != nil {
		return errUnreadable
	}
	file, err := config.Decode([]byte(text))
	if err != nil {
		return errUnreadable
	}
	switch is := measure(file); {
	case is.window > most.window:
		return &SettingError{"window", "give 24h or less"}
	case is.perRow > most.perRow:
		return &SettingError{"per_row", fmt.Sprintf("give %d or less", MaxPerRow)}
	case is.walkTime > most.walkTime:
		return &SettingError{"walk_time", "give 24h or less"}
	}
	return nil
}

func notHere(key string) error {
	switch key {
	case "clock":
		return &SettingError{key, "there is no clock here"}
	case "fallback":
		return &SettingError{key, "a board here cannot have a fallback"}
	}
	return &SettingError{key, "this cannot be set here"}
}

// checkTables checks v, the list of boards or of a board's stops.
func checkTables(v any, what string, most size) error {
	list, ok := v.([]any)
	if !ok {
		return &SettingError{what, "give a list of " + what}
	}
	allowed, limit := most.boards, MaxBoards
	if what == "stops" {
		allowed, limit = most.stops, MaxStops
	}
	if len(list) > allowed {
		return &SettingError{what, fmt.Sprintf("there can be up to %d %s", limit, what)}
	}
	for _, e := range list {
		table, ok := e.(map[string]any)
		if !ok {
			return &SettingError{what, "give a list of " + what}
		}
		for key, v := range table {
			key = strings.ToLower(key)
			if !slices.Contains(boardKeys, key) || key == "stops" && what == "stops" {
				return notHere(key)
			}
			if key == "stops" {
				if err := checkTables(v, key, most); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func hasVariable(v any) bool {
	switch v := v.(type) {
	case string:
		return strings.Contains(v, "${")
	case []any:
		for _, e := range v {
			if hasVariable(e) {
				return true
			}
		}
	case map[string]any:
		for _, e := range v {
			if hasVariable(e) {
				return true
			}
		}
	}
	return false
}

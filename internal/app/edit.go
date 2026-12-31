package app

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/render"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// The changes here are for people who can open a page but may not be trusted
// with the file: see Locked.

// Values are new values by setting, as JSON has them. Nil takes a setting out.
type Values map[string]any

// BoardChange is what to change on the board called Name, all of it or
// nothing.
type BoardChange struct {
	Name string
	// NewName is empty to keep the name.
	NewName string
	// Values are the board's settings, and those of its stop unless it lists
	// several.
	Values Values
	// Stops are the settings of the stops of a board that lists them, by index.
	Stops map[int]Values
}

// NewBoard is a board to add. An empty Name is made from the stop's.
type NewBoard struct {
	System directory.System
	Block  directory.Block
	// Section names a [providers] section of the file to use instead.
	Section string
	Stop    transit.Stop
	Name    string
	Lines   []string
	Layout  string
	// OffClock keeps the board off the clock.
	OffClock bool
}

// Edited is a changed file, which is not saved yet.
type Edited struct {
	Text string
	// Board is the name of the board that was added or changed.
	Board string
	// Unused are the [providers] sections that the change leaves without a
	// board.
	Unused []string
}

// SettingError is a value that cannot be used. Key is the setting, such as
// per_row, or stops.1.lines for one of a listed stop. Reason tells of nothing
// in the file.
type SettingError struct{ Key, Reason string }

func (e *SettingError) Error() string { return e.Key + ": " + e.Reason }

// LockedError is a setting that cannot be changed here; see Locked.
type LockedError struct{ SettingError }

func (e *LockedError) Unwrap() error { return &e.SettingError }

// Locked says why a setting cannot be changed here, or returns "".
//
// Whoever can open the page can change the clock's address. If they could also
// have a login or a variable sent there, they could read any key by naming a
// clock of their own.
func Locked(file *config.File, s config.Setting) string {
	switch s.Key {
	case "clock.username", "clock.password":
		return "The clock's login can only be changed in the configuration file."
	case "clock.url":
		if s.Scope != config.ScopeFile {
			return ""
		}
		_, name := file.Value(-1, -1, "clock.username")
		_, password := file.Value(-1, -1, "clock.password")
		address, _ := file.Value(-1, -1, s.Key)
		switch {
		case name || password || strings.Contains(address, "@"):
			return "The clock has a login, so its address can only be changed in the configuration file. Otherwise a visitor could have the login sent somewhere else."
		case strings.Contains(address, "${"):
			return "The clock's address is read from a variable, so it can only be changed in the configuration file."
		}
	case "system", "stop":
		return "For another stop, add a new board and remove this one."
	}
	if strings.HasPrefix(s.Key, "fallback.") {
		return "A fallback can only be changed in the configuration file."
	}
	return ""
}

// ChangeBoard returns f with c made.
func ChangeBoard(f File, c BoardChange) (Edited, error) {
	board := slices.IndexFunc(f.Boards(), func(b config.Board) bool { return b.Name == c.Name })
	if c.Name == "" || board < 0 {
		return Edited{}, &UnknownBoardError{Name: c.Name, Names: f.BoardNames()}
	}
	out := Edited{Text: f.Text, Board: c.Name}
	changes, err := changesFor(f, board, -1, c.Values)
	if err != nil {
		return Edited{}, err
	}
	for _, stop := range slices.Sorted(maps.Keys(c.Stops)) {
		more, err := changesFor(f, board, stop, c.Stops[stop])
		if err != nil {
			return Edited{}, err
		}
		changes = append(changes, more...)
	}
	if out.Text, err = set(out.Text, changes); err != nil {
		return Edited{}, err
	}
	if c.NewName != "" && c.NewName != c.Name {
		if err := checkName(c.NewName, f.BoardNames()); err != nil {
			return Edited{}, err
		}
		if out.Text, err = configedit.Rename(out.Text, board, c.NewName); err != nil {
			return Edited{}, err
		}
		out.Board = c.NewName
	}
	return out, nil
}

// ChangeSettings returns f with new values for the settings of the whole file
// and the clock.
func ChangeSettings(f File, v Values) (Edited, error) {
	changes, err := changesFor(f, -1, -1, v)
	if err != nil {
		return Edited{}, err
	}
	text, err := set(f.Text, changes)
	return Edited{Text: text}, err
}

// AddBoard returns f with b at its end. It does not look for the stop.
func AddBoard(f File, b NewBoard) (Edited, error) {
	if _, ok := f.Blocks()[b.Section]; b.Section != "" && !ok {
		return Edited{}, &SettingError{"system", "the file no longer has this system"}
	}
	taken := f.BoardNames()
	name := b.Name
	if name == "" {
		name = configedit.BoardName(b.Stop.Name, taken)
	}
	if err := checkName(name, taken); err != nil {
		return Edited{}, err
	}
	lines := make([]any, len(b.Lines))
	for i, l := range b.Lines {
		lines[i] = l
	}
	if _, err := encode("lines", config.ScopeStop, lines); err != nil {
		return Edited{}, err
	}
	layout, err := encode("clock.layout", config.ScopeBoard, b.Layout)
	if err != nil {
		return Edited{}, err
	}
	board := configedit.Board{
		System: b.System, Block: b.Block, Section: b.Section, Name: name, Stops: []transit.Stop{b.Stop}, Lines: b.Lines, OffClock: b.OffClock,
	}
	if layout != "" && layout != tomlout.String(string(render.LayoutDeparture)) {
		board.Layout = render.Layout(b.Layout)
	}
	text, _, err := configedit.Append(f.Text, board)
	if err != nil {
		return Edited{}, err
	}
	return Edited{Text: text, Board: name}, nil
}

// RemoveBoard returns f without the board called name and, with sections,
// without the [providers] sections that only it used.
func RemoveBoard(f File, name string, sections bool) (Edited, error) {
	if name == "" || !slices.Contains(f.BoardNames(), name) {
		return Edited{}, &UnknownBoardError{Name: name, Names: f.BoardNames()}
	}
	text, unused, err := configedit.RemoveBoard(f.Text, name, sections)
	return Edited{Text: text, Board: name, Unused: unused}, err
}

func checkName(name string, taken []string) error {
	switch {
	case !awtrix.ValidAppName(name) || strings.ContainsAny(name, "\r\n"):
		return &SettingError{"name", "give 1 to 32 letters, digits, - or _"}
	case slices.Contains(taken, name):
		return &SettingError{"name", "another board has this name"}
	}
	return nil
}

func encode(key string, scope config.Scope, v any) (string, error) {
	all := config.Settings()
	i := slices.IndexFunc(all, func(s config.Setting) bool { return s.Key == key && s.Scope == scope })
	if i < 0 {
		return "", &SettingError{key, "there is no such setting here"}
	}
	value, err := all[i].Encode(v)
	if err == nil && value != "" {
		err = all[i].Check(value)
	}
	if err != nil {
		return "", &SettingError{key, err.Error()}
	}
	return value, nil
}

// changesFor checks v, the new settings of a place as config.File.Value takes
// it, each by itself.
func changesFor(f File, board, stop int, v Values) ([]configedit.Change, error) {
	if len(v) == 0 {
		return nil, nil
	}
	scopes := []config.Scope{config.ScopeFile}
	if board >= 0 {
		listed := len(f.Boards()[board].Stops)
		switch {
		case stop >= 0:
			scopes = []config.Scope{config.ScopeStop}
		case listed > 0:
			scopes = []config.Scope{config.ScopeBoard}
		default:
			scopes = []config.Scope{config.ScopeBoard, config.ScopeStop}
		}
		if stop >= listed {
			return nil, at(stop, &SettingError{slices.Min(slices.Collect(maps.Keys(v))), "the board has no such stop"})
		}
	}
	if err := configedit.CanSet(f.Text, board, stop); err != nil {
		return nil, err
	}
	settings := config.Settings()
	var out []configedit.Change
	for _, key := range slices.Sorted(maps.Keys(v)) {
		i := slices.IndexFunc(settings, func(s config.Setting) bool { return s.Key == key && slices.Contains(scopes, s.Scope) })
		if i < 0 {
			return nil, at(stop, &SettingError{key, "there is no such setting here"})
		}
		s := settings[i]
		if why := Locked(f.File, s); why != "" {
			return nil, &LockedError{*at(stop, &SettingError{key, why})}
		}
		if key == "clock.url" {
			if err := plainAddress(v[key]); err != nil {
				return nil, &SettingError{key, err.Error()}
			}
		}
		value, err := s.Encode(v[key])
		if err == nil && value != "" {
			err = s.Check(value)
		}
		if err != nil {
			return nil, at(stop, &SettingError{key, err.Error()})
		}
		out = append(out, configedit.Change{Board: board, Stop: stop, Key: key, Value: value})
	}
	return out, nil
}

// at has e name a setting of the stop with this index, or of none for -1.
func at(stop int, e *SettingError) *SettingError {
	if stop >= 0 {
		e.Key = fmt.Sprintf("stops.%d.%s", stop, e.Key)
	}
	return e
}

// plainAddress refuses a clock's address with anything in it but where the
// clock is.
func plainAddress(v any) error {
	address, _ := v.(string)
	if address = strings.TrimSpace(address); address == "" {
		return nil
	}
	errPlain := errors.New("give only the clock's address, such as http://192.0.2.7")
	if strings.ContainsAny(address, "$@?#") {
		return errPlain
	}
	if _, err := awtrix.NewClient(address); err != nil {
		return errPlain
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	if u, err := url.Parse(address); err != nil || strings.Trim(u.Path, "/") != "" {
		return errPlain
	}
	return nil
}

// set makes the changes, or says which of them does not go with the rest.
func set(text string, changes []configedit.Change) (string, error) {
	if len(changes) == 0 {
		return text, nil
	}
	out, err := configedit.Set(text, changes...)
	if err == nil {
		return out, nil
	}
	for i, c := range changes {
		without := slices.Delete(slices.Clone(changes), i, i+1)
		if _, other := configedit.Set(text, without...); other == nil {
			return "", at(c.Stop, &SettingError{c.Key, "this does not go with the other settings"})
		}
	}
	return "", fmt.Errorf("the changes do not go together: %w", err)
}

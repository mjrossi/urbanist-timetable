package app

import (
	"fmt"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

// The limits of CheckDocument.
const (
	MaxBoards   = 20
	MaxDocument = 64 << 10
)

// CheckDocument says why text, which someone not trusted may have written,
// cannot be their boards: it may hold boards and how to show them, and nothing
// that names an address, a variable or a clock. An error is a *SettingError.
func CheckDocument(text string) error {
	if len(text) > MaxDocument {
		return &SettingError{"boards", "your boards take too much space"}
	}
	// As written: what is read into a config.File does not show an empty section.
	var doc map[string]any
	if err := toml.Unmarshal([]byte(text), &doc); err != nil {
		return &SettingError{"boards", "your boards cannot be read"}
	}
	boards := 0
	for key, v := range doc {
		// Reading a file ignores case too.
		switch key = strings.ToLower(key); key {
		case "long_waits", "show_timezone":
		case "boards":
			list, _ := v.([]any)
			boards += len(list)
			if err := checkBoards(v); err != nil {
				return err
			}
		case "clock":
			return &SettingError{key, "there is no clock here"}
		default:
			return &SettingError{key, "this cannot be set here"}
		}
	}
	if boards > MaxBoards {
		return &SettingError{"boards", fmt.Sprintf("you can have up to %d boards", MaxBoards)}
	}
	if strings.Contains(text, "${") || hasVariable(doc) {
		return &SettingError{"boards", "leave out ${"}
	}
	if configedit.Check(text) != nil {
		return &SettingError{"boards", "your boards cannot be read"}
	}
	return nil
}

// checkBoards looks for what a board or one of its stops may not have, however
// deep it is written.
func checkBoards(v any) error {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			if err := checkBoards(e); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, e := range v {
			switch key = strings.ToLower(key); key {
			case "clock":
				return &SettingError{key, "there is no clock here"}
			case "fallback":
				return &SettingError{key, "a board here cannot have a fallback"}
			}
			if err := checkBoards(e); err != nil {
				return err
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

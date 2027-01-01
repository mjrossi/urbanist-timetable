package config

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"

	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
)

// maxText is the longest text that Encode takes.
const maxText = 1000

// Encode writes v, a value decoded from JSON, as the setting's value in TOML.
// Like Parse, it returns "" for a value that means leaving the setting out,
// which nil does too.
func (s Setting) Encode(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	switch s.Kind {
	case KindText, KindDuration:
		text, err := textOf(v)
		if err != nil || text == "" {
			return "", err
		}
		return s.Parse(tomlout.String(text))
	case KindYesNo:
		yes, ok := v.(bool)
		if !ok {
			return "", errors.New("give yes or no")
		}
		return s.Parse(strconv.FormatBool(yes))
	case KindNumber:
		n, ok := v.(float64)
		if !ok || n != math.Trunc(n) || math.Abs(n) > math.MaxInt32 {
			return "", errors.New("give a whole number")
		}
		return s.Parse(fmt.Sprintf("%.0f", n))
	case KindList:
		list, ok := v.([]any)
		if !ok {
			return "", errors.New("give a list")
		}
		var out []string
		for _, e := range list {
			text, err := textOf(e)
			if err != nil {
				return "", err
			}
			if text != "" {
				out = append(out, text)
			}
		}
		if len(out) == 0 {
			return "", nil
		}
		return tomlout.Strings(out), nil
	case KindLabels:
		names, ok := v.(map[string]any)
		if !ok {
			return "", errors.New("give a short name for each long one")
		}
		out := make(map[string]string, len(names))
		for long, v := range names {
			long, err := textOf(long)
			if err != nil {
				return "", err
			}
			short, err := textOf(v)
			if err != nil {
				return "", err
			}
			if long == "" || short == "" {
				return "", errors.New("give a short name for each long one")
			}
			out[long] = short
		}
		text, _ := settingText(out)
		if len(out) == 0 {
			text = ""
		}
		return text, nil
	}
	return "", errors.New("this cannot be set")
}

func textOf(v any) (string, error) {
	text, ok := v.(string)
	text = strings.TrimSpace(text)
	switch {
	case !ok || !utf8.ValidString(text):
		return "", errors.New("give text")
	case utf8.RuneCountInString(text) > maxText:
		return "", fmt.Errorf("give at most %d characters", maxText)
	case strings.ContainsFunc(text, unicode.IsControl):
		return "", errors.New("give text on one line")
	}
	return text, nil
}

// Check reports whether value, in TOML, can be right for the setting, whatever
// the others are. Its error tells of nothing but value.
func (s Setting) Check(value string) error {
	const board = "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"s\"\n"
	src := s.Key + " = " + value + "\n"
	if s.Scope != ScopeFile {
		src = board + src
		switch s.Key {
		case "clock.group":
			src += "clock.layout = \"rows\"\n"
		case "clock.remove_after":
			src += fmt.Sprintf("clock.poll_interval = %q\n", MinPollInterval)
		}
	}
	_, err := Parse([]byte(src), func(string) (string, bool) { return "x", true })
	if err == nil {
		return nil
	}
	text, _, _ := strings.Cut(err.Error(), "\n")
	for _, prefix := range []string{"config: ", "boards[0] (a): ", s.Key, "clock: ", ": "} {
		text = strings.TrimPrefix(text, prefix)
	}
	return errors.New(strings.TrimSpace(text))
}

// Plain is a setting's value in TOML as JSON has it, or nil for "".
func Plain(value string) any {
	var v struct{ V any }
	if value == "" || toml.Unmarshal([]byte("V = "+value), &v) != nil {
		return nil
	}
	return v.V
}

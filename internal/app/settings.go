package app

import (
	"errors"
	"regexp"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
)

var onlyVar = regexp.MustCompile(`^\$\{([^}]*)\}$`)

// ParseSetting is s.Parse with the checks that need more than the
// setting.
func ParseSetting(s config.Setting, answer string) (string, error) {
	switch s.Key {
	case "clock.password":
		name := onlyVar.ReplaceAllString(answer, "$1")
		if !directory.IsVarName(name) {
			return "", errors.New("give the name of the variable, not the password: capital letters, digits and _, such as CLOCK_PASSWORD")
		}
		return tomlout.String("${" + name + "}"), nil
	case "clock.url":
		// A reference is not known yet to be an address.
		if !strings.Contains(answer, "${") {
			if _, err := awtrix.NewClient(strings.Trim(answer, `"`)); err != nil {
				return "", err
			}
		}
	}
	return s.Parse(answer)
}

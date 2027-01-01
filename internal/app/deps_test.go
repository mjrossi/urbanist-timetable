package app_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// The command line and the web app both build on these packages, so neither
// may pull in what belongs to one of them.
func TestDependencies(t *testing.T) {
	const cli, clockout = "github.com/urfave/cli/v3", "github.com/mjrossi/urbanist-timetable/internal/clockout"
	for pkg, banned := range map[string][]string{
		".":          {cli, clockout},
		"../service": {cli},
		"../httpapi": {cli, clockout},
	} {
		out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", pkg).Output() //nolint:gosec // the packages are the ones above
		if err != nil {
			t.Fatal(err)
		}
		deps := strings.Fields(string(out))
		for _, b := range banned {
			if slices.Contains(deps, b) {
				t.Errorf("%s depends on %s", pkg, b)
			}
		}
	}
}

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/mjrossi/urbanist-timetable/internal/app"
)

// The hosted site offers only systems whose terms were read.
func TestSiteSystemsHaveRecords(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile("../../" + path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var fly struct{ Env map[string]string }
	if err := toml.Unmarshal([]byte(read("fly.toml")), &fly); err != nil {
		t.Fatal(err)
	}
	systems := strings.Split(fly.Env["TIMETABLE_SYSTEMS"], ",")
	if _, _, err := app.SiteKeys(systems, os.LookupEnv); err != nil {
		t.Error(err)
	}
	_, records, _ := strings.Cut(read("docs/data.md"), "## The hosted site\n")
	for _, id := range systems {
		if !strings.Contains(records, "`"+id+"`") {
			t.Errorf("docs/data.md has no record of the terms of %s", id)
		}
	}
}

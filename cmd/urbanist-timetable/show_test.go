package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const showConfig = `long_waits = "minutes"
[clock]
timezone = "America/New_York"
username = "admin"
password = "hunter2"

[[boards]]
name = "harvard"
system = "mbta"
stop = "place-harsq"
lines = ["Red"]
window = "60m"
clock = { active_hours = "06:30-23:30" }

[[boards]]
name = "times-sq"
system = "mta-subway"
[[boards.stops]]
stop = "127N"
[[boards.stops]]
stop = "R16N"
walk_time = "4m"
`

func TestConfigShow(t *testing.T) {
	out, stderr, err := runCLIOut(t, showConfig, "config", "show")
	if err != nil || stderr != "" {
		t.Fatalf("err %v, stderr %q", err, stderr)
	}
	want := `Boards:
  harvard   mbta        place-harsq
  times-sq  mta-subway  127N, R16N

` + "`urbanist-timetable config show BOARD`" + ` lists a board's settings.

For the whole file:
  long_waits = "minutes"
      How the web app and ` + "`departures`" + ` write waits of an hour or more: the time, such as 13:04, or minutes. One of "time", "minutes".

The clock (no effect: no clock address in this file):
  clock.url (not set)
      The address of your AWTRIX NG clock, such as 192.0.2.7. If not set, there is no clock.
  clock.username = "admin"
      Only if the clock asks for a login.
  clock.password = "(hidden)"
      Only if the clock asks for a login. ${NAME} reads it from the environment.
  clock.quiet_hours (not set)
      When to hide every board on the clock and fetch nothing for it, such as 23:30-06:30.
  clock.timezone = "America/New_York"
      Time zone of these hours, the boards' own and "Next 5:42", such as Europe/Lisbon. If not set, that of the TZ variable or the computer this runs on.
`
	if diff := cmp.Diff(want, out); diff != "" {
		t.Errorf("output (-want +got):\n%s", diff)
	}
}

func TestConfigShowBoard(t *testing.T) {
	out, stderr, err := runCLIOut(t, showConfig, "config", "show", "harvard")
	if err != nil || stderr != "" {
		t.Fatalf("err %v, stderr %q", err, stderr)
	}
	want := `harvard

Its stop:
  system = "mbta"
      Where the stop is: a verified system, or the name of a [providers] section.
  stop = "place-harsq"
      The stop's ID.
  lines = ["Red"]
      Show only these lines, by ID or short name.
  destinations (not set)
      Show only departures to these destinations. Part of a name is enough.
  directions (not set)
      Show only these directions, as the agency names them, such as Westbound.
  walk_time = "0s" (default)
      Your walk to the stop, such as 5m. Departures sooner than this are hidden.
  keep_canceled = false (default)
      Show canceled trips, struck through.
  fallback.system (not set)
      A second source, used while the stop's own has no data.
  fallback.stop (not set)
      The stop's ID in the second source.
  fallback.lines (not set)
      Like lines, as the second source names them.
  fallback.destinations (not set)
      Like destinations, as the second source names them.
  fallback.directions (not set)
      Like directions, as the second source names them.

The board:
  window = "60m"
      How far ahead to look for departures, such as 90m or 2h.
  per_row = 3 (default)
      How many departure times to show in a row.

On the clock (no effect: no clock address in this file):
  clock.show = true (default)
      Show the board on the clock. Without it, only the web app and the terminal have the board.
  clock.active_hours = "06:30-23:30" (America/New_York time)
      When to show the board on the clock, such as 06:30-23:30. If not set, all day.
`
	got, _, _ := strings.Cut(out, "  clock.timezone")
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("output (-want +got):\n%s", diff)
	}
	for _, want := range []string{"\n  clock.layout = \"departure\" (default)\n", "\n  clock.remove_after (not set)\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
}

func TestConfigShowListedStops(t *testing.T) {
	out, err := runCLI(t, showConfig, "config", "show", "times-sq")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\nStop 1 of 2:\n  system = \"mta-subway\" (from the board)\n",
		"\n  destinations (not set)\n",
		`
Stop 2 of 2, only what it sets:
  system = "mta-subway" (from the board)
      Where the stop is: a verified system, or the name of a [providers] section.
  stop = "R16N"
      The stop's ID.
  walk_time = "4m"
      Your walk to the stop, such as 5m. Departures sooner than this are hidden.

The board:
`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestConfigShowWithAClock(t *testing.T) {
	src := `[clock]
url = "http://admin:hunter2@clock.local"
password = "${AWTRIX_PASSWORD}"
quiet_hours = "23:00-06:00"
[[boards]]
name = "a"
system = "mbta"
stop = "s"
clock.active_hours = "06:00-23:00"
`
	out, err := runCLI(t, src, "config", "show")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\nThe clock:\n",
		"clock.url = \"http://(hidden)@clock.local\"\n",
		"clock.password = \"${AWTRIX_PASSWORD}\"\n",
		"clock.quiet_hours = \"23:00-06:00\" (in the time zone of the TZ variable, or this computer's)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "hunter2") {
		t.Error("a password shows")
	}
	if out, _ := runCLI(t, src, "config", "show", "a"); !strings.Contains(out, "\nOn the clock:\n") || strings.Contains(out, "no effect") {
		t.Errorf("board:\n%s", out)
	}
}

func TestConfigShowErrors(t *testing.T) {
	_, err := runCLI(t, showConfig, "config", "show", "harvrad")
	if err == nil || !strings.Contains(err.Error(), `no board named "harvrad" in `) || !strings.Contains(err.Error(), `did you mean "harvard"?`) {
		t.Errorf("unknown board: %v", err)
	}
	var usage *usageError
	if _, err := runCLI(t, showConfig, "config", "show", "harvard", "times-sq"); !errors.As(err, &usage) {
		t.Errorf("two boards: %v", err)
	}
	var noConfig *noConfigError
	err = newRootCommand().Run(t.Context(), []string{"urbanist-timetable", "--config", filepath.Join(t.TempDir(), "none.toml"), "config", "show"})
	if !errors.As(err, &noConfig) || !strings.Contains(hint(err), "config add") {
		t.Errorf("no file: %v", err)
	}
	out, err := runCLI(t, "", "config", "show")
	if err != nil || !strings.HasPrefix(out, "No boards yet: add one with `urbanist-timetable config add`.\n\nFor the whole file:\n") {
		t.Errorf("empty file: %q, %v", out, err)
	}
}

func TestConfigValidateNamesIgnoredSettings(t *testing.T) {
	out, err := validateConfig(t, "show_timezone = false\n")
	want := "show_timezone does nothing now: the time zone always shows. `config tidy` removes it.\n"
	if err != nil || !strings.Contains(out, want) {
		t.Errorf("err %v, output:\n%s\nwant %s", err, out, want)
	}
}

func TestConfigValidateNotes(t *testing.T) {
	out, err := validateConfig(t, `clock.timezone = "UTC"
[providers.spare]
static_url = "https://town.example/gtfs.zip"
[providers.demo]
[[providers.demo.lines]]
id = "azul"
headsign = "Reboleira"
headway = "6m"
[[boards]]
name = "a"
system = "demo"
stop = "s1"
clock.active_hours = "06:00-23:00"
`)
	want := `no clock address: boards show in ` + "`departures`" + `; set clock.url for ` + "`clock run`" + `
no effect without a clock address: clock.timezone, a: clock.active_hours
no board uses providers.spare
`
	_, got, _ := strings.Cut(out, "\n")
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Errorf("err %v, notes (-want +got):\n%s", err, diff)
	}
}

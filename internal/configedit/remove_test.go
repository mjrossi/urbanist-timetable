package configedit_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

const (
	removeHead = `# My stops.

long_waits = "minutes"

# The feed of the town.
[providers.town]
static_url = "https://town.example/gtfs.zip"
[providers.town.headers]
"X-Key" = "${TOWN_KEY}"

`
	boardA = `# On the way to work.
[[boards]]   # first
name = "a"
system = "town"

stop = "1"  # Main St
# window = "2h"

`
	boardB = `# About b, but apart from it.

[[boards]]
name = "b"
system = "mbta"
[boards.clock]
layout = "rows"
[[boards.stops]]
stop = "place-harsq"
[boards.stops.fallback]
system = "town"
stop = "2"

`
	boardC = `  [[boards]]
  name = "c"
  system = "bart"
  stop = "EMBR"
`
)

func TestRemoveBoard(t *testing.T) {
	src := removeHead + boardA + boardB + boardC
	tests := map[string]struct {
		src, name string
		sections  bool
		want      string
		unused    []string
	}{
		"the first":  {src: src, name: "a", want: removeHead + boardB + boardC},
		"the middle": {src: src, name: "b", want: removeHead + boardA + "# About b, but apart from it.\n\n" + boardC},
		"the last":   {src: src, name: "c", want: strings.TrimSuffix(removeHead+boardA+boardB, "\n")},
		"without a final newline": {
			src: strings.TrimSuffix(src, "\n"), name: "c", want: strings.TrimSuffix(removeHead+boardA+boardB, "\n"),
		},
		"the only one":            {src: boardA, name: "a", want: ""},
		"leaving a section":       {src: removeHead + boardA + boardC, name: "a", want: removeHead + boardC, unused: []string{"town"}},
		"with its section":        {src: removeHead + boardA + boardC, name: "a", sections: true, want: "# My stops.\n\nlong_waits = \"minutes\"\n\n" + boardC, unused: []string{"town"}},
		"a section already spare": {src: "[providers.bart]\napi_key = \"${K}\"\n\n" + boardB + removeHead[len("# My stops.\n\nlong_waits = \"minutes\"\n\n"):], name: "b", sections: true, want: "[providers.bart]\napi_key = \"${K}\"\n\n# About b, but apart from it.\n", unused: []string{"town"}},
		"its clock elsewhere": {
			src: "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"1\"\n\n[providers.mbta]\napi_key = \"${K}\"\n\n[boards.clock]\nlayout = \"rows\"\n", name: "a",
			want: "[providers.mbta]\napi_key = \"${K}\"\n", unused: []string{"mbta"},
		},
		"a comment apart, within it": {
			src: strings.Replace(boardB, "[boards.clock]", "\n# Apart.\n\n[boards.clock]", 1) + boardC, name: "b", want: "# About b, but apart from it.\n\n" + boardC,
		},
		"a mistake in it": {
			src: "[[boards]]\nname = \"a\"\nsystem = \"nowhere\"\nstop = \"1\"\n\n" + boardC, name: "a", want: boardC,
		},
	}
	for name, tt := range tests {
		for _, eol := range []string{"\n", "\r\n"} {
			t.Run(name, func(t *testing.T) {
				got, unused, err := configedit.RemoveBoard(strings.ReplaceAll(tt.src, "\n", eol), tt.name, tt.sections)
				if err != nil {
					t.Fatal(err)
				}
				if diff := cmp.Diff(strings.ReplaceAll(tt.want, "\n", eol), got); diff != "" {
					t.Errorf("file (-want +got):\n%s", diff)
				}
				if diff := cmp.Diff(tt.unused, unused); diff != "" {
					t.Errorf("unused (-want +got):\n%s", diff)
				}
				if err := configedit.Check(got); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

func TestRemoveBoardErrors(t *testing.T) {
	const b = "[[boards]]\nname = \"a\"\nsystem = \"mbta\"\nstop = \"1\"\n"
	for name, tt := range map[string]struct {
		src, want string
		sections  bool
	}{
		"no such board":   {src: strings.ReplaceAll(b, `"a"`, `"b"`), want: `no board named "a"`},
		"two of the name": {src: b + b, want: `2 boards are named "a"`},
		"on one line":     {src: `boards = [{ name = "a", system = "mbta", stop = "1" }]`, want: "[[boards]]"},
		"a mistake elsewhere": {
			src: b + "[[boards]]\nname = \"c\"\nsystem = \"nowhere\"\nstop = \"1\"\n", want: "nowhere",
		},
		"a section on one line": {
			src: "[providers]\nmbta = { api_key = \"${K}\" }\n" + b, sections: true, want: "mbta",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := configedit.RemoveBoard(tt.src, "a", tt.sections); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
	if _, _, err := configedit.RemoveBoard("timezone = \"UTC\"\n"+b, "a", false); !errors.Is(err, configedit.ErrOldFormat) {
		t.Errorf("old format: err = %v", err)
	}
}

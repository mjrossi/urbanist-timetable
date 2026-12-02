package recent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestPrepend(t *testing.T) {
	tests := map[string]struct {
		old, add []Entry
		n        int
		want     []Entry
	}{
		"empty": {nil, []Entry{{"a", "A"}}, 5, []Entry{{"a", "A"}}},
		"to the front": {
			[]Entry{{"a", "A"}},
			[]Entry{{"b", "B"}},
			5,
			[]Entry{{"b", "B"}, {"a", "A"}},
		},
		"repeat moves up and keeps its name": {
			[]Entry{{"a", "A"}, {"b", "B"}},
			[]Entry{{"b", ""}},
			5,
			[]Entry{{"b", "B"}, {"a", "A"}},
		},
		"new name wins": {
			[]Entry{{"a", "A"}},
			[]Entry{{"a", "Alpha"}},
			5,
			[]Entry{{"a", "Alpha"}},
		},
		"repeats within the addition": {
			nil,
			[]Entry{{"a", "A"}, {"a", "A2"}, {"", "none"}},
			5,
			[]Entry{{"a", "A"}},
		},
		"cap": {
			[]Entry{{"a", "A"}, {"b", "B"}},
			[]Entry{{"c", "C"}},
			2,
			[]Entry{{"c", "C"}, {"a", "A"}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, prepend(tt.old, tt.add, tt.n)); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

func TestRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	if err := AddSystems(dir, []Entry{{"bart", "BART"}}); err != nil {
		t.Fatal(err)
	}
	if err := AddStops(dir, "bart", []Entry{{"MONT", "Montgomery St"}}); err != nil {
		t.Fatal(err)
	}
	if err := AddStops(dir, "mta-subway", []Entry{{"127N", "Times Sq"}}); err != nil {
		t.Fatal(err)
	}
	r := Load(dir)
	if diff := cmp.Diff([]Entry{{"bart", "BART"}}, r.Systems()); diff != "" {
		t.Errorf("systems (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]Entry{{"MONT", "Montgomery St"}}, r.Stops("bart")); diff != "" {
		t.Errorf("stops (-want +got):\n%s", diff)
	}
	if got := r.Sources[0].Source; got != "mta-subway" {
		t.Errorf("most recent source %q", got)
	}
	if r.Stops("other") != nil {
		t.Error("stops for an unknown source")
	}

	freed, err := Clear(dir)
	if err != nil || freed == 0 {
		t.Errorf("Clear = %d, %v", freed, err)
	}
	if diff := cmp.Diff(Recent{}, Load(dir)); diff != "" {
		t.Errorf("after Clear (-want +got):\n%s", diff)
	}
	if freed, err := Clear(dir); freed != 0 || err != nil {
		t.Errorf("Clear again = %d, %v", freed, err)
	}
}

func TestSourceCap(t *testing.T) {
	dir := t.TempDir()
	for i := range maxSources + 1 {
		if err := AddStops(dir, fmt.Sprint("s", i), []Entry{{"x", ""}}); err != nil {
			t.Fatal(err)
		}
	}
	r := Load(dir)
	if len(r.Sources) != maxSources || r.Stops("s0") != nil || r.Stops(fmt.Sprint("s", maxSources)) == nil {
		t.Errorf("sources %v", r.Sources)
	}
}

func TestOff(t *testing.T) {
	if err := AddSystems("", []Entry{{"a", ""}}); err != nil {
		t.Error(err)
	}
	if err := AddStops("", "a", []Entry{{"b", ""}}); err != nil {
		t.Error(err)
	}
	if diff := cmp.Diff(Recent{}, Load("")); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}

func TestCorrupt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(Recent{}, Load(dir)); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
	if err := AddSystems(dir, []Entry{{"a", "A"}}); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]Entry{{"a", "A"}}, Load(dir).Systems()); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}

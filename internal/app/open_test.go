package app

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

func TestOpenSource(t *testing.T) {
	file := decode(t, townBlock+"[providers.tl]\ntype = \"transitland\"\nfeed = \"f-x\"\napi_key = \"${TT_UNSET}\"\n")
	p, only, err := (&App{}).OpenSource(t.Context(), file, "town")
	if diff := cmp.Diff(&ScheduleOnly{System: "town", Vars: []string{"TT_UNSET"}}, only); p == nil || err != nil || diff != "" {
		t.Errorf("provider %v, err %v, schedule only (-want +got):\n%s", p, err, diff)
	}
	p, only, err = (&App{}).OpenSource(t.Context(), file, "tl")
	var missing *config.MissingEnvError
	if p != nil || only != nil || !errors.As(err, &missing) {
		t.Errorf("without a schedule: provider %v, %v, err %v; want a missing variable", p, only, err)
	}
}

func TestResolveSystem(t *testing.T) {
	a := &App{Dir: &directory.Directory{}}
	for id, want := range map[string]string{
		"brat":        `unknown system "brat"; did you mean "bart"?`,
		"sf-bart":     `unknown system "sf-bart": it was renamed "bart"`,
		"nowhere-far": `unknown system "nowhere-far"`,
	} {
		if _, _, err := a.ResolveSystem(t.Context(), id); !errors.Is(err, catalog.ErrUnknownSystem) || err.Error() != want {
			t.Errorf("%s: err = %v, want %s", id, err, want)
		}
	}
	if sys, _, err := a.ResolveSystem(t.Context(), "bart"); err != nil || sys.ID != "bart" {
		t.Errorf("bart: %v, %v", sys, err)
	}
}

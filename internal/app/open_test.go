package app

import (
	"errors"
	"slices"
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

func TestKeysComeFromTheApp(t *testing.T) {
	t.Setenv("CTA_API_KEY", "")
	t.Setenv("TT_PROCESS", "secret")
	a := &App{Env: func(name string) (string, bool) {
		v, ok := map[string]string{"CTA_API_KEY": "k"}[name]
		return v, ok
	}}
	file := decode(t, "[[boards]]\nname = \"c\"\nsystem = \"cta\"\nstop = \"40380\"\n")
	if s, err := a.OpenSaved(file, Saved{}); err != nil || len(s.Notes) != 0 {
		t.Errorf("notes %v, err %v: want the App's key used", s.Notes, err)
	}
	if got := a.Keys(file); len(got) != 1 || !got[0].Set {
		t.Errorf("keys %+v, want one that is set", got)
	}
	if a.IsSet("TT_PROCESS") {
		t.Error("the process's variables are read too")
	}
	leak := decode(t, "[providers.x]\nstatic_url = \"https://example.org/${TT_PROCESS}\"\n")
	if got := a.MissingIn(leak, "x"); !slices.Equal(got, []string{"TT_PROCESS"}) {
		t.Errorf("missing %v, want TT_PROCESS", got)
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

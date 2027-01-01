package config_test

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
)

func env(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

func boardFrom(system string) string {
	return "[[boards]]\nname = \"a\"\nsystem = \"" + system + "\"\nstop = \"x\"\n"
}

func TestBoardSystemFindsASection(t *testing.T) {
	const metro = "[providers.metro]\nsystem = \"metro-lisboa\"\nclient_id = \"i\"\nclient_secret = \"s\"\n"
	tests := map[string]struct {
		sections, system string
		vars             map[string]string
		section          string
		settings         map[string]any
	}{
		"verified system":            {"", "mbta", nil, "mbta", map[string]any{"system": "mbta"}},
		"section under another name": {metro, "metro-lisboa", nil, "metro", map[string]any{"system": "metro-lisboa", "client_id": "i", "client_secret": "s"}},
		"its own name comes first":   {"[providers.mbta]\ntype = \"demo\"\n[providers.t]\nsystem = \"mbta\"\n", "mbta", nil, "mbta", map[string]any{"type": "demo"}},
		"key from the environment":   {"", "cta", map[string]string{"CTA_API_KEY": "k"}, "cta", map[string]any{"system": "cta", "api_key": "k"}},
		"optional key":               {"", "tfl", map[string]string{"TFL_APP_KEY": "k"}, "tfl", map[string]any{"system": "tfl", "app_key": "k"}},
		"optional key, unset":        {"", "tfl", nil, "tfl", map[string]any{"system": "tfl"}},
		"optional key, empty":        {"", "tfl", map[string]string{"TFL_APP_KEY": ""}, "tfl", map[string]any{"system": "tfl"}},
		"section without its key":    {"[providers.cta]\n", "cta", map[string]string{"CTA_API_KEY": "k"}, "cta", map[string]any{"api_key": "k"}},
		"a key that looks like a reference": {
			"", "cta",
			map[string]string{"CTA_API_KEY": "${OTHER}"},
			"cta",
			map[string]any{"system": "cta", "api_key": "${OTHER}"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := config.Parse([]byte(tt.sections+boardFrom(tt.system)), env(tt.vars))
			if err != nil {
				t.Fatal(err)
			}
			got := cfg.Boards[0].Stops[0].System
			if got != tt.section {
				t.Errorf("section %q, want %q", got, tt.section)
			}
			if diff := cmp.Diff(tt.settings, cfg.Providers[got]); diff != "" {
				t.Errorf("settings (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBoardSystemErrors(t *testing.T) {
	// Compose passes a variable that is not set on the host as empty.
	for name, vars := range map[string]map[string]string{"unset": nil, "empty": {"CTA_API_KEY": ""}} {
		for _, src := range []string{boardFrom("cta"), "[providers.cta]\n" + boardFrom("cta")} {
			_, err := config.Parse([]byte(src), env(vars))
			var missing *config.MissingEnvError
			if !errors.As(err, &missing) || !slices.Equal(missing.Names, []string{"CTA_API_KEY"}) {
				t.Errorf("%s key: err = %v, want CTA_API_KEY named", name, err)
			}
		}
	}

	_, err := config.Parse([]byte("[clock]\npassword = \"${PW}\"\n"+boardFrom("cta")), noEnv)
	var missing *config.MissingEnvError
	if !errors.As(err, &missing) || !slices.Equal(missing.Names, []string{"CTA_API_KEY", "PW"}) {
		t.Errorf("err = %v, want every missing variable at once", err)
	}

	_, err = config.Parse([]byte("[providers.a]\nsystem = \"bart\"\n[providers.b]\nsystem = \"bart\"\n"+boardFrom("bart")), noEnv)
	var ambiguous *config.AmbiguousSystemError
	if !errors.As(err, &ambiguous) || !slices.Equal(ambiguous.Sections, []string{"a", "b"}) {
		t.Errorf("err = %v, want both sections named", err)
	}

	for _, system := range []string{"mdb-54", "nowhere"} {
		_, err := config.Parse([]byte(boardFrom(system)), noEnv)
		var unknown *config.UnknownSystemError
		if !errors.As(err, &unknown) || unknown.Name != system {
			t.Errorf("%s: err = %v", system, err)
		}
	}
}

// A variable that is set but empty is named too, also when the section that
// refers to it is written out.
func TestEmptyKeyInASection(t *testing.T) {
	const feed = "[providers.x]\nrealtime_urls = [\"https://x.example/a\"]\n"
	tests := map[string]struct {
		src     string
		missing []string
	}{
		"required":      {"[providers.cta]\napi_key = \"${K}\"\n" + boardFrom("cta"), []string{"K"}},
		"unverified":    {feed + "api_key = \"${K}\"\napi_key_param = \"key\"\n" + boardFrom("x"), []string{"K"}},
		"optional":      {"[providers.tfl]\napp_key = \"${K}\"\n" + boardFrom("tfl"), nil},
		"other setting": {feed + "headers = { X-Key = \"${K}\" }\n" + boardFrom("x"), nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := config.Parse([]byte(tt.src), env(map[string]string{"K": ""}))
			var got []string
			var missing *config.MissingEnvError
			if errors.As(err, &missing) {
				got = missing.Names
			} else if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.missing, got); diff != "" {
				t.Errorf("missing (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBoardSystemIsShared(t *testing.T) {
	const src = `
[[boards]]
name = "a"
system = "mbta"
stop = "x"
fallback = { system = "bart", stop = "z" }
[[boards]]
name = "b"
system = "mbta"
stop = "y"
`
	f := decode(t, src)
	for range 2 {
		cfg, err := f.Config(noEnv)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]map[string]any{"mbta": {"system": "mbta"}, "bart": {"system": "bart"}}
		if diff := cmp.Diff(want, cfg.Providers); diff != "" {
			t.Errorf("providers (-want +got):\n%s", diff)
		}
	}
	if len(f.Blocks()) != 0 {
		t.Errorf("the file gained sections: %v", f.Blocks())
	}
}

// A query reads one section, not the whole file.
func TestFileProviderReadsAVerifiedSystemsKey(t *testing.T) {
	f := decode(t, "[providers.chicago]\nsystem = \"cta\"\n")
	t.Setenv("CTA_API_KEY", "k")
	got, _, err := f.Provider("chicago", os.LookupEnv)
	if diff := cmp.Diff(map[string]any{"system": "cta", "api_key": "k"}, got); err != nil || diff != "" {
		t.Errorf("err %v, settings (-want +got):\n%s", err, diff)
	}
	t.Setenv("CTA_API_KEY", "")
	var missing *config.MissingEnvError
	if _, _, err := f.Provider("chicago", os.LookupEnv); !errors.As(err, &missing) {
		t.Errorf("err = %v, want the variable named", err)
	}
}

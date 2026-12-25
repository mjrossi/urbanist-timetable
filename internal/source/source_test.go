package source

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/registry"
)

func decode(t *testing.T, src string) *config.File {
	t.Helper()
	f, err := config.Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOpen(t *testing.T) {
	var o Opener
	none := &config.File{}
	if _, err := o.Open(t.Context(), none, "hsl"); err != nil {
		t.Errorf("without a config file: %v", err)
	}
	if _, err := o.Open(t.Context(), decode(t, "[clock]\nurl = \"${TT_TEST_UNSET_CLOCK}\"\n"), "hsl"); err != nil {
		t.Errorf("an unset variable outside the block stopped the query: %v", err)
	}

	t.Setenv("METRO_LISBOA_CLIENT_ID", "id")
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "secret")
	if _, err := o.Open(t.Context(), none, "metro-lisboa"); err != nil {
		t.Errorf("keys from the environment: %v", err)
	}
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "")
	var me *catalog.MissingOptionsError
	if _, err := o.Open(t.Context(), none, "metro-lisboa"); !errors.As(err, &me) || !slices.Equal(me.Options, []string{"client_secret"}) {
		t.Errorf("err = %v, want client_secret missing", err)
	}

	var te *TypeError
	if _, err := o.Open(t.Context(), none, "nowhere"); !errors.As(err, &te) || te.Name != "nowhere" || !errors.Is(err, registry.ErrUnknownProvider) {
		t.Errorf("err = %v, want a TypeError for an unknown provider", err)
	}
}

func TestEnvSettingsOptional(t *testing.T) {
	sys, ok := catalog.Get("tfl")
	if !ok {
		t.Fatal("tfl missing")
	}
	t.Setenv("TFL_APP_KEY", "")
	if diff := cmp.Diff(map[string]any{"system": "tfl"}, envSettings(sys)); diff != "" {
		t.Errorf("without the key (-want +got):\n%s", diff)
	}
	t.Setenv("TFL_APP_KEY", "k")
	if diff := cmp.Diff(map[string]any{"system": "tfl", "app_key": "k"}, envSettings(sys)); diff != "" {
		t.Errorf("with the key (-want +got):\n%s", diff)
	}
}

// The block the board will read is opened, found by its system rather than
// by its name.
func TestOpenSystem(t *testing.T) {
	b := directory.Block{System: "bart"}
	for _, tt := range []struct {
		name, file, err string
	}{
		{"no block", "", ""},
		{"a block named for another system", "[providers.bart]\nsystem = \"mta-subway\"\napi_key = \"${UNSET_FOR_OPEN_SYSTEM}\"\n", ""},
		{"a block for the system", "[providers.home]\nsystem = \"bart\"\napi_key = \"${UNSET_FOR_OPEN_SYSTEM}\"\n", "providers.home"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Opener{}.OpenSystem(t.Context(), decode(t, tt.file), "bart", b)
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("error %v, want %q", err, tt.err)
			}
		})
	}
}

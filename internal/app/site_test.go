package app

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSiteKeys(t *testing.T) {
	env := map[string]string{"CTA_API_KEY": "cta", "MTA_BUSTIME_KEY": "", "TFL_APP_KEY": "tfl", "AWTRIX_PASSWORD": "secret", "HOME": "/home"}
	from := func(name string) (string, bool) { v, ok := env[name]; return v, ok }
	keys, unset, err := SiteKeys([]string{"bart", "cta", "mta-bus-bronx", "mta-bus-queens"}, from)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for name := range env {
		if v, ok := keys(name); ok {
			got[name] = v
		}
	}
	if diff := cmp.Diff(map[string]string{"CTA_API_KEY": "cta"}, got); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"MTA_BUSTIME_KEY"}, unset); diff != "" {
		t.Errorf("unset (-want +got):\n%s", diff)
	}
	for _, bad := range []string{"bartt", "mdb-53", "demo", ""} {
		if _, _, err := SiteKeys([]string{"bart", bad}, from); err == nil || !strings.Contains(err.Error(), `"`+bad+`"`) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

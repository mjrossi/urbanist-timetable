package catalog_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

func TestOptionsDecodeStrictly(t *testing.T) {
	var v struct {
		Lines []struct {
			ID string `toml:"id"`
		} `toml:"lines"`
	}
	opts := catalog.Options{"lines": []any{map[string]any{"id": "a", "colr": "x"}}}
	if err := opts.Decode(&v); err == nil {
		t.Error("unknown provider key accepted")
	}
	opts = catalog.Options{"clientsecret": "SUPERSECRET"}
	err := opts.Decode(&v)
	if err == nil || strings.Contains(err.Error(), "SUPERSECRET") || !strings.Contains(err.Error(), "clientsecret") {
		t.Errorf("err = %v; want the key named and its value left out", err)
	}
}

func TestResolve(t *testing.T) {
	tests := map[string]struct {
		name     string
		settings map[string]any
		wantType string
		wantKeys []string
	}{
		"type key":     {"nyc", map[string]any{"type": "gtfsrt", "realtime_urls": []any{"https://x"}}, "gtfsrt", []string{"realtime_urls"}},
		"name is type": {"demo", map[string]any{}, "demo", nil},
		"system":       {"nyc", map[string]any{"system": "mta-subway", "headers": map[string]any{"X-Test": "1"}}, "gtfsrt", []string{"headers", "realtime_urls", "static_url", "timetable"}},
		"nil settings": {"carrismetropolitana", nil, "carrismetropolitana", nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			typ, opts, err := catalog.Resolve(tt.name, tt.settings)
			if err != nil {
				t.Fatal(err)
			}
			keys := slices.Sorted(func(yield func(string) bool) {
				for k := range opts {
					if !yield(k) {
						return
					}
				}
			})
			if typ != tt.wantType || !slices.Equal(keys, tt.wantKeys) {
				t.Errorf("Resolve = %q %v, want %q %v", typ, keys, tt.wantType, tt.wantKeys)
			}
		})
	}
	if _, _, err := catalog.Resolve("x", map[string]any{"system": "bart", "type": "gtfsrt"}); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("system and type: err = %v", err)
	}
	if _, _, err := catalog.Resolve("x", map[string]any{"type": 3}); err == nil {
		t.Error("non-string type accepted")
	}
}

func TestResolveErrorsAreTyped(t *testing.T) {
	if _, _, err := catalog.Resolve("x", map[string]any{"system": "atlantis"}); !errors.Is(err, catalog.ErrUnknownSystem) {
		t.Errorf("err = %v, want ErrUnknownSystem", err)
	}
	_, _, err := catalog.Resolve("x", map[string]any{"system": "sf-bart"})
	if !errors.Is(err, catalog.ErrUnknownSystem) || !strings.Contains(err.Error(), `renamed "bart"`) {
		t.Errorf("err = %v, want the old ID's new name", err)
	}
	_, _, err = catalog.Resolve("x", map[string]any{"system": "metro-lisboa"})
	var missing *catalog.MissingOptionsError
	if !errors.As(err, &missing) || missing.System != "metro-lisboa" || !slices.Equal(missing.Options, []string{"client_id", "client_secret"}) {
		t.Errorf("err = %v, want both missing options", err)
	}
	if err == nil || !strings.Contains(err.Error(), "client_id and client_secret") {
		t.Errorf("message = %v", err)
	}
}

func TestEnvName(t *testing.T) {
	for _, tt := range []struct{ id, option, want string }{
		{"metro-lisboa", "client_id", "METRO_LISBOA_CLIENT_ID"},
		{"mta-bus-queens", "api_key", "MTA_BUSTIME_KEY"},
	} {
		s, _ := catalog.Get(tt.id)
		if got := s.EnvName(tt.option); got != tt.want {
			t.Errorf("%s: EnvName = %q, want %q", tt.id, got, tt.want)
		}
	}
}

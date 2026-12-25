package directory_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/directory"
)

const (
	cityZip = "https://data.city.example/gtfs.zip"
	cityRT  = "https://api.city.example/trips.pb"
)

func TestFromFeeds(t *testing.T) {
	tests := map[string]struct {
		feeds   directory.Feeds
		name    string
		options map[string]any
		needs   []string
	}{
		"both, without a key": {
			directory.Feeds{Name: "My City", Static: cityZip, Realtime: []string{cityRT}},
			"my-city",
			map[string]any{"static_url": cityZip, "realtime_urls": []any{cityRT}},
			nil,
		},
		"only live times, named after the host": {
			directory.Feeds{Realtime: []string{cityRT}},
			"city",
			map[string]any{"realtime_urls": []any{cityRT}},
			nil,
		},
		"a key in the address": {
			directory.Feeds{Static: cityZip, Realtime: []string{cityRT}, KeyParam: "key", KeyVar: "CITY_KEY"},
			"city",
			map[string]any{"static_url": cityZip, "realtime_urls": []any{cityRT}, "api_key": "${CITY_KEY}", "api_key_param": "key"},
			[]string{"CITY_KEY"},
		},
		"a key in a schedule's address": {
			directory.Feeds{Static: cityZip + "?v=2", KeyParam: "key", KeyVar: "CITY_KEY"},
			"city",
			map[string]any{"static_url": cityZip + "?v=2&key=${CITY_KEY}"},
			[]string{"CITY_KEY"},
		},
		"a key in a header": {
			directory.Feeds{Static: cityZip, KeyHeader: "X-Api-Key", KeyVar: "CITY_KEY"},
			"city",
			map[string]any{"static_url": cityZip, "headers": map[string]any{"X-Api-Key": "${CITY_KEY}"}},
			[]string{"CITY_KEY"},
		},
		"references written in the addresses": {
			directory.Feeds{Static: "https://${CITY_LOGIN}@city.example/gtfs.zip", Realtime: []string{cityRT + "?api_key=${CITY_KEY}"}},
			"city",
			map[string]any{"static_url": "https://${CITY_LOGIN}@city.example/gtfs.zip", "realtime_urls": []any{cityRT + "?api_key=${CITY_KEY}"}},
			[]string{"CITY_LOGIN", "CITY_KEY"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			sys, block, err := directory.FromFeeds(tt.feeds)
			if err != nil {
				t.Fatal(err)
			}
			if sys.BlockName() != tt.name || sys.Source != directory.SourceGiven {
				t.Errorf("block name %q, source %q; want %q", sys.BlockName(), sys.Source, tt.name)
			}
			if diff := cmp.Diff(tt.options, block.Options); diff != "" {
				t.Errorf("options (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.needs, sys.Needs); diff != "" {
				t.Errorf("needs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFeedNames(t *testing.T) {
	for address, want := range map[string]string{
		"https://data.trilliumtransit.com/x.zip": "trilliumtransit",
		"https://mta.info/x.zip":                 "mta",
		"https://api.mta.info:8080/x.zip":        "mta",
		"https://gtfs.bus.co.uk/x.zip":           "bus",
		"http://127.0.0.1:80/x.zip":              "127-0-0-1",
		"http://localhost/x.zip":                 "localhost",
	} {
		sys, _, err := directory.FromFeeds(directory.Feeds{Static: address})
		if err != nil || sys.ID != want {
			t.Errorf("%s: %q, %v; want %q", address, sys.ID, err, want)
		}
	}
}

func TestFromFeedsRefusesAKeyInAnAddress(t *testing.T) {
	for address, param := range map[string]string{
		cityZip + "?api_key=abc123":                  "api_key",
		cityZip + "?agency=CT&token=abc123":          "token",
		cityZip + "?subscription-key=abc123":         "subscription-key",
		cityZip + "?code=abc123":                     "code",
		cityZip + "?pass=abc123":                     "pass",
		cityZip + "?apikey1=abc123":                  "apikey1",
		cityZip + "?key%5B%5D=abc123":                "key[]",
		cityZip + "?x=1;api_key=abc123":              "api_key",
		cityZip + "?apiKey=${PART}abc123":            "apiKey",
		cityZip + "?a=1&app%5Fkey=abc123":            "app_key",
		"https://user:abc123@city.example/gtfs.zip":  "",
		"https://abc123@city.example/gtfs.zip?x=1@2": "",
	} {
		for _, f := range []directory.Feeds{{Static: address}, {Realtime: []string{cityRT, address}}} {
			_, _, err := directory.FromFeeds(f)
			var inURL *directory.KeyInURLError
			if !errors.As(err, &inURL) || inURL.Param != param || strings.Contains(err.Error(), "abc123") {
				t.Errorf("%s: err = %v, want one naming %q", address, err, param)
			}
		}
		moved := directory.MoveKey(address, "CITY_KEY")
		if strings.Contains(moved, "abc123") || !strings.Contains(moved, "${CITY_KEY}") {
			t.Errorf("MoveKey(%s) = %s", address, moved)
		}
		if err := directory.CheckAddress(moved); err != nil {
			t.Errorf("%s: %v", moved, err)
		}
	}
	for _, address := range []string{cityZip + "?authority=CT&agency=5", cityZip + "?api_key=", cityZip + "?api_key=${K}", cityZip + "?at=user@city"} {
		if err := directory.CheckAddress(address); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestFromFeedsErrors(t *testing.T) {
	for name, f := range map[string]directory.Feeds{
		"no address":            {KeyParam: "key", KeyVar: "K"},
		"not an address":        {Static: "gtfs-abc123.zip"},
		"another scheme":        {Static: "ftp://city.example/abc123.zip"},
		"both places for a key": {Static: cityZip, KeyParam: "key", KeyHeader: "X-Key", KeyVar: "K"},
		"a key without a name":  {Static: cityZip, KeyParam: "key"},
		"a name without a key":  {Static: cityZip, KeyVar: "K"},
		"a bad variable":        {Static: cityZip, KeyParam: "key", KeyVar: "abc123-4"},
		"a key as the variable": {Static: cityZip, KeyParam: "key", KeyVar: "abc123"},
		"a fragment":            {Static: cityZip + "#api_key=abc123"},
		"a variable with $":     {Static: cityZip, KeyParam: "key", KeyVar: "${K}"},
		"a bad parameter":       {Static: cityZip, KeyParam: "key=abc123", KeyVar: "K"},
		"a bad header":          {Static: cityZip, KeyHeader: "X-Key: abc123", KeyVar: "K"},
	} {
		_, _, err := directory.FromFeeds(f)
		if err == nil || strings.Contains(err.Error(), "abc123") {
			t.Errorf("%s: err = %v, want one that repeats nothing given", name, err)
		}
	}
}

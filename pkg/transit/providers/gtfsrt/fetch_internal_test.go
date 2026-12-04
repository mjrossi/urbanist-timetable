package gtfsrt

import (
	"strings"
	"testing"
)

func TestNotFeed(t *testing.T) {
	tests := map[string]struct {
		body string
		want string
	}{
		"CTA missing key": {
			`<?xml version="1.0" encoding="utf-16"?><TripUpdates><tmst>20261202 10:19:06</tmst><TimeStamp>20261202 10:19:06</TimeStamp><errCd>100</errCd><errNm>Required parameter 'key' is missing.</errNm></TripUpdates>`,
			"got XML, not a GTFS-RT feed: Required parameter 'key' is missing.",
		},
		"CTA invalid key": {
			`<?xml version="1.0" encoding="utf-16"?><TripUpdates><errCd>101</errCd><errNm>Invalid API key.</errNm></TripUpdates>`,
			"got XML, not a GTFS-RT feed: Invalid API key.",
		},
		"HTML with a BOM": {"\uFEFF\n<!DOCTYPE html><HTML><body>Maintenance</body></HTML>", "got an HTML page, not a GTFS-RT feed"},
		"JSON":            {`{"error":"unauthorized"}`, "got JSON, not a GTFS-RT feed"},
		"long errNm":      {"<e><errNm>\x01" + strings.Repeat("x", 250) + "</errNm></e>", "got XML, not a GTFS-RT feed: " + strings.Repeat("x", 200) + "…"},
		"entities":        {"<e><errNm>Key &amp; IP&#1; mismatch</errNm></e>", "got XML, not a GTFS-RT feed: Key & IP mismatch"},
		"protobuf":        {"\x0a\x03\x0a\x01", ""},
		"empty":           {"", ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := notFeed([]byte(tt.body)); got != tt.want {
				t.Errorf("notFeed = %q, want %q", got, tt.want)
			}
		})
	}
}

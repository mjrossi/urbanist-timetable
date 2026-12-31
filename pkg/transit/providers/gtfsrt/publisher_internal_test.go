package gtfsrt

import (
	"bytes"
	"maps"
	"testing"
)

func TestPublisher(t *testing.T) {
	const agencies = "agency_id,agency_name,agency_url,agency_timezone\n"
	const info = "feed_publisher_name,feed_publisher_url,feed_lang\nTown Council,https://example.com,en\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"feed_info":        {map[string]string{"feed_info.txt": info}, "Town Council"},
		"the only agency":  {nil, "Town Transit"},
		"several agencies": {map[string]string{"agency.txt": agencies + "A,One,,Europe/Lisbon\nB,Two,,Europe/Lisbon\n"}, ""},
		"one agency twice": {map[string]string{"agency.txt": agencies + "A,One,,Europe/Lisbon\nB,One,,Europe/Lisbon\n"}, "One"},
	} {
		t.Run(name, func(t *testing.T) {
			files := maps.Clone(town)
			maps.Copy(files, tc.files)
			b := zipOf(t, files)
			s, err := parseStatic(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				t.Fatal(err)
			}
			if got := (&Provider{current: s}).Publisher(); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	if got := (&Provider{}).Publisher(); got != "" {
		t.Errorf("without a schedule: %q", got)
	}
}

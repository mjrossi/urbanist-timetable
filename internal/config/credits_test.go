package config_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
)

const creditedSrc = `[providers.example]
static_url = "https://example.org/gtfs.zip"
credit = "Data from Example Bus."
license = "CC-BY-4.0"
[providers.plain]
static_url = "https://example.org/other.zip"
[[boards]]
name = "home"
system = "example"
stop = "1"
`

func TestCredit(t *testing.T) {
	f := decode(t, creditedSrc)
	want := config.SourceCredit{Credit: "Data from Example Bus.", License: "CC-BY-4.0"}
	if diff := cmp.Diff(want, f.Credit("example")); diff != "" {
		t.Errorf("example (-want +got):\n%s", diff)
	}
	if got := f.Credit("plain"); got != (config.SourceCredit{}) {
		t.Errorf("plain: %+v, want none", got)
	}
	// Providers reject settings they do not know.
	if diff := cmp.Diff(map[string]any{"static_url": "https://example.org/gtfs.zip"}, f.Blocks()["example"]); diff != "" {
		t.Errorf("the provider's settings (-want +got):\n%s", diff)
	}
	if _, err := f.Config(func(string) (string, bool) { return "", false }); err != nil {
		t.Error(err)
	}
}

func TestCreditMistakes(t *testing.T) {
	for name, tc := range map[string]struct{ line, want string }{
		"not text":       {`credit = 3`, "providers.bus: credit must be text"},
		"license script": {`license = "javascript:alert(1)"`, "providers.bus: license must be a web address or an SPDX identifier, such as CC-BY-4.0"},
		"license prose":  {`license = "ask them"`, "providers.bus: license must be a web address or an SPDX identifier, such as CC-BY-4.0"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := config.Decode([]byte("[providers.bus]\nstatic_url = \"https://example.org/g.zip\"\n" + tc.line + "\n"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

package configedit_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

func TestMask(t *testing.T) {
	const in = `# password = "hunter2"
# see https://x.example/?api_key=hunter2 or https://me:hunter2@x.example
[clock]
username = "admin"
password = "hunter2"  # hunter
[providers.a]
api_key = "${A_KEY}"
api_key_param = "key"
static_url = "https://me:hunter2@x.example/gtfs.zip?token=hunter2&x=${A_KEY}#f"
realtime_urls = ["https://x.example/${A_KEY}?k=${A_KEY}", 'https://x.example/?k=hunter2']
headers = { "X-Custom" = "hunter2", "X-Api-Key" = "${A_KEY}" }
[providers.b]
client_id = "hunter2"
client_secret = """
hunter2\"
hunter2"""
app_key = "hun\"ter2 hunter2"
api_key = "hunter2${A_KEY}"
[providers.b.headers]
Authorization = "Bearer hunter2"
[[boards]]
name = "keys"
stop = "key=1"
`
	const want = `# password = (hidden)
# see https://x.example/?api_key=(hidden)
[clock]
username = "admin"
password = "(hidden)"  # hunter
[providers.a]
api_key = "${A_KEY}"
api_key_param = "key"
static_url = "https://(hidden)@x.example/gtfs.zip?token=(hidden)&x=${A_KEY}#f"
realtime_urls = ["https://x.example/${A_KEY}?k=${A_KEY}", 'https://x.example/?k=(hidden)']
headers = { "X-Custom" = "(hidden)", "X-Api-Key" = "${A_KEY}" }
[providers.b]
client_id = "(hidden)"
client_secret = "(hidden)"
app_key = "(hidden)"
api_key = "(hidden)"
[providers.b.headers]
Authorization = "(hidden)"
[[boards]]
name = "keys"
stop = "key=1"
`
	if diff := cmp.Diff(want, configedit.Mask(in)); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
	for in, want := range map[string]string{
		"# key = hunt\n# key = hunter2":                                  "# key = (hidden)\n# key = (hidden)",
		`url = "http://admin:p@ssw0rd@clock.local"`:                      `url = "http://(hidden)@clock.local"`,
		`url = "https://u:it's@x.example/a"`:                             `url = "https://(hidden)@x.example/a"`,
		`url = "https://u:a\"b@x.example/a"`:                             `url = "https://(hidden)@x.example/a"`,
		`url = "https://x.example/a?k=it's&b=a\"b"`:                      `url = "https://x.example/a?k=(hidden)&b=(hidden)"`,
		`url = "https://x.example/@a"`:                                   `url = "https://x.example/@a"`,
		"# pass = hunter2":                                               "# pass = (hidden)",
		"# Get a key: https://x.example/a":                               "# Get a key: https://x.example/a",
		"# key: https://x.example/?k=hunter2":                            "# key: https://x.example/?k=(hidden)",
		"# pwd: hunter2":                                                 "# pwd: (hidden)",
		"[a.headers]\n# X-Foo = \"hunter2\"\n[b]\n# X-Foo = \"hunter2\"": "[a.headers]\n# X-Foo = (hidden)\n[b]\n# X-Foo = (hidden)",
		"# me:hunter2@clock.local":                                       "# (hidden)@clock.local",
		"# ${ME}:${PASS}@clock.local":                                    "# ${ME}:${PASS}@clock.local",
		"[a.headers]\n# \"X-Foo\" = \"hunter2\"":                         "[a.headers]\n# \"X-Foo\" = (hidden)",
		"# A = b\n[a.headers]\n# A note: read this":                      "# A = b\n[a.headers]\n# A note: read this",
		"# headers = {\n#   X-Foo = \"hunter2\",\n# }\n# window = 5":     "# headers = (hidden)\n#   X-Foo = (hidden)\n# }\n# window = 5",
		"# [a.headers]\n# X-Foo = \"hunter2\"\n# [b]\n# window = 5":      "# [a.headers]\n# X-Foo = (hidden)\n# [b]\n# window = 5",
		"# password = hunter2":                                           "# password = (hidden)",
		"# old password: hunter2 # x":                                    "# old password: (hidden)",
		`# password = """hunter2"""`:                                     "# password = (hidden)",
		`# headers = { "X-Foo" = "hunter2" }`:                            "# headers = (hidden)",
		`# api_key = ["hunter2"]`:                                        "# api_key = (hidden)",
		`# api_key_param = "key", api_key = hunter2`:                     `# api_key_param = "key", api_key = (hidden)`,
		`# app_key = "${TFL_APP_KEY}"`:                                   `# app_key = "${TFL_APP_KEY}"`,
		"# Optional, once TFL_APP_KEY is set:":                           "# Optional, once TFL_APP_KEY is set:",
		"[boards.clock.labels]\n\"Key: West\" = \"Key\"":                 "[boards.clock.labels]\n\"Key: West\" = \"Key\"",
	} {
		if got := configedit.Mask(in + "\n"); got != want+"\n" {
			t.Errorf("%s:\n got %q\nwant %q", in, got, want+"\n")
		}
	}
	// A file that does not parse is hidden as a whole, not shown unmasked.
	if got := configedit.Mask("password = \"hunter2\nx ="); strings.Contains(got, "hunter2") {
		t.Errorf("broken file: %q", got)
	}
}

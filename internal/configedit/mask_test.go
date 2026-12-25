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
	const want = `# password = "(hidden)"
# see https://x.example/?api_key=(hidden) or https://(hidden)@x.example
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
	// A file that does not parse is hidden as a whole, not shown unmasked.
	if got := configedit.Mask("password = \"hunter2\nx ="); strings.Contains(got, "hunter2") {
		t.Errorf("broken file: %q", got)
	}
}

package atomicfile

import (
	"strings"
	"testing"
)

func TestMounted(t *testing.T) {
	const info = `22 1 0:21 / / rw,relatime - overlay overlay rw
30 22 8:1 /srv/config.toml /config/config.toml ro,relatime - ext4 /dev/sda1 rw
31 22 8:1 /srv/my\040files /data/my\040files/a\134b rw - ext4 /dev/sda1 rw
short line
`
	for path, want := range map[string]bool{
		"/config/config.toml":   true,
		"/config":               false,
		"/config/config.toml.x": false,
		`/data/my files/a\b`:    true,
		"/":                     true,
	} {
		if got := mounted(strings.NewReader(info), path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}

package atomicfile

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
)

// ErrMounted reports a file that is mounted by itself, as Docker does with
// -v config.toml:/config/config.toml. No other file can take its place.
var ErrMounted = errors.New("the file is mounted by itself, not with its folder")

// Mounted reports whether path is a mount. It is false where the system has no
// /proc.
func Mounted(path string) bool {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	return mounted(f, path)
}

// mountEscapes are how mountinfo writes what would end a field.
var mountEscapes = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

func mounted(info io.Reader, path string) bool {
	lines := bufio.NewScanner(info)
	for lines.Scan() {
		if fields := strings.Fields(lines.Text()); len(fields) > 4 && mountEscapes.Replace(fields[4]) == path {
			return true
		}
	}
	return false
}

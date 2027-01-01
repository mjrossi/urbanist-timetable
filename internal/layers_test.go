package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/mjrossi/urbanist-timetable/"

// layers says what a package, and those below it, must not import. See
// docs/ARCHITECTURE.md.
var layers = []struct {
	pkg, why string
	not      []string
}{
	{"pkg/transit", "other projects import it", []string{"cmd", "internal/app", "internal/config", "internal/httpapi", "internal/termout"}},
	{"pkg/awtrix", "it only talks to a clock", []string{"cmd", "internal", "pkg/transit"}},
	{"internal/scheduler", "display policy belongs to the output", []string{"cmd", "internal/app", "internal/clockout", "internal/config", "internal/display", "internal/httpapi", "internal/render", "internal/termout", "pkg/awtrix", "pkg/transit/providers"}},
	{"internal/render", "it sees only departures", []string{"cmd", "internal/app", "internal/config", "internal/httpapi", "internal/termout", "pkg/transit/providers"}},
	{"internal/clockout", "it sees only departures", []string{"cmd", "internal/app", "internal/config", "internal/httpapi", "internal/termout", "pkg/transit/providers"}},
	{"internal/display", "every way to show departures uses it", []string{"cmd", "internal"}},
	{"internal/fetch", "the API uses it too", []string{"cmd", "internal/app", "internal/httpapi", "internal/termout"}},
	{"internal/app", "it does not know who asks", []string{"cmd", "internal/clockout", "internal/httpapi", "internal/service", "internal/termout", "internal/web"}},
	{"internal/service", "it does not know who asks", []string{"cmd", "internal/httpapi", "internal/termout", "internal/web"}},
	{"internal/httpapi", "it is not the terminal, the pages or the clock", []string{"cmd", "internal/clockout", "internal/render", "internal/scheduler", "internal/service", "internal/source", "internal/termout", "internal/web"}},
	{"internal/web", "the pages use the API alone", []string{"cmd", "internal", "pkg"}},
	{"internal/termout", "it only writes what it is given", []string{"cmd", "internal/app", "internal/config", "internal/httpapi", "internal/service"}},
}

func within(pkg, parent string) bool { return pkg == parent || strings.HasPrefix(pkg, parent+"/") }

func TestLayers(t *testing.T) {
	for _, l := range layers {
		t.Run(l.pkg, func(t *testing.T) {
			files := 0
			err := filepath.WalkDir(filepath.Join("..", filepath.FromSlash(l.pkg)), func(name string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
					return err
				}
				files++
				f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
				if err != nil {
					return err
				}
				for _, spec := range f.Imports {
					full, err := strconv.Unquote(spec.Path.Value)
					if err != nil {
						return err
					}
					imported, ours := strings.CutPrefix(full, module)
					if !ours || within(imported, l.pkg) {
						continue
					}
					for _, not := range l.not {
						if within(imported, not) {
							t.Errorf("%s imports %s: %s", path.Clean(filepath.ToSlash(name)), imported, l.why)
						}
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if files == 0 {
				t.Error("there are no such files: has the package moved?")
			}
		})
	}
}

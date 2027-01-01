package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/mjrossi/urbanist-timetable/"

// above is what shows or runs a configuration.
var above = []string{"cmd", "internal/app", "internal/clockout", "internal/hosting", "internal/httpapi", "internal/service", "internal/termout", "internal/web"}

// layers says what a package, and those below it, must not import. See
// docs/ARCHITECTURE.md.
var layers = []struct {
	pkg, why string
	not      []string
}{
	{"pkg/transit", "other projects import it", []string{"cmd", "internal"}},
	{"pkg/awtrix", "it only talks to a clock", []string{"cmd", "internal", "pkg/transit"}},
	{"internal/scheduler", "display policy belongs to the output", []string{"cmd", "internal/app", "internal/clockout", "internal/config", "internal/display", "internal/httpapi", "internal/render", "internal/termout", "pkg/awtrix", "pkg/transit/providers"}},
	{"internal/render", "it sees only departures", []string{"cmd", "internal/app", "internal/config", "internal/httpapi", "internal/termout", "pkg/transit/providers"}},
	{"internal/clockout", "it sees only departures", []string{"cmd", "internal/app", "internal/config", "internal/httpapi", "internal/termout", "pkg/transit/providers"}},
	{"internal/display", "every way to show departures uses it", []string{"cmd", "internal"}},
	{"internal/fetch", "the API uses it too", []string{"cmd", "internal/app", "internal/httpapi", "internal/termout", "pkg/transit/providers"}},
	{"internal/accounts", "it only stores", []string{"cmd", "internal", "pkg"}},
	{"internal/app", "it does not know who asks", []string{"cmd", "internal/accounts", "internal/clockout", "internal/hosting", "internal/httpapi", "internal/service", "internal/termout", "internal/web"}},
	{"internal/service", "it does not know who asks", []string{"cmd", "internal/hosting", "internal/httpapi", "internal/source", "internal/termout", "internal/web", "pkg/transit/providers"}},
	{"internal/httpapi", "it is not the terminal, the pages or the clock", []string{"cmd", "internal/accounts", "internal/clockout", "internal/hosting", "internal/render", "internal/scheduler", "internal/service", "internal/source", "internal/termout", "internal/web", "pkg/transit/providers"}},
	{"internal/hosting", "it only adds accounts to the API", []string{"cmd", "internal/clockout", "internal/render", "internal/scheduler", "internal/service", "internal/source", "internal/termout", "internal/web", "pkg/transit/providers"}},
	{"internal/web", "the pages use the API alone", []string{"cmd", "internal", "pkg"}},
	{"internal/termout", "it only writes what it is given", []string{"cmd", "internal/app", "internal/config", "internal/httpapi", "internal/service", "pkg/transit/providers"}},
	{"internal/logs", "every part logs", []string{"cmd", "internal"}},
	{"internal/config", "the core uses it", above},
	{"internal/configedit", "the core uses it", above},
	{"internal/directory", "the core uses it", above},
	{"internal/source", "the core uses it", above},
}

// except is what a package may import of ours all the same.
var except = map[string]string{"pkg/transit": "internal/fold"}

// modules says which package alone may import a module.
var modules = map[string]string{
	"github.com/go-chi/chi":    "internal/hosting",
	"github.com/pressly/goose": "internal/accounts",
	"modernc.org/sqlite":       "internal/accounts",
}

func within(pkg, parent string) bool { return pkg == parent || strings.HasPrefix(pkg, parent+"/") }

// eachImport calls found with the imports of every Go file below dir, a path in
// this module, and reports whether there are such files.
func eachImport(t *testing.T, dir string, found func(file, imported string)) bool {
	t.Helper()
	files := 0
	root := filepath.Join("..", filepath.FromSlash(dir))
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		// A folder such as .claude can hold other copies of this module.
		if err == nil && d.IsDir() && name != root && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if err != nil || d.IsDir() || !strings.HasSuffix(name, ".go") {
			return err
		}
		files++
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		file, err := filepath.Rel("..", name)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			found(filepath.ToSlash(file), imported)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files > 0
}

func TestLayers(t *testing.T) {
	for _, l := range layers {
		t.Run(l.pkg, func(t *testing.T) {
			some := eachImport(t, l.pkg, func(file, full string) {
				imported, ours := strings.CutPrefix(full, module)
				if !ours || strings.HasSuffix(file, "_test.go") || within(imported, l.pkg) || imported == except[l.pkg] {
					return
				}
				for _, not := range l.not {
					if within(imported, not) {
						t.Errorf("%s imports %s: %s", file, imported, l.why)
					}
				}
			})
			if !some {
				t.Error("there are no such files: has the package moved?")
			}
		})
	}
}

func TestModules(t *testing.T) {
	used := map[string]bool{}
	eachImport(t, ".", func(file, imported string) {
		for m, only := range modules {
			if !within(imported, m) {
				continue
			}
			used[m] = true
			if !within(file, only) {
				t.Errorf("%s imports %s, which only %s may", file, imported, only)
			}
		}
	})
	for m := range modules {
		if !used[m] {
			t.Errorf("nothing imports %s: is the rule out of date?", m)
		}
	}
}

package web_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/web"
)

func get(t *testing.T, path string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	return from(t, web.Handler(), path, header...)
}

// sites are the pages of serve, and those of a site with accounts.
var sites = map[string]struct {
	handler http.Handler
	pages   []string
}{
	"serve":  {web.Handler(), []string{"/", "/find", "/settings"}},
	"hosted": {web.Hosted(), []string{"/", "/find", "/settings", "/welcome", "/join", "/account"}},
}

func from(t *testing.T, h http.Handler, path string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	if len(header) == 2 {
		r.Header.Set(header[0], header[1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

var (
	links  = regexp.MustCompile(`(?:src|href)="([^"]*)"`)
	loads  = regexp.MustCompile(`url\(([^)]*)\)|from '([^']*)'`)
	inline = regexp.MustCompile(`<script(?:\s+(?:type|defer)(?:="[^"]*")?)*>|<style|\sstyle=|\son[a-z]+=|https?://`)
	// abroad is a link to the project or its siblings, the only other sites
	// that a page may name.
	abroad = regexp.MustCompile(`<a href="https://(?:github\.com/mjrossi|mjrossi\.com|urbanistatlas\.com)(?:/[^"]*)?"`)
	unsafe = regexp.MustCompile(`innerHTML|outerHTML|insertAdjacentHTML|document\.write|eval\(|createContextualFragment`)
)

var types = map[string]string{
	".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".woff2": "font/woff2",
	".webp": "image/webp", ".svg": "image/svg+xml", ".txt": "text/plain; charset=utf-8",
}

func served(t *testing.T, h http.Handler, page, path string) {
	t.Helper()
	if path == "/" || path == "/find" || path == "/settings" {
		return
	}
	w := from(t, h, path)
	want := types[path[strings.LastIndex(path, "."):]]
	if got := w.Header().Get("Content-Type"); w.Code != http.StatusOK || got != want {
		t.Errorf("%s uses %s: %d %q, want %q", page, path, w.Code, got, want)
	}
}

func TestPages(t *testing.T) {
	for name, site := range sites {
		for _, path := range append([]string{"/find?system=bart&stop=EMBR", "/settings?board=home"}, site.pages...) {
			w := from(t, site.handler, path)
			body := abroad.ReplaceAllString(w.Body.String(), "<a")
			if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/html; charset=utf-8" || !strings.HasPrefix(body, "<!doctype html>") {
				t.Fatalf("%s %s: %d %q", name, path, w.Code, w.Header().Get("Content-Type"))
			}
			if m := inline.FindString(body); m != "" {
				t.Errorf("%s holds %q, which the content policy blocks", path, m)
			}
			found := links.FindAllStringSubmatch(body, -1)
			if len(found) < 5 {
				t.Errorf("%s names only %d files and pages", path, len(found))
			}
			for _, l := range found {
				served(t, site.handler, path, l[1])
			}
		}
	}
}

// The scripts tell by this mark what to leave out.
func TestHostedMark(t *testing.T) {
	const mark = `<html lang="en" data-hosted>`
	for name, site := range sites {
		for _, path := range site.pages {
			if got := strings.Count(from(t, site.handler, path).Body.String(), mark) == 1; got != (name == "hosted") {
				t.Errorf("%s %s: marked %t", name, path, got)
			}
		}
	}
	if a, b := get(t, "/").Header().Get("ETag"), from(t, web.Hosted(), "/").Header().Get("ETag"); a == b {
		t.Errorf("both front pages have the ETag %s", a)
	}
	for _, path := range []string{"/welcome", "/join", "/account", "/static/join.js", "/static/join.html"} {
		if w := get(t, path); w.Code != http.StatusNotFound {
			t.Errorf("serve has %s: %d", path, w.Code)
		}
	}
}

// Members did not install the site, and a public report could say where they
// live.
func TestHostedFoot(t *testing.T) {
	foot := regexp.MustCompile(`(?s)<footer class="foot">.*?</footer>`)
	const project = "https://github.com/mjrossi/urbanist-timetable"
	for name, site := range sites {
		for _, path := range site.pages {
			got := foot.FindString(from(t, site.handler, path).Body.String())
			for text, want := range map[string]bool{
				`href="` + project + `"`:                       true,
				`href="` + project + `/blob/main/docs/web.md"`: name == "serve",
				`href="` + project + `/issues"`:                name == "serve",
				"Tell the person who invited you.":             name == "hosted",
			} {
				if strings.Contains(got, text) != want {
					t.Errorf("%s %s: %q in the foot is %t, want %t", name, path, text, !want, want)
				}
			}
		}
	}
}

// The pages have no template, so each holds a copy of the frame.
func TestPagesShareTheirFrame(t *testing.T) {
	const current = ` aria-current="page"`
	frame := regexp.MustCompile(`(?s)<header class="mast">.*?</nav>|<footer class="foot">.*?</footer>\s*<div class="strip">.*?</div>`)
	var want []string
	for _, path := range sites["hosted"].pages {
		body := from(t, web.Hosted(), path).Body.String()
		listed := 0
		if slices.Contains(sites["serve"].pages, path) {
			listed = 1
		}
		if n := strings.Count(body, `href="`+path+`"`+current); n != listed || strings.Count(body, current) != listed {
			t.Errorf("%s marks itself %d times in the nav, and %d pages in all", path, n, strings.Count(body, current))
		}
		got := frame.FindAllString(strings.ReplaceAll(body, current, ""), -1)
		if len(got) != 2 {
			t.Fatalf("%s has %d of the 2 parts of the frame", path, len(got))
		}
		if want == nil {
			want = got
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("the frame of %s is not that of / (-/ +%s):\n%s", path, path, diff)
		}
	}
}

func TestNightIsWrittenTwiceTheSame(t *testing.T) {
	css := get(t, "/static/app.css").Body.String()
	night := regexp.MustCompile(`(?s)(?::root\[data-theme=dark\]|:root:not\(\[data-theme=light\]\)) \{\n(.*?)\n\}`).FindAllStringSubmatch(css, -1)
	if len(night) != 2 {
		t.Fatalf("%d Night blocks, want 2", len(night))
	}
	if diff := cmp.Diff(night[0][1], night[1][1]); diff != "" {
		t.Errorf("Night differs (-chosen +system):\n%s", diff)
	}
}

func TestFiles(t *testing.T) {
	err := fs.WalkDir(web.Files(), ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(web.Files(), path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".woff2") {
			if w := get(t, "/static/"+strings.TrimSuffix(path, ".woff2")+"-OFL.txt"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "SIL OPEN FONT LICENSE") {
				t.Errorf("%s is served without its license", path)
			}
			return nil
		}
		if !strings.HasSuffix(path, ".js") && !strings.HasSuffix(path, ".css") {
			return nil
		}
		if m := unsafe.Find(b); m != nil {
			t.Errorf("%s uses %s: feed text must only be set as text", path, m)
		}
		for _, l := range loads.FindAllStringSubmatch(string(b), -1) {
			served(t, web.Hosted(), path, strings.Replace(l[1]+l[2], "./", "/static/", 1))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUnknownPage(t *testing.T) {
	for _, path := range []string{"/nothing", "/static/", "/static/nothing.js", "/static/index.html", "/index.html"} {
		if w := get(t, path); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
	}
}

// A new version's pages must not run with the old one's files.
func TestFilesAreCheckedForChanges(t *testing.T) {
	w := get(t, "/static/app.css")
	tag := w.Header().Get("ETag")
	if tag == "" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("ETag %q, Cache-Control %q", tag, w.Header().Get("Cache-Control"))
	}
	for _, have := range []string{tag, "W/" + tag, `"other", ` + tag} {
		if w := get(t, "/static/app.css", "If-None-Match", have); w.Code != http.StatusNotModified {
			t.Errorf("If-None-Match %s: %d, want 304", have, w.Code)
		}
	}
	if w := get(t, "/static/app.css", "If-None-Match", `"other"`); w.Code != http.StatusOK {
		t.Errorf("changed: %d, want 200", w.Code)
	}
}

// Without words here, a setting would show its key and a layout nothing else.
func TestEverySettingHasWords(t *testing.T) {
	b, err := fs.ReadFile(web.Files(), "forms.js")
	if err != nil {
		t.Fatal(err)
	}
	has := func(key, open string) bool {
		return regexp.MustCompile(`(?m)^  '?` + regexp.QuoteMeta(key) + `'?: ` + regexp.QuoteMeta(open)).Match(b)
	}
	for _, s := range config.Settings() {
		if app.Locked(&config.File{}, s) != "" {
			continue
		}
		if !has(s.Key, "{ label: ") {
			t.Errorf("forms.js has no words for %s", s.Key)
		}
		if s.Key != "clock.layout" {
			continue
		}
		for _, c := range s.Choices {
			if !has(c, "[") {
				t.Errorf("forms.js does not describe the layout %s", c)
			}
		}
	}
}

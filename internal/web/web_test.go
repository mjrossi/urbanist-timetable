package web_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/web"
)

func get(t *testing.T, path string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	if len(header) == 2 {
		r.Header.Set(header[0], header[1])
	}
	w := httptest.NewRecorder()
	web.Handler().ServeHTTP(w, r)
	return w
}

var (
	links  = regexp.MustCompile(`(?:src|href)="([^"]*)"`)
	loads  = regexp.MustCompile(`url\(([^)]*)\)|from '([^']*)'`)
	inline = regexp.MustCompile(`<script(?:\s+(?:type|defer)(?:="[^"]*")?)*>|<style|\sstyle=|\son[a-z]+=|https?://`)
	unsafe = regexp.MustCompile(`innerHTML|outerHTML|insertAdjacentHTML|document\.write|eval\(|createContextualFragment`)
)

var types = map[string]string{
	".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".woff2": "font/woff2",
	".webp": "image/webp", ".svg": "image/svg+xml", ".txt": "text/plain; charset=utf-8",
}

func served(t *testing.T, from, path string) {
	t.Helper()
	if path == "/" || path == "/find" || path == "/settings" {
		return
	}
	w := get(t, path)
	want := types[path[strings.LastIndex(path, "."):]]
	if got := w.Header().Get("Content-Type"); w.Code != http.StatusOK || got != want {
		t.Errorf("%s uses %s: %d %q, want %q", from, path, w.Code, got, want)
	}
}

func TestPages(t *testing.T) {
	for _, path := range []string{"/", "/find", "/find?system=bart&stop=EMBR", "/settings", "/settings?board=home"} {
		w := get(t, path)
		body := w.Body.String()
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/html; charset=utf-8" || !strings.HasPrefix(body, "<!doctype html>") {
			t.Fatalf("%s: %d %q", path, w.Code, w.Header().Get("Content-Type"))
		}
		if m := inline.FindString(body); m != "" {
			t.Errorf("%s holds %q, which the content policy blocks", path, m)
		}
		found := links.FindAllStringSubmatch(body, -1)
		if len(found) < 5 {
			t.Errorf("%s names only %d files and pages", path, len(found))
		}
		for _, l := range found {
			served(t, path, l[1])
		}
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
			served(t, path, strings.Replace(l[1]+l[2], "./", "/static/", 1))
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

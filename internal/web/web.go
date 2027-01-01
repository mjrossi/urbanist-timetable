// Package web holds the pages of the web app. They are plain files, built into
// the program, that read the API in package httpapi.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed static
var embedded embed.FS

// Files are the pages and what they load.
func Files() fs.FS {
	sub, err := fs.Sub(embedded, "static")
	if err != nil {
		panic(err) // the directory is embedded above
	}
	return sub
}

// contentTypes are set here since a system's own list can lack or change them.
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".webp":  "image/webp",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

type file struct {
	body []byte
	typ  string
	etag string
}

// pages are where the pages are. Those for accounts are only on a hosted site.
var (
	pages    = map[string]string{"index.html": "/", "find.html": "/find", "settings.html": "/settings"}
	accounts = map[string]string{"welcome.html": "/welcome", "join.html": "/join", "account.html": "/account"}
)

const project = "https://github.com/mjrossi/urbanist-timetable"

// asHosted marks a page for its scripts. Its foot leads members to the person who
// runs the site: the guide is about installing serve, and a report on GitHub is
// public, where someone could write the stop they live at.
var asHosted = strings.NewReplacer(
	`<html lang="en">`, `<html lang="en" data-hosted>`,
	`<li><a href="`+project+`/blob/main/docs/web.md">Guide to these pages</a></li>`, "",
	`<li><a href="`+project+`/issues">Report a problem</a></li>`, "<li><span>Something wrong? Tell the person who invited you.</span></li>",
)

// Handler serves the pages at /, /find and /settings, and their files under /static/.
func Handler() http.Handler { return serve(false) }

// Hosted serves the same pages, changed by asHosted for a site with accounts,
// and /welcome, /join and /account.
func Hosted() http.Handler { return serve(true) }

func serve(hosted bool) http.Handler {
	files := map[string]file{}
	err := fs.WalkDir(Files(), ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(Files(), name)
		if err != nil {
			return err
		}
		at, page := pages[name]
		if !page {
			at, page = accounts[name]
		}
		switch {
		case !hosted && accounts[strings.TrimSuffix(name, path.Ext(name))+".html"] != "":
			return nil
		case !page:
			at = "/static/" + name
		case hosted:
			b = []byte(asHosted.Replace(string(b)))
		}
		sum := sha256.Sum256(b)
		files[at] = file{b, contentTypes[path.Ext(name)], `"` + hex.EncodeToString(sum[:8]) + `"`}
		return nil
	})
	if err != nil {
		panic(err) // reading embedded files does not fail
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, ok := files[r.URL.Path]
		switch {
		case !ok:
			http.Error(w, "There is no page at this address. The departures are at /.", http.StatusNotFound)
			return
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "This page can only be read.", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Type", f.typ)
		h.Set("Cache-Control", "no-cache")
		h.Set("ETag", f.etag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
	})
}

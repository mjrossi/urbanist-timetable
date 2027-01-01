package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// Access says who may use a server.
type Access struct {
	// PublicURLs are the addresses a proxy serves it at. Their hosts are
	// allowed, and changes from their pages are too.
	PublicURLs []string
	// Password is asked for on every page, unless it is empty.
	Password string
}

// contentPolicy lets pages load only their own files, so that text from a feed
// cannot bring in anything.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

const wrongHost = `Urbanist Timetable does not answer to this name.

Open it by its IP address, such as http://192.0.2.7:8080. To use this name, set
TIMETABLE_PUBLIC_URL to the address in your browser, such as
https://timetable.example.org, and restart.
`

// otherOrigin is also what the pages get behind a proxy that does not pass on
// the name in the browser.
const otherOrigin = "Changes from another address are refused. If this is your own, such as that of a proxy, set TIMETABLE_PUBLIC_URL to the address in your browser and restart."

// Secure allows h only the hosts that a names, asks for its password and
// refuses changes sent by other websites.
//
// Any website can point a name of its own at an address in the home network
// and read what answers there. It cannot make the browser send another name,
// so only known ones are answered.
func Secure(h http.Handler, a Access) (http.Handler, error) {
	cross := http.NewCrossOriginProtection()
	hosts := map[string]bool{"localhost": true}
	for _, raw := range a.PublicURLs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
			strings.Trim(u.Path, "/") != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("the public URL must be an address such as https://timetable.example.org, without a path")
		}
		if err := cross.AddTrustedOrigin(u.Scheme + "://" + u.Host); err != nil {
			return nil, err
		}
		hosts[strings.ToLower(u.Hostname())] = true
	}
	cross.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeProblem(w, newProblem(http.StatusForbidden, otherOrigin))
	}))
	next := cross.Handler(h)
	want := sha256.Sum256([]byte(a.Password))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		head := w.Header()
		head.Set("Content-Security-Policy", contentPolicy)
		head.Set("X-Content-Type-Options", "nosniff")
		head.Set("Referrer-Policy", "no-referrer")
		if !allowed(r.Host, hosts) {
			http.Error(w, wrongHost, http.StatusMisdirectedRequest)
			return
		}
		// A site cannot read the answer to such a request, but it could spend a
		// quota or start a download with it. Browsers name the sender only over
		// HTTPS and on localhost, so over plain HTTP this lets it through.
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "Other websites cannot use this.", http.StatusForbidden)
			return
		}
		if a.Password != "" && r.URL.Path != "/healthz" {
			_, given, _ := r.BasicAuth()
			got := sha256.Sum256([]byte(given))
			if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
				head.Set("WWW-Authenticate", `Basic realm="Urbanist Timetable", charset="UTF-8"`)
				http.Error(w, "Enter the password that Urbanist Timetable was started with. Any user name works.", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	}), nil
}

// allowed reports whether host, with or without a port, is an IP address or
// one of names.
func allowed(host string, names map[string]bool) bool {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.TrimSuffix(strings.TrimPrefix(name, "["), "]")
	if _, err := netip.ParseAddr(name); err == nil {
		return true
	}
	return names[strings.ToLower(name)]
}

package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Access says who may use a server.
type Access struct {
	// PublicURLs are the addresses a proxy serves it at. Their hosts are
	// allowed, and changes from their pages are too.
	PublicURLs []string
	// Password is asked for on every page, unless it is empty.
	Password string
	// OnlyPublic answers to the hosts of PublicURLs alone, which must be HTTPS
	// or localhost, and not to IP addresses. /healthz answers to any.
	OnlyPublic bool
	// Log is told of wrong passwords. It may be nil.
	Log *slog.Logger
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
	hosts := map[string]bool{"localhost": !a.OnlyPublic}
	if a.OnlyPublic && len(a.PublicURLs) == 0 {
		return nil, errors.New("a public site needs its address")
	}
	for _, raw := range a.PublicURLs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
			strings.Trim(u.Path, "/") != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("the public URL must be an address such as https://timetable.example.org, without a path")
		}
		if a.OnlyPublic && u.Scheme != "https" && u.Hostname() != "localhost" {
			return nil, errors.New("the address of a public site must start with https://")
		}
		if err := cross.AddTrustedOrigin(u.Scheme + "://" + u.Host); err != nil {
			return nil, err
		}
		hosts[strings.ToLower(u.Hostname())] = true
	}
	cross.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		text := otherOrigin
		if a.OnlyPublic {
			text = "Changes from another address are refused."
		}
		writeProblem(w, newProblem(http.StatusForbidden, text))
	}))
	next := cross.Handler(h)
	want := sha256.Sum256([]byte(a.Password))
	wrong := &wrongPasswords{log: a.Log}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		head := w.Header()
		head.Set("Content-Security-Policy", contentPolicy)
		head.Set("X-Content-Type-Options", "nosniff")
		head.Set("Referrer-Policy", "no-referrer")
		if a.OnlyPublic {
			head.Set("Strict-Transport-Security", "max-age=31536000")
			// A host checks a machine by its IP address.
			if r.URL.Path != "/healthz" && !hosts[strings.ToLower(hostname(r.Host))] {
				http.Error(w, "There is no site with this name here.", http.StatusMisdirectedRequest)
				return
			}
		} else if !allowed(r.Host, hosts) {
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
			_, given, sent := r.BasicAuth()
			got := sha256.Sum256([]byte(given))
			if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
				// A browser's first request has none.
				if sent {
					wrong.note(r)
				}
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
	name := hostname(host)
	if _, err := netip.ParseAddr(name); err == nil {
		return true
	}
	return names[strings.ToLower(name)]
}

func hostname(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
}

// wrongEvery is how often wrong passwords are logged at most, so that guessing
// does not fill the log.
const wrongEvery = time.Minute

// maxFrom bounds the addresses in a line.
const maxFrom = 10

// wrongPasswords logs the first wrong password at once, and those of the minute
// after it together when that ends.
type wrongPasswords struct {
	log *slog.Logger

	mu      sync.Mutex
	waiting bool
	count   int
	from    []string
}

func (p *wrongPasswords) note(r *http.Request) {
	if p.log == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.count++
	from, _, _ := net.SplitHostPort(r.RemoteAddr)
	if len(p.from) < maxFrom && !slices.Contains(p.from, from) {
		p.from = append(p.from, from)
	}
	if !p.waiting {
		p.tell()
	}
}

// tell logs what there is, if anything, and looks again later. p.mu is held.
func (p *wrongPasswords) tell() {
	p.waiting = p.count > 0
	if !p.waiting {
		return
	}
	p.log.WarnContext(context.Background(), "wrong password", slog.Any("from", p.from), slog.Int("attempts", p.count))
	p.count, p.from = 0, nil
	time.AfterFunc(wrongEvery, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.tell()
	})
}

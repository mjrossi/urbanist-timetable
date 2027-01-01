// Package hosting is a site where each account has its own boards. It knows who
// sends a request, and passes it on to that account's API.
package hosting

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mjrossi/urbanist-timetable/internal/accounts"
	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
)

// Config is what a Site needs.
type Config struct {
	// App must have a Pool, its own Env and every rule. Its Options need
	// PrivateLog for a logger, since providers name stops.
	App   *app.App
	Store *accounts.Store
	// PublicURL is the only address that the site answers to.
	PublicURL string
	// Pages answers what is not the API.
	Pages http.Handler
	Log   *slog.Logger
	// Address is who sent a request, for limits. Nil means the connection's,
	// which behind a proxy is the proxy.
	Address func(*http.Request) string
}

// Site answers every account. Create it with New.
type Site struct {
	config  Config
	url     string
	routes  chi.Router
	handler http.Handler
	signIns *limiter
	asks    *limiter
	members *members
	trouble logs.Lasting
}

// signInsPerMinute is for one address. Links cannot be guessed, so it only keeps
// the database from being kept busy.
const signInsPerMinute = 20

// asksPerMinute is for one account: searches, system pages, settings and changes.
const asksPerMinute = 60

// New returns a site, which sets the Store's OnWrite. It refuses an App that
// would let an account use any system, address or variable.
func New(c Config) (*Site, error) {
	if c.App.Pool == nil || c.App.Env == nil || c.App.Rules.Only == nil || !c.App.Rules.NoSections || !c.App.Rules.NoClock {
		return nil, errors.New("hosting: the App needs a Pool, an Env and every rule")
	}
	s := &Site{config: c, url: strings.TrimSuffix(c.PublicURL, "/"), signIns: newLimiter(signInsPerMinute), asks: newLimiter(asksPerMinute), members: newMembers(c)}
	c.Store.OnWrite = s.wrote
	r := chi.NewRouter()
	r.Get("/healthz", s.health)
	r.Post("/api/v1/session", s.signIn)
	r.Handle("/*", c.Pages)
	// Whatever is added here needs a session.
	r.Group(func(r chi.Router) {
		r.Use(s.signedIn)
		r.Delete("/api/v1/session", s.signOut)
		r.Get("/api/v1/account", s.showAccount)
		r.Delete("/api/v1/account", s.deleteAccount)
		r.Get("/api/v1/account/export", s.export)
		r.Post("/api/v1/account/links", s.newLink)
		r.Delete("/api/v1/account/sessions", s.endOthers)
		r.Delete("/api/v1/account/sessions/{id}", s.endSession)
		r.Handle("/api/*", http.HandlerFunc(s.boards))
	})
	s.routes = r
	var err error
	s.handler, err = httpapi.Secure(r, httpapi.Access{PublicURLs: []string{c.PublicURL}, OnlyPublic: true, Log: c.Log})
	return s, err
}

func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Close lets go of every account's systems.
func (s *Site) Close() { s.members.close() }

func (s *Site) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.config.Store.Ping(ctx); err != nil {
		s.failed(w, r, err)
		return
	}
	if s.trouble.Changed("store", nil) {
		s.config.Log.InfoContext(ctx, "the accounts can be used again")
	}
	_, _ = io.WriteString(w, "ok\n")
}

// failed answers for accounts that cannot be read.
func (s *Site) failed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return
	}
	// The host asks for /healthz again and again, which tells when it ends.
	if !errors.Is(err, accounts.ErrNoAccount) && s.trouble.Changed("store", err) {
		s.config.Log.ErrorContext(r.Context(), "the accounts cannot be used", logs.Err(err))
	}
	answer(w, err)
}

// wrote logs how a change of the accounts ended. That they can be read says
// nothing about it, as on a full disk.
func (s *Site) wrote(err error) {
	if !s.trouble.Changed("store writes", err) {
		return
	}
	if err != nil {
		s.config.Log.Error("the accounts cannot be changed", logs.Err(err))
		return
	}
	s.config.Log.Info("the accounts can be changed again")
}

// answer tells of an error of the store, which others log.
func answer(w http.ResponseWriter, err error) {
	status, detail := problemOf(err)
	httpapi.WriteProblem(w, status, detail)
}

func problemOf(err error) (status int, detail string) {
	if errors.Is(err, accounts.ErrNoAccount) {
		// It was deleted after the request had passed signedIn.
		return http.StatusUnauthorized, signInFirst
	}
	return http.StatusServiceUnavailable, "The site has a problem. Try again in a moment."
}

// addressOf is who sent r, where the addresses of one home count as one.
func (s *Site) addressOf(r *http.Request) string {
	address := r.RemoteAddr
	if s.config.Address != nil {
		address = s.config.Address(r)
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if ip = ip.Unmap(); ip.Is6() {
		if p, err := ip.WithZone("").Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip.String()
}

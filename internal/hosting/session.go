package hosting

import (
	"context"
	"errors"
	"net/http"

	"github.com/mjrossi/urbanist-timetable/internal/accounts"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
)

// Browsers take a cookie with this prefix only over HTTPS and for this host
// alone.
const cookieName = "__Host-session"

const signInFirst = "Sign in to use this."

func setCookie(w http.ResponseWriter, token string) {
	c := &http.Cookie{
		Name: cookieName, Value: token, Path: "/", MaxAge: int(accounts.SessionLasts.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
	if token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

type sessionKey struct{}

// sessionOf is the session of a request that signedIn let through.
func sessionOf(r *http.Request) accounts.Session {
	found, _ := r.Context().Value(sessionKey{}).(accounts.Session)
	return found
}

func (s *Site) sessionIn(r *http.Request) (found accounts.Session, token string, err error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return accounts.Session{}, "", accounts.ErrNoSession
	}
	found, err = s.config.Store.Session(r.Context(), c.Value)
	return found, c.Value, err
}

func (s *Site) signedIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		found, token, err := s.sessionIn(r)
		if errors.Is(err, accounts.ErrNoSession) {
			// The cookie stays: this answer can come after that of a new sign-in.
			httpapi.WriteProblem(w, http.StatusUnauthorized, signInFirst)
			return
		}
		if err != nil {
			s.failed(w, r, err)
			return
		}
		if found.Renewed {
			setCookie(w, token)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, found)))
	})
}

func (s *Site) signIn(w http.ResponseWriter, r *http.Request) {
	if !s.signIns.allow(w, s.addressOf(r)) {
		return
	}
	var in struct {
		Link string `json:"link"`
	}
	if !httpapi.ReadJSON(w, r, &in) {
		return
	}
	token, a, err := s.config.Store.SignIn(r.Context(), in.Link, deviceName(r.UserAgent()))
	if errors.Is(err, accounts.ErrBadLink) {
		httpapi.WriteProblem(w, http.StatusForbidden, "This link does not work any more. Ask for a new one.")
		return
	}
	if err != nil {
		answer(w, err)
		return
	}
	// The browser forgets the session that it had.
	old, _, err := s.sessionIn(r)
	if err == nil {
		err = s.config.Store.EndSession(r.Context(), old.Account.ID, old.ID)
	}
	if err != nil && !errors.Is(err, accounts.ErrNoSession) {
		s.config.Log.WarnContext(r.Context(), "the browser's earlier session goes on", logs.Err(err))
	}
	setCookie(w, token)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]string{"name": a.Name})
}

func (s *Site) signOut(w http.ResponseWriter, r *http.Request) {
	now := sessionOf(r)
	if err := s.config.Store.EndSession(r.Context(), now.Account.ID, now.ID); err != nil && !errors.Is(err, accounts.ErrNoSession) {
		answer(w, err)
		return
	}
	setCookie(w, "")
	w.WriteHeader(http.StatusNoContent)
}

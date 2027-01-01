package hosting

import (
	"cmp"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mjrossi/urbanist-timetable/internal/accounts"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
)

type accountBody struct {
	Name    string       `json:"name"`
	Devices []deviceBody `json:"devices"`
}

type deviceBody struct {
	ID      int64     `json:"id"`
	Device  string    `json:"device"`
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen"`
	Current bool      `json:"current"`
}

func (s *Site) showAccount(w http.ResponseWriter, r *http.Request) {
	now := sessionOf(r)
	all, err := s.config.Store.Sessions(r.Context(), now.Account.ID)
	if err != nil {
		s.failed(w, r, err)
		return
	}
	body := accountBody{Name: now.Account.Name, Devices: make([]deviceBody, len(all))}
	for i, d := range all {
		body.Devices[i] = deviceBody{ID: d.ID, Device: d.Device, Created: d.Created, Seen: d.Seen, Current: d.ID == now.ID}
	}
	httpapi.WriteJSON(w, http.StatusOK, body)
}

func (s *Site) newLink(w http.ResponseWriter, r *http.Request) {
	if !s.mayAsk(w, sessionOf(r).Account.ID) {
		return
	}
	token, err := s.config.Store.NewLink(r.Context(), sessionOf(r).Account.ID, accounts.DeviceLasts)
	if err != nil {
		s.failed(w, r, err)
		return
	}
	// Browsers keep what follows # to themselves, so no server or proxy logs the
	// token.
	httpapi.WriteJSON(w, http.StatusCreated, struct {
		URL     string    `json:"url"`
		Expires time.Time `json:"expires"`
	}{s.url + "/join#" + token, s.config.App.Now().Add(accounts.DeviceLasts).UTC().Truncate(time.Second)})
}

func (s *Site) endSession(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err == nil {
		err = s.config.Store.EndSession(r.Context(), sessionOf(r).Account.ID, id)
	} else {
		err = accounts.ErrNoSession
	}
	switch {
	case errors.Is(err, accounts.ErrNoSession):
		httpapi.WriteProblem(w, http.StatusNotFound, "This device is not signed in.")
	case err != nil:
		s.failed(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Site) endOthers(w http.ResponseWriter, r *http.Request) {
	now := sessionOf(r)
	if err := s.config.Store.EndOthers(r.Context(), now.Account.ID, now.ID); err != nil {
		s.failed(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Site) export(w http.ResponseWriter, r *http.Request) {
	text, err := s.config.Store.Document(r.Context(), sessionOf(r).Account.ID)
	if err != nil {
		s.failed(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "application/toml")
	h.Set("Content-Disposition", `attachment; filename="urbanist-timetable.toml"`)
	_, _ = io.WriteString(w, cmp.Or(text, configedit.Header))
}

func (s *Site) deleteAccount(w http.ResponseWriter, r *http.Request) {
	a := sessionOf(r).Account
	var in struct {
		Name string `json:"name"`
	}
	if !httpapi.ReadJSON(w, r, &in) {
		return
	}
	if in.Name != a.Name {
		httpapi.WriteProblem(w, http.StatusUnprocessableEntity, "Type the name of your account to delete it.")
		return
	}
	if err := s.config.Store.Delete(r.Context(), a.ID); err != nil && !errors.Is(err, accounts.ErrNoAccount) {
		s.failed(w, r, err)
		return
	}
	s.members.drop(a.ID)
	setCookie(w, "")
	w.WriteHeader(http.StatusNoContent)
}

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// problem is an RFC 9457 problem, whose Detail is safe to show: it never holds
// text from the configuration file, or an error's own.
type problem struct {
	Status int    `json:"status"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	// Field is the setting that is at fault, if one is.
	Field string `json:"field,omitempty"`
}

func (p *problem) Error() string { return p.Detail }

func newProblem(status int, detail string) *problem {
	return &problem{Status: status, Title: http.StatusText(status), Detail: detail}
}

func writeProblem(w http.ResponseWriter, p *problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	writeBody(w, p.Status, p)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	writeBody(w, http.StatusOK, v)
}

func writeBody(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// An error here is a reader who left.
	_ = json.NewEncoder(w).Encode(v)
}

// words tells problems to those who run the program, or to guests, who cannot
// see its log, file or environment.
type words struct{ guest bool }

// notSet says that vars are not in the environment.
func (w words) notSet(vars []string) string {
	if w.guest {
		return "Live times for this agency are not available here yet."
	}
	verb := " is"
	if len(vars) > 1 {
		verb = " are"
	}
	return strings.Join(vars, " and ") + verb + " not set where Urbanist Timetable runs."
}

// seeLog ends a sentence about an error whose text could hold a secret.
func (w words) seeLog() string {
	if w.guest {
		return " Try again later."
	}
	return " The log says why."
}

// Unreadable is for a guest whose boards have a mistake.
const Unreadable = "Your boards cannot be read. Tell the person who invited you."

// mistake is all that is told of a mistake in the configuration file.
func (w words) mistake() string {
	if w.guest {
		return Unreadable
	}
	return "The configuration file has a mistake." + w.seeLog()
}

// notOffered is all that is told of a system that the rules do not allow.
const notOffered = "This system is not offered here."

// explain says what is wrong in words that are safe to show, or otherwise
// that the log has them.
func (w words) explain(err error, otherwise string) string {
	var timeout net.Error
	var dial *net.OpError
	var refused *app.NotOfferedError
	if vars := app.MissingVars(err); len(vars) > 0 {
		return w.notSet(vars)
	}
	if s := sentences(err); len(s) > 0 {
		return strings.Join(s, " ")
	}
	switch {
	case errors.As(err, &refused):
		return notOffered
	case errors.Is(err, transit.ErrUnknownStop):
		return "The agency does not know this stop."
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "The agency did not answer in time."
	case errors.As(err, &dial) && dial.Op == "dial":
		return "The agency's server could not be reached."
	}
	return otherwise + w.seeLog()
}

// sentences tells which timetables in errs are out of their period, and the
// upstream problems without the servers' own words, which could repeat a key.
func sentences(errs ...error) []string {
	var out []string
	for _, err := range errs {
		var period *transit.ScheduleError
		if !errors.As(err, &period) {
			continue
		}
		verb := "starts"
		if period.Ended {
			verb = "ended"
		}
		if s := "The agency's timetable " + verb + " on " + period.Date.Format("January 2, 2006") + "."; !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, p := range transit.Problems(errors.Join(errs...)) {
		q := *p
		q.Detail = ""
		q.Title = http.StatusText(q.Status)
		if s := q.Sentence(); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// systemProblem is why the system called id cannot be used.
func (w words) systemProblem(id string, err error) *problem {
	var p *problem
	var unknown *app.UnknownSystemError
	var refused *app.NotOfferedError
	switch {
	case errors.As(err, &p):
		return p
	case errors.As(err, &refused):
		return newProblem(http.StatusNotFound, notOffered)
	case errors.As(err, &unknown) && unknown.Renamed != "":
		return newProblem(http.StatusNotFound, "This system is now called "+unknown.Renamed+".")
	case errors.As(err, &unknown) && unknown.Suggestion != "":
		return newProblem(http.StatusNotFound, "There is no system with this ID. Did you mean "+unknown.Suggestion+"?")
	case errors.Is(err, catalog.ErrUnknownSystem), errors.Is(err, directory.ErrUnknownID):
		return newProblem(http.StatusNotFound, "There is no system with this ID.")
	case len(app.MissingVars(err)) > 0:
		return newProblem(http.StatusUnprocessableEntity, w.explain(err, ""))
	}
	return newProblem(http.StatusBadGateway, w.explain(err, "The system "+id+" could not be loaded."))
}

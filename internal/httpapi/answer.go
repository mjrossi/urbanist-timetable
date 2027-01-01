package httpapi

import (
	"errors"
	"net/http"
)

// WriteProblem answers with what is wrong, as the API does. detail must be safe
// to show.
func WriteProblem(w http.ResponseWriter, status int, detail string) {
	writeProblem(w, newProblem(status, detail))
}

// WriteJSON answers with v, as the API does.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	writeBody(w, status, v)
}

// ReadJSON decodes the JSON that r sends, or answers why it cannot and reports
// false.
func ReadJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	err := read(r, into)
	if p, ok := errors.AsType[*problem](err); ok {
		writeProblem(w, p)
	}
	return err == nil
}

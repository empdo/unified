package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
)

// How the handlers read requests and answer: JSON in and out, and errors
// with the status they carry.

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// fail answers with an error, with the status a refusal (refuse) carries,
// or 500.
func fail(w http.ResponseWriter, err error) {
	writeError(w, errorCode(err), err)
}

// refusal is a request refused, or that failed, with the status to answer
// it with and a message for people. What both the web UI's API and the
// Seerr API do returns one, and each answers it in its own way.
type refusal struct {
	code int
	msg  string
}

// refuse is a refusal with a status and a message.
func refuse(code int, msg string) error { return &refusal{code, msg} }

// errorCode is the status to answer an error with: a refusal's own, or 500.
func errorCode(err error) int {
	if r, ok := errors.AsType[*refusal](err); ok {
		return r.code
	}
	return http.StatusInternalServerError
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	// A form on another site can send text/plain or form data without the
	// browser asking first, but not JSON. Should a request from one ever get
	// past the check in routes, it is still refused here. The web UI always
	// says it sends JSON.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, errors.New("send the body as JSON, with Content-Type: application/json"))
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request: %w", err))
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid %s", name))
	}
	return id, err == nil
}

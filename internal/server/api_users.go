package server

import (
	"database/sql"
	"errors"
	"net/http"

	"unified/internal/store"
)

// The people who sign in with Jellyfin, and their limits.

// userView is a person who requests through the Seerr API, with their
// space limit and how much of it they use.
type userView struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
	// GB the files of what they asked for may take; null for no limit.
	// Admins have none, whatever is set.
	SpaceGB *int `json:"spaceGB"`
	// Bytes the files of what they asked for take; see the space package.
	SpaceUsed uint64 `json:"spaceUsed"`
}

// users lists the people who signed in through the Seerr API.
func (s *server) users(w http.ResponseWriter, r *http.Request) {
	users, err := s.st.Users()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	use, _, err := s.space.Of()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	out := []userView{}
	for _, u := range users {
		l, err := s.st.UserLimits(u.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		out = append(out, userView{ID: u.ID, Name: u.Name, Admin: u.Admin, SpaceGB: l.SpaceGB, SpaceUsed: use[u.ID].Used})
	}
	writeJSON(w, out)
}

// saveUser sets a person's space limit; null, or 0, is no limit.
func (s *server) saveUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var l store.Limits // as the UI sends it, with SpaceGB
	if !readJSON(w, r, &l) {
		return
	}
	if l.SpaceGB != nil && *l.SpaceGB < 0 {
		writeError(w, http.StatusBadRequest, errors.New("a space limit cannot be negative"))
		return
	}
	if err := s.st.SetUserLimits(id, l); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, errors.New("no such user"))
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.space.Changed()
	s.run.Wake()
	w.WriteHeader(http.StatusNoContent)
}

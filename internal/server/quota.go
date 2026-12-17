package server

// Seerr's apps read how much of their request quotas people have used.
// unified limits people by the space what they asked for takes (the space package),
// not by how many movies or seasons they ask for, so it answers that there
// is no limit.

import (
	"net/http"
	"strconv"

	"unified/internal/store"
)

// quota is how much a person may request of one kind, as Seerr's quota
// endpoint shows it; here never limited.
type quota struct {
	Days       int  `json:"days"`
	Limit      int  `json:"limit"` // 0: no limit
	Used       int  `json:"used"`
	Restricted bool `json:"restricted"`
}

// seerrQuota answers how much of their request quotas a user has used: none
// of no limit. Only admins may ask about others.
func (s *server) seerrQuota(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		seerrError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if id != u.ID {
		if !u.Admin {
			seerrError(w, http.StatusForbidden, "You do not have permission to access this endpoint")
			return
		}
		if _, err := s.st.User(id); err != nil {
			seerrError(w, http.StatusNotFound, "User not found.")
			return
		}
	}
	writeJSON(w, map[string]quota{"movie": {}, "tv": {}})
}

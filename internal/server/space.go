package server

import (
	"net/http"

	"unified/internal/store"
)

// spaceLeft refuses a request from someone at or over their space limit.
func (s *server) spaceLeft(u store.User) error {
	use, _, err := s.space.Of()
	if err != nil {
		return err
	}
	if use[u.ID].Full() {
		return refuse(http.StatusForbidden, spaceFull)
	}
	return nil
}

// tvdbSeason is the season an item is in, as the web UI and
// season_requests number them.
func tvdbSeason(it store.Item) int {
	n, _ := it.TVDB()
	return n
}

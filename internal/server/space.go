package server

// Space: each person who requests may be given a limit on how much the
// files of what they asked for take; Jellyfin's admins have none. Every season they asked for counts in
// full, also when someone else wants it too, as do the downloads still
// running for it, until they withdraw from it (withdraw in members.go). At or over the limit they can't ask for more, and what
// only they and others over their limits want waits: nothing of it is
// searched for or grabbed until they make room (Runner.SetHold).

import (
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"unified/internal/store"
)

// How long a reckoning of everyone's space is trusted, for the runner;
// requests and removals reckon again at once.
const spaceLife = time.Minute

// spaceUse is how much space a person takes and may take, in bytes; a
// Limit of 0 is no limit.
type spaceUse struct {
	Used  uint64 `json:"used"`
	Limit uint64 `json:"limit"`
}

func (u spaceUse) full() bool { return u.Limit > 0 && u.Used >= u.Limit }

// spaceCache keeps the last reckoning, for the runner, which asks about
// every wanted item each round.
type spaceCache struct {
	mu   sync.Mutex
	at   time.Time
	use  map[int64]spaceUse
	reqs store.Requesters
}

// spaceOf reckons how much space everyone with a limit, or who asked for
// anything, takes, and who asked for what.
func (s *server) spaceOf() (map[int64]spaceUse, store.Requesters, error) {
	reqs, err := s.st.Requesters()
	if err != nil {
		return nil, nil, err
	}
	use := map[int64]spaceUse{}
	users, err := s.st.Users()
	if err != nil {
		return nil, nil, err
	}
	for _, u := range users {
		l, err := s.st.UserLimits(u.ID)
		if err != nil {
			return nil, nil, err
		}
		v := spaceUse{}
		// Jellyfin's admins have no limit, whatever is set.
		if l.SpaceGB != nil && *l.SpaceGB > 0 && !u.Admin {
			v.Limit = uint64(*l.SpaceGB) << 30
		}
		use[u.ID] = v
	}
	add := func(users []int64, n uint64) {
		for _, u := range users {
			if u == store.Owner {
				continue
			}
			v := use[u]
			v.Used += n
			use[u] = v
		}
	}
	// The files in the library.
	for media := range reqs {
		items, err := s.st.Items(media)
		if err != nil {
			return nil, nil, err
		}
		for _, it := range items {
			if it.Path == "" {
				continue
			}
			who := reqs.Of(media, tvdbSeason(it))
			if !slices.ContainsFunc(who, func(u int64) bool { return u != store.Owner }) {
				continue
			}
			if fi, err := os.Stat(it.Path); err == nil {
				add(who, uint64(fi.Size()))
			}
		}
	}
	// What is downloading, in full: it is on its way into the library.
	for media, running := range s.downloads() {
		for _, p := range running {
			items, _ := s.st.DownloadItems(p.ID)
			var who []int64
			for _, it := range items {
				if it.Path != "" {
					continue // an upgrade, whose file is counted already
				}
				for _, u := range reqs.Of(media, tvdbSeason(it)) {
					if !slices.Contains(who, u) {
						who = append(who, u)
					}
				}
			}
			add(who, uint64(max(p.Total, 0)))
		}
	}
	return use, reqs, nil
}

// cachedSpace is spaceOf, as reckoned within spaceLife.
func (s *server) cachedSpace() (map[int64]spaceUse, store.Requesters, error) {
	c := &s.space
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.use != nil && time.Since(c.at) < spaceLife {
		return c.use, c.reqs, nil
	}
	use, reqs, err := s.spaceOf()
	if err != nil {
		return nil, nil, err
	}
	c.use, c.reqs, c.at = use, reqs, time.Now()
	return use, reqs, nil
}

// spaceChanged has the next question about space reckon it again, after a
// request or a removal.
func (s *server) spaceChanged() {
	s.space.mu.Lock()
	s.space.use = nil
	s.space.mu.Unlock()
}

// spaceLeft refuses a request from someone at or over their space limit.
func (s *server) spaceLeft(u store.User) error {
	use, _, err := s.spaceOf()
	if err != nil {
		return err
	}
	if use[u.ID].full() {
		return refuse(http.StatusForbidden, spaceFull)
	}
	return nil
}

// holdBack says why a wanted item waits: everyone who asked for its season
// is at or over their space, and the owner doesn't want it. Otherwise "".
func (s *server) holdBack(it store.Item) string {
	use, reqs, err := s.cachedSpace()
	if err != nil {
		s.run.Warnf("could not work out how much space people use: %v", err)
		return ""
	}
	if held(use, reqs, it) {
		return "Waits until whoever asked for it makes room within their space limit"
	}
	return ""
}

func held(use map[int64]spaceUse, reqs store.Requesters, it store.Item) bool {
	who := reqs.Of(it.MediaID, tvdbSeason(it))
	if len(who) == 0 {
		return false
	}
	for _, u := range who {
		if u == store.Owner || !use[u].full() {
			return false
		}
	}
	return true
}

// tvdbSeason is the season an item is in, as the web UI and
// season_requests number them.
func tvdbSeason(it store.Item) int {
	n, _ := it.TVDB()
	return n
}

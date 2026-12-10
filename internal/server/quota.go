package server

import (
	"net/http"
	"strconv"
	"time"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/tmdb"
)

// quota is how much a person may request of one kind within a window, and
// how much of it they have used, as Seerr's quota endpoint shows it.
type quota struct {
	Days  int `json:"days"`
	Limit int `json:"limit"` // 0: no limit
	Used  int `json:"used"`
	// Remaining is left out without a limit.
	Remaining  *int `json:"remaining,omitempty"`
	Restricted bool `json:"restricted"`
}

// exceeded reports whether requesting n more would go over the limit.
func (q quota) exceeded(n int) bool { return q.Limit > 0 && q.Used+n > q.Limit }

// limitsOf is the limits that count for a person: their own where set, the
// config's defaults otherwise.
type limitsOf struct {
	MovieLimit, MovieDays, SeasonLimit, SeasonDays int
}

func effectiveLimits(def config.Requests, own store.Limits) limitsOf {
	pick := func(own *int, def int) int {
		if own != nil {
			return *own
		}
		return def
	}
	l := limitsOf{
		MovieLimit: pick(own.MovieLimit, def.MovieLimit), MovieDays: pick(own.MovieDays, def.MovieDays),
		SeasonLimit: pick(own.SeasonLimit, def.SeasonLimit), SeasonDays: pick(own.SeasonDays, def.SeasonDays),
	}
	// A window of no days would count nothing.
	if l.MovieDays <= 0 {
		l.MovieDays = config.DefaultQuotaDays
	}
	if l.SeasonDays <= 0 {
		l.SeasonDays = config.DefaultQuotaDays
	}
	return l
}

// quotasOf works out what a user has used of their movie and season quotas.
// Admins have no limits, but their use is still counted.
func (s *server) quotasOf(u store.User) (movie, tv quota, err error) {
	own, err := s.st.UserLimits(u.ID)
	if err != nil {
		return quota{}, quota{}, err
	}
	l := effectiveLimits(s.conf.Get().Requests, own)
	if u.Admin {
		l.MovieLimit, l.SeasonLimit = 0, 0
	}
	now := time.Now()
	build := func(kind string, limit, days int) (quota, error) {
		used, err := s.st.RequestsSince(u.ID, kind, now.AddDate(0, 0, -days))
		if err != nil {
			return quota{}, err
		}
		q := quota{Days: days, Limit: limit, Used: used}
		if limit > 0 {
			left := max(limit-used, 0)
			q.Remaining, q.Restricted = &left, left == 0
		}
		return q, nil
	}
	if movie, err = build("movie", l.MovieLimit, l.MovieDays); err != nil {
		return quota{}, quota{}, err
	}
	tv, err = build("show", l.SeasonLimit, l.SeasonDays)
	return movie, tv, err
}

// seerrQuota answers how much of their request quotas a user has used. Only
// admins may ask about others.
func (s *server) seerrQuota(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		seerrError(w, http.StatusBadRequest, "invalid id")
		return
	}
	target := u
	if id != u.ID {
		if !u.Admin {
			seerrError(w, http.StatusForbidden, "You do not have permission to access this endpoint")
			return
		}
		if target, err = s.st.User(id); err != nil {
			seerrError(w, http.StatusNotFound, "User not found.")
			return
		}
	}
	movie, tv, err := s.quotasOf(target)
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]quota{"movie": movie, "tv": tv})
}

// overQuota says why a user may not make a request, in Seerr's words, or ""
// when it fits their quota. A movie counts as one; a show counts the
// seasons asked for, and for "all" those that would be added, which are
// those of the show without anything wanted or in the library yet (before).
//
// upgrades is how many seasons of a show already there the request would
// replace in another profile's quality, as a 4K request does; they count too.
func (s *server) overQuota(u store.User, kind string, tmdbID int, all bool, seasons map[int]bool, before map[[2]int]bool, upgrades int, sp *seasonSplit) (string, error) {
	movie, tv, err := s.quotasOf(u)
	if err != nil {
		return "", err
	}
	if kind == "movie" {
		if movie.exceeded(1) {
			return "Movie Quota exceeded.", nil
		}
		return "", nil
	}
	if tv.Limit == 0 {
		return "", nil
	}
	n := len(seasons)
	if all {
		episodes, err := tmdb.New(s.conf.Get().TMDBKey).Episodes(tmdbID)
		if err != nil {
			return "", err
		}
		added := map[int]bool{}
		for _, e := range episodes {
			if !before[[2]int{e.Season, e.Number}] {
				added[sp.season(e.Season, e.Number)] = true
			}
		}
		n = len(added)
	}
	n = max(n, upgrades)
	if tv.exceeded(n) {
		return "Series Quota exceeded.", nil
	}
	return "", nil
}

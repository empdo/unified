package server

import (
	"sort"
	"sync"
	"time"

	"unified/internal/tmdb"
)

// seasonSplit numbers a show's episodes by the seasons they aired as, for a
// show TMDB keeps in fewer, longer seasons, as it does Frieren, from TMDB's
// episode group dividing it into seasons. Seerr's API shows those seasons,
// while the library keeps TMDB's numbering. A nil split numbers as TMDB.
type seasonSplit struct {
	seasons []splitSeason
	// TMDB's season and episode → the shown ones, for every regular
	// episode TMDB has.
	shown map[[2]int][2]int
}

type splitSeason struct {
	Number  int
	Name    string
	AirDate string
	// The TMDB season its first episode is in, for its poster.
	From     int
	Episodes int
}

// of is the season and episode an episode is shown as.
func (sp *seasonSplit) of(season, episode int) (int, int) {
	if sp != nil {
		if to, ok := sp.shown[[2]int{season, episode}]; ok {
			return to[0], to[1]
		}
	}
	return season, episode
}

// season is the season an episode is shown in.
func (sp *seasonSplit) season(season, episode int) int {
	s, _ := sp.of(season, episode)
	return s
}

// newSeasonSplit checks an episode group against TMDB's seasons and makes
// the split, or returns nil when the group does not divide the show into
// more seasons than TMDB has, or does not account for its episodes. TMDB
// adds episodes before people update a group; those following the group's
// last episode of a TMDB season join the season that episode is shown in.
func newSeasonSplit(counts map[int]int, groups []tmdb.GroupSeason) *seasonSplit {
	regular := 0
	for s := range counts {
		if s > 0 {
			regular++
		}
	}
	groups = append([]tmdb.GroupSeason(nil), groups...)
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Order < groups[j].Order })

	sp := &seasonSplit{shown: map[[2]int][2]int{}}
	last := map[int][2]int{} // TMDB season → its last grouped episode, shown
	maxEp := map[int]int{}
	for _, g := range groups {
		var eps []tmdb.EpisodeDetails
		for _, e := range g.Episodes {
			if e.Season > 0 { // specials keep their own season
				eps = append(eps, e)
			}
		}
		if len(eps) == 0 {
			continue
		}
		n := len(sp.seasons) + 1
		sn := splitSeason{Number: n, Name: g.Name, AirDate: eps[0].AirDate, From: eps[0].Season}
		for i, e := range eps {
			k := [2]int{e.Season, e.Number}
			if _, dup := sp.shown[k]; dup || e.Number < 1 || e.Number > counts[e.Season] {
				return nil
			}
			sp.shown[k] = [2]int{n, i + 1}
			if e.Number > maxEp[e.Season] {
				maxEp[e.Season], last[e.Season] = e.Number, [2]int{n, i + 1}
			}
		}
		sn.Episodes = len(eps)
		sp.seasons = append(sp.seasons, sn)
	}
	if len(sp.seasons) <= regular {
		return nil
	}
	for s, count := range counts {
		if s == 0 {
			continue
		}
		for e := 1; e <= count; e++ {
			if _, ok := sp.shown[[2]int{s, e}]; ok {
				continue
			}
			if e < maxEp[s] || maxEp[s] == 0 {
				return nil // a gap the group leaves, or a season it skips
			}
			to := last[s]
			to[1]++
			last[s] = to
			sp.shown[[2]int{s, e}] = to
			sp.seasons[to[0]-1].Episodes++
		}
	}
	return sp
}

// splitCache keeps each show's split, which needs two or three TMDB calls,
// for a while: Seerr apps ask for a show's status on every page.
type splitCache struct {
	mu      sync.Mutex
	entries map[int]splitEntry
}

type splitEntry struct {
	split *seasonSplit
	at    time.Time
}

const splitTTL = 12 * time.Hour

// seasonSplit is how a show's seasons are shown, nil when as TMDB has them
// or when TMDB could not be asked; that is retried on the next call.
func (s *server) seasonSplit(tmdbID int) *seasonSplit {
	c := &s.splits
	c.mu.Lock()
	if e, ok := c.entries[tmdbID]; ok && time.Since(e.at) < splitTTL {
		c.mu.Unlock()
		return e.split
	}
	c.mu.Unlock()

	sp, err := fetchSeasonSplit(tmdb.New(s.conf.Get().TMDBKey), tmdbID)
	if err != nil {
		s.run.Warnf("could not look up how TMDB groups the seasons of show %d: %v", tmdbID, err)
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[int]splitEntry{}
	}
	c.entries[tmdbID] = splitEntry{sp, time.Now()}
	return sp
}

func fetchSeasonSplit(c *tmdb.Client, tmdbID int) (*seasonSplit, error) {
	groups, err := c.SeasonsGroup(tmdbID)
	if err != nil || groups == nil {
		return nil, err
	}
	t, err := c.Title("show", tmdbID)
	if err != nil {
		return nil, err
	}
	counts := map[int]int{}
	for _, sn := range t.Seasons {
		counts[sn.Number] = sn.EpisodeCount
	}
	return newSeasonSplit(counts, groups), nil
}

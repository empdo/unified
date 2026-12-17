// Package space reckons how much space each person who requests takes, and
// which wanted items wait until someone makes room.
package space

// Each person who requests may be given a limit on how much the
// files of what they asked for take; Jellyfin's admins have none. Every season they asked for counts in
// full, also when someone else wants it too, as do the downloads still
// running for it, until they withdraw from it (withdraw in members.go). At or over the limit they can't ask for more, and what
// only they and others over their limits want waits: nothing of it is
// searched for or grabbed until they make room (Runner.SetHold).

import (
	"os"
	"slices"
	"sync"
	"time"

	"unified/internal/runner"
	"unified/internal/store"
)

// How long a reckoning of everyone's space is trusted, for the runner;
// requests and removals reckon again at once.
const life = time.Minute

// Use is how much space a person takes and may take, in bytes; a
// Limit of 0 is no limit.
type Use struct {
	Used  uint64 `json:"used"`
	Limit uint64 `json:"limit"`
}

func (u Use) Full() bool { return u.Limit > 0 && u.Used >= u.Limit }

// Tracker reckons space, and keeps the last reckoning for the runner, which
// asks about every wanted item each round.
type Tracker struct {
	st *store.Store
	// downloads are the downloads running, by movie or show.
	downloads func() map[int64][]runner.Progress
	warnf     func(format string, args ...any)

	mu   sync.Mutex
	at   time.Time
	use  map[int64]Use
	reqs store.Requesters
}

func New(st *store.Store, downloads func() map[int64][]runner.Progress, warnf func(string, ...any)) *Tracker {
	return &Tracker{st: st, downloads: downloads, warnf: warnf}
}

// Of reckons how much space everyone with a limit, or who asked for
// anything, takes, and who asked for what.
func (t *Tracker) Of() (map[int64]Use, store.Requesters, error) {
	reqs, err := t.st.Requesters()
	if err != nil {
		return nil, nil, err
	}
	use := map[int64]Use{}
	users, err := t.st.Users()
	if err != nil {
		return nil, nil, err
	}
	for _, u := range users {
		l, err := t.st.UserLimits(u.ID)
		if err != nil {
			return nil, nil, err
		}
		v := Use{}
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
		items, err := t.st.Items(media)
		if err != nil {
			return nil, nil, err
		}
		for _, it := range items {
			if it.Path == "" {
				continue
			}
			who := reqs.Of(media, seasonOf(it))
			if !slices.ContainsFunc(who, func(u int64) bool { return u != store.Owner }) {
				continue
			}
			if fi, err := os.Stat(it.Path); err == nil {
				add(who, uint64(fi.Size()))
			}
		}
	}
	// What is downloading, in full: it is on its way into the library.
	for media, running := range t.downloads() {
		for _, p := range running {
			items, _ := t.st.DownloadItems(p.ID)
			var who []int64
			for _, it := range items {
				if it.Path != "" {
					continue // an upgrade, whose file is counted already
				}
				for _, u := range reqs.Of(media, seasonOf(it)) {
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

// cached is Of, as reckoned within life.
func (t *Tracker) cached() (map[int64]Use, store.Requesters, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.use != nil && time.Since(t.at) < life {
		return t.use, t.reqs, nil
	}
	use, reqs, err := t.Of()
	if err != nil {
		return nil, nil, err
	}
	t.use, t.reqs, t.at = use, reqs, time.Now()
	return use, reqs, nil
}

// Changed has the next question about space reckon it again, after a
// request or a removal.
func (t *Tracker) Changed() {
	t.mu.Lock()
	t.use = nil
	t.mu.Unlock()
}

// Hold says why a wanted item waits: everyone who asked for its season is at
// or over their space, and the owner doesn't want it. Otherwise "".
func (t *Tracker) Hold(it store.Item) string {
	use, reqs, err := t.cached()
	if err != nil {
		t.warnf("could not work out how much space people use: %v", err)
		return ""
	}
	if held(use, reqs, it) {
		return "Waits until whoever asked for it makes room within their space limit"
	}
	return ""
}

func held(use map[int64]Use, reqs store.Requesters, it store.Item) bool {
	who := reqs.Of(it.MediaID, seasonOf(it))
	if len(who) == 0 {
		return false
	}
	for _, u := range who {
		if u == store.Owner || !use[u].Full() {
			return false
		}
	}
	return true
}

// seasonOf is the season an item is in, as the web UI and season_requests
// number them.
func seasonOf(it store.Item) int {
	n, _ := it.TVDB()
	return n
}

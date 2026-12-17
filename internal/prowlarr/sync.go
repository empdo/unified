package prowlarr

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"unified/internal/config"
	"unified/internal/store"
)

// Interval is how often the indexers are synced while unified serves.
const Interval = 15 * time.Minute

// warnEvery is how often the same failure is logged again.
const warnEvery = time.Hour

// Runner is the part of the download loop that syncing reports to.
type Runner interface {
	Logf(format string, args ...any)
	Warnf(format string, args ...any)
	// Wake has the loop search for what was added at once.
	Wake()
}

// Status is how the last sync went.
type Status struct {
	// When it ended; zero before the first.
	At time.Time
	// Why it failed; empty when it worked.
	Error string
	// Until when Prowlarr has paused the indexers it paused after failures,
	// by Prowlarr's id.
	Paused map[int]time.Time
}

// Result is what a sync changed.
type Result struct {
	Added   []string
	Linked  []string // hand-added indexers that are now Prowlarr's
	Removed []string
}

// Changed reports whether the sync changed any indexer.
func (r Result) Changed() bool { return len(r.Added)+len(r.Linked)+len(r.Removed) > 0 }

// Syncer keeps the indexers of the settings in step with Prowlarr's, one
// sync at a time.
type Syncer struct {
	conf *config.Live
	st   *store.Store
	run  Runner

	mu sync.Mutex // one sync at a time

	statusMu   sync.Mutex
	status     Status
	lastWarn   string
	lastWarned time.Time
}

func NewSyncer(conf *config.Live, st *store.Store, run Runner) *Syncer {
	return &Syncer{conf: conf, st: st, run: run}
}

// Status is how the last sync went.
func (s *Syncer) Status() Status {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	st := s.status
	st.Paused = make(map[int]time.Time, len(s.status.Paused))
	for id, t := range s.status.Paused {
		if t.After(time.Now()) {
			st.Paused[id] = t
		}
	}
	return st
}

// Sync asks Prowlarr for its indexers and makes the settings' match:
//
//   - Prowlarr's enabled torrent indexers are in the settings, linked by
//     their Prowlarr id. One added by hand with the same address is linked
//     rather than added again.
//   - An indexer that is linked and no longer there, or disabled or not a
//     torrent one, is removed.
//   - Indexers added by hand, with no Prowlarr id, are never touched, and a
//     linked one keeps its name and its own settings.
//
// When Prowlarr cannot be answered, nothing is removed. The runner is woken
// when indexers were added.
func (s *Syncer) Sync(ctx context.Context) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.conf.Get()
	if cfg.ProwlarrURL == "" || cfg.ProwlarrAPIKey == "" {
		s.finish(Status{}, nil)
		return Result{}, nil
	}
	c := New(cfg.ProwlarrURL, cfg.ProwlarrAPIKey)
	ixs, err := c.Indexers(ctx)
	if err != nil {
		s.finish(Status{}, err)
		return Result{}, err
	}
	// A Prowlarr that lists no indexers at all, as one starting up or a new
	// one the address points at by mistake, would have every indexer from it
	// removed, and their seeding rules with them: that is not done by itself.
	// Indexers disabled or deleted there one by one are still followed.
	if n := linkedCount(cfg); n > 0 && len(ixs) == 0 {
		err := fmt.Errorf("Prowlarr lists no indexers at all, so the %d from it are kept; remove them by hand if that is meant", n)
		s.finish(Status{}, err)
		return Result{}, err
	}
	// Which are paused is only for showing; not knowing is no reason to fail.
	paused, _ := c.Paused(ctx)

	var res Result
	err = s.conf.Update(func(set *config.Settings) error {
		res = Result{}
		if set.ProwlarrURL != cfg.ProwlarrURL || set.ProwlarrAPIKey != cfg.ProwlarrAPIKey {
			return errConnectionChanged
		}
		if !apply(set, ixs, &res) {
			return errNothing
		}
		return nil
	})
	switch {
	case errors.Is(err, errNothing):
		err = nil
	case errors.Is(err, errConnectionChanged):
		// Saved meanwhile; the save syncs again with what it saved.
		return Result{}, nil
	case err != nil:
		err = fmt.Errorf("could not save the indexers: %w", err)
		s.finish(Status{Paused: paused}, err)
		return Result{}, err
	}
	s.finish(Status{Paused: paused}, nil)

	for _, n := range res.Added {
		s.run.Logf("added the indexer %s from Prowlarr", n)
	}
	for _, n := range res.Linked {
		s.run.Logf("the indexer %s is now kept in step with Prowlarr", n)
	}
	for _, n := range res.Removed {
		s.run.Logf("removed the indexer %s, which Prowlarr no longer has", n)
		if err := s.st.AddEvent(store.EventIndexer, 0, n, "Prowlarr no longer has it, or it is disabled there; it was removed"); err != nil {
			s.run.Warnf("could not add to the history: %v", err)
		}
	}
	if len(res.Added)+len(res.Linked) > 0 {
		s.run.Wake()
	}
	return res, nil
}

var (
	errNothing           = errors.New("nothing to change")
	errConnectionChanged = errors.New("the connection changed")
)

// finish records how a sync went, and logs a failure, again only when it is
// a different one or an hour has passed.
func (s *Syncer) finish(st Status, err error) {
	st.At = time.Now()
	if err != nil {
		st.Error = err.Error()
	}
	s.statusMu.Lock()
	s.status = st
	warn := err != nil && (st.Error != s.lastWarn || time.Since(s.lastWarned) >= warnEvery)
	if warn {
		s.lastWarn, s.lastWarned = st.Error, time.Now()
	} else if err == nil {
		s.lastWarn = ""
	}
	s.statusMu.Unlock()
	if warn {
		s.run.Warnf("could not sync the indexers with Prowlarr: %v; the indexers there are kept as they are", err)
	}
}

// apply changes the settings' indexers to match Prowlarr's, adds what it did
// to res, and reports whether it changed anything.
func apply(set *config.Settings, from []Indexer, res *Result) bool {
	want := map[int]Indexer{}
	for _, ix := range from {
		if ix.Enable && ix.Torrent() {
			want[ix.ID] = ix
		}
	}
	linked := map[int]bool{}
	for _, ix := range set.Indexers {
		if ix.ProwlarrID != 0 {
			linked[ix.ProwlarrID] = true
		}
	}
	changed := false
	// Hand-added indexers at Prowlarr's address for one of its indexers.
	for i, ix := range set.Indexers {
		if ix.ProwlarrID != 0 {
			continue
		}
		for _, w := range from {
			if _, ok := want[w.ID]; ok && !linked[w.ID] && SameURL(ix.URL, FeedURL(set.ProwlarrURL, w.ID)) {
				set.Indexers[i].ProwlarrID = w.ID
				linked[w.ID] = true
				res.Linked = append(res.Linked, ix.Name)
				changed = true
				break
			}
		}
	}
	var keep []config.Indexer
	for _, ix := range set.Indexers {
		if _, ok := want[ix.ProwlarrID]; ix.ProwlarrID != 0 && !ok {
			res.Removed = append(res.Removed, ix.Name)
			changed = true
			continue
		}
		if ix.ProwlarrID != 0 {
			// The address follows Prowlarr's; the key is the connection's
			// (config.Live resolves it), so none is kept here.
			feed := FeedURL(set.ProwlarrURL, ix.ProwlarrID)
			if ix.URL != feed || ix.APIKey != "" {
				ix.URL, ix.APIKey = feed, ""
				changed = true
			}
		}
		keep = append(keep, ix)
	}
	for _, w := range from {
		if _, ok := want[w.ID]; !ok || linked[w.ID] {
			continue
		}
		name := uniqueName(keep, w)
		keep = append(keep, config.Indexer{Name: name, URL: FeedURL(set.ProwlarrURL, w.ID), ProwlarrID: w.ID})
		linked[w.ID] = true
		res.Added = append(res.Added, name)
		changed = true
	}
	set.Indexers = keep
	return changed
}

// uniqueName is Prowlarr's name for an indexer, made different from the
// names the settings have if it clashes: seeding rules and past downloads
// follow an indexer by name.
func uniqueName(have []config.Indexer, w Indexer) string {
	base := strings.TrimSpace(w.Name)
	if base == "" {
		base = fmt.Sprintf("Prowlarr indexer %d", w.ID)
	}
	taken := func(n string) bool {
		for _, ix := range have {
			if strings.EqualFold(ix.Name, n) {
				return true
			}
		}
		return false
	}
	name := base
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s (%d)", base, i)
	}
	return name
}

// Every syncs soon after starting, then every interval.
func (s *Syncer) Every(ctx context.Context, interval time.Duration) {
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.Sync(ctx) // its failure is logged and shown in Settings
			timer.Reset(interval)
		}
	}
}

// linkedCount is how many of the settings' indexers come from Prowlarr.
func linkedCount(c *config.Config) int {
	n := 0
	for _, ix := range c.Indexers {
		if ix.ProwlarrID != 0 {
			n++
		}
	}
	return n
}

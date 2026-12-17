// Package lists keeps the library up to date with watchlists and lists on
// Trakt and TMDB. Whatever appears on one is added to the library, and with
// the list's want setting, downloaded. An entry is handled once: removed from
// the library, it is not added again.
package lists

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"unified/internal/config"
	"unified/internal/library"
	"unified/internal/store"
	"unified/internal/tmdb"
	"unified/internal/trakt"
)

// Interval is how often lists are synced while unified serves.
const Interval = 6 * time.Hour

// listEntry is a movie or show on a list.
type listEntry struct {
	Kind   string
	TMDBID int
	Title  string
}

// Normalize checks a list's kind and source and returns the source in
// the form it is stored in, so the same list is not added twice.
func Normalize(kind, source string) (string, error) {
	source = strings.TrimSpace(source)
	switch kind {
	case store.TraktWatchlist:
		if u, err := url.Parse(source); err == nil && u.Host != "" {
			// https://trakt.tv/users/someone/watchlist
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) >= 2 && parts[0] == "users" {
				source = parts[1]
			}
		}
		if source == "" || strings.Contains(source, "/") {
			return "", errors.New("give the Trakt user name, or the address of their watchlist")
		}
		return source, nil
	case store.TraktList:
		user, slug, err := trakt.ParseList(source)
		if err != nil {
			return "", err
		}
		return user + "/" + slug, nil
	case store.TMDBList:
		id := tmdbListID(source)
		if id == "" {
			return "", errors.New("give the TMDB list's number, or its address on themoviedb.org")
		}
		return id, nil
	}
	return "", fmt.Errorf("unknown list kind %q", kind)
}

var tmdbListPath = regexp.MustCompile(`(?:^|/list/)(\d+)`)

// tmdbListID returns the id in "8123", or in a list's address such as
// https://www.themoviedb.org/list/8123-best-films, "" when there is none.
func tmdbListID(source string) string {
	if u, err := url.Parse(source); err == nil && u.Host != "" {
		source = u.Path
	}
	if m := tmdbListPath.FindStringSubmatch(source); m != nil {
		return m[1]
	}
	return ""
}

// listEntries fetches what is on a list, and its name where the service
// gives one.
func listEntries(ctx context.Context, cfg *config.Config, l store.List) (name string, out []listEntry, err error) {
	switch l.Kind {
	case store.TraktWatchlist, store.TraktList:
		c := trakt.New(cfg.TraktClientID)
		var entries []trakt.Entry
		if l.Kind == store.TraktWatchlist {
			name = l.Source + "'s Trakt watchlist"
			entries, err = c.Watchlist(ctx, l.Source)
		} else {
			name = l.Source + " on Trakt"
			entries, err = c.List(ctx, l.Source)
		}
		for _, e := range entries {
			out = append(out, listEntry{e.Kind, e.TMDBID, e.Title})
		}
	case store.TMDBList:
		var entries []tmdb.ListEntry
		name, entries, err = tmdb.New(cfg.TMDBKey).List(l.Source)
		for _, e := range entries {
			out = append(out, listEntry{e.Kind, e.ID, e.Title})
		}
	default:
		err = fmt.Errorf("unknown list kind %q", l.Kind)
	}
	return name, out, err
}

// listWant decides what of a list's new movie or show is wanted.
func listWant(want string) func(season, episode int) bool {
	return func(season, _ int) bool {
		switch want {
		case store.WantAll:
			return true
		case store.WantFirst:
			return season <= 1 // a movie is season 0
		}
		return false
	}
}

// syncList adds the movies and shows that are new on a list to the library,
// and returns their titles. logf reports entries that could not be added.
func syncList(ctx context.Context, cfg *config.Config, st *store.Store, l store.List, warnf func(string, ...any)) ([]string, error) {
	_, entries, err := listEntries(ctx, cfg, l)
	if err != nil {
		if serr := st.ListSynced(l.ID, err.Error()); serr != nil {
			warnf("list %s: could not save that it failed: %v", l.Name, serr)
		}
		return nil, err
	}
	var added []string
	for _, e := range entries {
		if ctx.Err() != nil {
			return added, ctx.Err()
		}
		seen, err := st.Seen(l.ID, e.Kind, e.TMDBID)
		if err != nil {
			// Not knowing, it is left alone: it may have been removed.
			warnf("list %s: could not tell whether %s was handled before: %v", l.Name, e.Title, err)
			continue
		}
		if seen {
			continue
		}
		if st.MediaByTMDB(e.Kind, e.TMDBID) == 0 {
			pick, err := tmdb.New(cfg.TMDBKey).Details(e.Kind, e.TMDBID)
			if err != nil {
				warnf("list %s: could not look up %s: %v", l.Name, e.Title, err)
				continue // tried again on the next sync
			}
			id, _, _, err := library.Add(cfg, st, e.Kind, pick, "", listWant(l.Want))
			if err != nil {
				warnf("list %s: could not add %s: %v", l.Name, pick.Title, err)
				continue
			}
			title := pick.Title
			if m, err := st.Media(id); err == nil {
				title = library.Describe(m, nil)
			}
			if err := st.AddEvent(store.EventAdded, id, title, "from "+l.Name); err != nil {
				warnf("list %s: could not add to the history: %v", l.Name, err)
			}
			added = append(added, title)
		}
		if err := st.MarkSeen(l.ID, e.Kind, e.TMDBID); err != nil {
			return added, err
		}
	}
	return added, st.ListSynced(l.ID, "")
}

// Runner is the part of the download loop that lists report to.
type Runner interface {
	Logf(format string, args ...any)
	Warnf(format string, args ...any)
	// Wake has the loop search for what was added at once.
	Wake()
}

// Syncer syncs the lists, one sync at a time.
type Syncer struct {
	cfg func() *config.Config
	st  *store.Store
	run Runner
	mu  sync.Mutex
}

func New(cfg func() *config.Config, st *store.Store, run Runner) *Syncer {
	return &Syncer{cfg: cfg, st: st, run: run}
}

// Fetch reads a list as it is now, for its name and how many movies and
// shows are on it. Nothing is added.
func (s *Syncer) Fetch(ctx context.Context, l store.List) (name string, entries int, err error) {
	name, es, err := listEntries(ctx, s.cfg(), l)
	return name, len(es), err
}

// Sync syncs one list and returns the titles it added, waking the loop when
// there are some.
func (s *Syncer) Sync(ctx context.Context, l store.List) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	added, err := s.syncOne(ctx, l)
	if len(added) > 0 {
		s.run.Wake()
	}
	return added, err
}

func (s *Syncer) syncOne(ctx context.Context, l store.List) ([]string, error) {
	added, err := syncList(ctx, s.cfg(), s.st, l, s.run.Warnf)
	if len(added) > 0 {
		s.run.Logf("added %s from %s", strings.Join(added, ", "), l.Name)
	}
	return added, err
}

// SyncAll syncs every list, and has the runner search for what was added.
func (s *Syncer) SyncAll(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lists, err := s.st.Lists()
	if err != nil {
		s.run.Warnf("could not read the lists: %v", err)
		return
	}
	total := 0
	for _, l := range lists {
		added, err := s.syncOne(ctx, l)
		if err != nil {
			s.run.Warnf("could not sync %s: %v", l.Name, err)
		}
		total += len(added)
	}
	if total > 0 {
		s.run.Wake()
	}
}

// Every syncs the lists soon after starting, then every interval.
func (s *Syncer) Every(ctx context.Context, interval time.Duration) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.SyncAll(ctx)
			timer.Reset(interval)
		}
	}
}

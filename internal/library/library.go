// Package library is what the command line, the download loop and the web
// API share about the library: adding movies and shows, numbering their
// episodes as releases do, searching the indexers, telling what quality a
// file is, and taking in what is already in the library folders.
package library

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"unified/internal/config"
	"unified/internal/release"
	"unified/internal/store"
	"unified/internal/tmdb"
	"unified/internal/torznab"
	"unified/internal/xem"
)

// Add stores a TMDB result and, for a show, its episodes. want
// decides which items are wanted; a movie is asked about season 0, episode 0.
// Add adds a movie or show, or refreshes one in the library, with
// what of it is wanted. A profile other than "" is given it before anything
// is wanted, so nothing is grabbed under another.
func Add(cfg *config.Config, st *store.Store, kind string, pick tmdb.Result, profile string, want func(season, episode int) bool) (id int64, total, wanted int, err error) {
	id, err = st.AddMedia(store.Media{
		Kind: kind, TMDBID: pick.ID, Title: pick.Title, Year: pick.Year,
		Poster: pick.Poster, Overview: pick.Overview, Profile: profile,
	})
	if err != nil {
		return 0, 0, 0, err
	}
	if profile != "" {
		if err := st.SetProfile(id, profile); err != nil {
			return id, 0, 0, err
		}
	}
	if kind == "movie" {
		w := want(0, 0)
		if w {
			wanted = 1
		}
		if err := st.UpsertItem(id, 0, 0, pick.Title, "", w); err != nil {
			return id, 1, wanted, err
		}
		if err := storeRuntimes(cfg, st, id, kind, pick.ID, nil); err != nil {
			slog.Warn(fmt.Sprintf("could not look up the runtime of %s: %v", pick.Title, err))
		}
		if m, err := st.Media(id); err == nil {
			// Without them the movie is searched by its title.
			if err := RefreshIDs(cfg, st, m); err != nil {
				slog.Warn(fmt.Sprintf("could not look up the ids of %s: %v", m.Title, err))
			}
		}
		return id, 1, wanted, nil
	}
	episodes, err := tmdb.New(cfg.TMDBKey).Episodes(pick.ID)
	if err != nil {
		return id, 0, 0, err
	}
	for _, e := range episodes {
		w := want(e.Season, e.Number)
		if w {
			wanted++
		}
		if err := st.UpsertItem(id, e.Season, e.Number, e.Title, e.AirDate, w); err != nil {
			return id, 0, 0, err
		}
	}
	if err := storeRuntimes(cfg, st, id, kind, pick.ID, episodes); err != nil {
		slog.Warn(fmt.Sprintf("could not look up the runtime of %s: %v", pick.Title, err))
	}
	if m, err := st.Media(id); err == nil {
		// Without it the show is searched by TMDB's numbering, which is
		// right for most shows, so a failed lookup is not fatal.
		if err := RefreshScene(cfg, st, m); err != nil {
			slog.Warn(fmt.Sprintf("could not look up scene numbering for %s: %v", m.Title, err))
		}
	}
	return id, len(episodes), wanted, nil
}

// RefreshRuntimes looks up the runtime of a movie, or of a show and its
// episodes, which releases are limited in size by, and stores them.
func RefreshRuntimes(cfg *config.Config, st *store.Store, m store.Media) error {
	var episodes []tmdb.Episode
	if m.IsShow() {
		var err error
		if episodes, err = tmdb.New(cfg.TMDBKey).Episodes(m.TMDBID); err != nil {
			return err
		}
	}
	return storeRuntimes(cfg, st, m.ID, m.Kind, m.TMDBID, episodes)
}

// storeRuntimes stores the runtime TMDB gives a movie, or for a show the one
// it gives its episodes in general and those of the episodes given. Episodes
// have their own where TMDB knows it, which varies in a show with specials
// or double episodes; the general one is for the rest.
func storeRuntimes(cfg *config.Config, st *store.Store, id int64, kind string, tmdbID int, episodes []tmdb.Episode) error {
	byEpisode := map[[2]int]int{}
	for _, e := range episodes {
		byEpisode[[2]int{e.Season, e.Number}] = e.Runtime
	}
	t, err := tmdb.New(cfg.TMDBKey).Title(kind, tmdbID)
	if err != nil {
		// The episodes' own runtimes are still worth keeping.
		if len(byEpisode) > 0 {
			if serr := st.SetRuntimes(id, 0, byEpisode); serr != nil {
				return serr
			}
		}
		return err
	}
	return st.SetRuntimes(id, t.RuntimeMinutes(), byEpisode)
}

// RefreshIDs looks up a movie's or show's ids on TheTVDB and IMDb, which
// indexers can be searched by, and stores them.
func RefreshIDs(cfg *config.Config, st *store.Store, m store.Media) error {
	_, err := refreshIDs(cfg, st, m)
	return err
}

func refreshIDs(cfg *config.Config, st *store.Store, m store.Media) (tmdb.IDs, error) {
	ids, err := tmdb.New(cfg.TMDBKey).ExternalIDs(m.Kind, m.TMDBID)
	if err != nil {
		return ids, err
	}
	if ids.TVDB != m.TVDBID || ids.IMDB != m.IMDBID {
		err = st.SetExternalIDs(m.ID, ids.TVDB, ids.IMDB)
	}
	return ids, err
}

// RefreshScene looks up a show's ids, and on TheXEM how releases name it
// and number its episodes, and stores them. Most shows have no entry there
// and keep TMDB's numbering.
func RefreshScene(cfg *config.Config, st *store.Store, m store.Media) error {
	ids, err := refreshIDs(cfg, st, m)
	tvdb := ids.TVDB
	if err != nil || tvdb == 0 {
		return err
	}
	x := xem.New()
	maps, err := x.Map(tvdb)
	if err != nil {
		return err
	}
	names, err := x.Names(tvdb)
	if err != nil {
		return err
	}
	items, err := st.Items(m.ID)
	if err != nil {
		return err
	}
	scene, tvdbNumbers, absolute := SceneNumbers(items, maps)
	return st.SetScene(m.ID, names, scene, tvdbNumbers, absolute)
}

// SceneNumbers matches a show's TMDB episodes to TheXEM's mapping, and
// returns for those numbered otherwise the numbering releases use (scene)
// and TheTVDB's, and for those it has one the scene's absolute number,
// keyed by TMDB season and episode. The mapping's episodes
// are matched by TVDB numbering when TMDB has the same, else by their order
// in the whole show (absolute numbering), as TMDB often keeps anime in one
// long season that TVDB splits.
func SceneNumbers(items []store.Item, maps []xem.Mapping) (scene, tvdb map[[2]int][2]int, absolute map[[2]int]int) {
	tmdbHas := map[[2]int]bool{}
	for _, it := range items {
		tmdbHas[[2]int{it.Season, it.Episode}] = true
	}
	byTVDB := map[[2]int]xem.Mapping{}
	byAbsolute := map[int]xem.Mapping{}
	sameNumbering := true
	for _, mp := range maps {
		k := [2]int{mp.TVDB.Season, mp.TVDB.Episode}
		if k[0] == 0 {
			continue // specials
		}
		byTVDB[k] = mp
		if mp.TVDB.Absolute > 0 {
			byAbsolute[mp.TVDB.Absolute] = mp
		}
		sameNumbering = sameNumbering && tmdbHas[k]
	}

	scene, tvdb, absolute = map[[2]int][2]int{}, map[[2]int][2]int{}, map[[2]int]int{}
	place := 0
	for _, it := range items { // ordered by season and episode
		if it.Season == 0 {
			continue
		}
		place++
		k := [2]int{it.Season, it.Episode}
		mp, ok := byTVDB[k]
		if !sameNumbering {
			mp, ok = byAbsolute[place]
		}
		if !ok {
			continue
		}
		if s := mp.Scene; s.Episode > 0 && (s.Season != it.Season || s.Episode != it.Episode) {
			scene[k] = [2]int{s.Season, s.Episode}
		}
		if t := mp.TVDB; t.Episode > 0 && (t.Season != it.Season || t.Episode != it.Episode) {
			tvdb[k] = [2]int{t.Season, t.Episode}
		}
		if mp.Scene.Absolute > 0 {
			absolute[k] = mp.Scene.Absolute
		}
	}
	return scene, tvdb, absolute
}

// Absolute is the absolute number releases give an episode, by its scene
// season and episode, as fansubs of anime number them ("Show - 28"); 0 for
// a special or an episode not among items. It is TheXEM's where it has one,
// else the episode's place in the show, counted on from the last one TheXEM
// numbered.
func Absolute(items []store.Item, season, episode int) int {
	place, base := 0, 0        // base: the last TheXEM number less its place
	for _, it := range items { // ordered by season and episode
		if it.Season == 0 {
			continue
		}
		place++
		if it.SceneAbsolute > 0 {
			base = it.SceneAbsolute - place
		}
		if s, e := it.Scene(); s == season && e == episode {
			return place + base
		}
	}
	return 0
}

// WantFor describes what to search for: a movie, one episode, or with
// episode 0 a whole season. Season and episode are TMDB's numbers. Searches
// use the scene numbering, so for a season that is the scene season the
// TMDB season starts in.
func WantFor(st *store.Store, m store.Media, season, episode int) (release.Want, error) {
	if !m.IsShow() {
		return SceneWant(m, nil, 0, 0), nil
	}
	items, err := st.Items(m.ID)
	if err != nil {
		return release.Want{}, err
	}
	// The season and episode are as the web UI shows them, in TheTVDB's
	// numbering.
	sceneSeason, sceneEpisode := season, episode
	for _, it := range items {
		if s, e := it.TVDB(); s == season && (episode == 0 || e == episode) {
			sceneSeason, sceneEpisode = it.Scene()
			break
		}
	}
	if episode == 0 {
		sceneEpisode = 0
	}
	return SceneWant(m, items, sceneSeason, sceneEpisode), nil
}

// SceneWant is WantFor in scene numbering, given all of the show's items.
func SceneWant(m store.Media, items []store.Item, season, episode int) release.Want {
	w := release.Want{
		Title: m.Title, Aliases: m.Aliases, Year: m.Year, Show: m.IsShow(),
		Season: season, Episode: episode, Count: 1,
		TMDBID: m.TMDBID, TVDBID: m.TVDBID, IMDBID: m.IMDBID,
	}
	if !m.IsShow() {
		w.Runtime = m.Runtime
	}
	if m.IsShow() && episode > 0 {
		w.Absolute = Absolute(items, season, episode)
	}
	if m.IsShow() {
		// A pack is as long as its episodes together; an episode with no
		// runtime of its own is as long as the show's others in general.
		w.Runtime = 0
		for _, it := range items {
			s, e := it.Scene()
			if s != season || (episode > 0 && e != episode) {
				continue
			}
			if it.Runtime > 0 {
				w.Runtime += it.Runtime
			} else if m.Runtime > 0 {
				w.Runtime += m.Runtime
			} else {
				w.Runtime = 0 // not all known: no limit by runtime
				break
			}
		}
	}
	if m.IsShow() && episode == 0 {
		w.Count = 0
		for _, it := range items {
			if s, _ := it.Scene(); s == season {
				w.Count++
			}
		}
	}
	return w
}

// Found is what one indexer answered a search with.
type Found struct {
	Indexer config.Indexer
	// Releases are what it found, also when it failed part of the way.
	Releases []torznab.Release
	// Answered is whether it answered at least one request.
	Answered bool
	// Err is why it failed, if it did; Until is when it is asked again.
	Err   error
	Until time.Time
	// Took is how long it took to answer, or to fail.
	Took time.Duration
}

// SearchEach asks each of the indexers for w, all at the same time, and
// calls done with what each answers as it does, one call at a time and in
// the order they answer. Done may therefore use what it likes without a
// lock, but it should be quick, as it holds the others' answers back. The
// indexer's own queries are asked one at a time, as some sites limit how
// fast they may be asked. An indexer that fails is recorded in health, but
// not when ctx is done, as then it was not the indexer's fault. It returns
// when every indexer has answered, or ctx is done.
func SearchEach(ctx context.Context, indexers []config.Indexer, w release.Want, health *IndexerHealth, done func(i int, f Found)) {
	category := torznab.Movies
	if w.Show {
		category = torznab.TV
	}
	ids := torznab.IDs{TMDB: w.TMDBID, TVDB: w.TVDBID, IMDB: w.IMDBID, Season: w.Season, Episode: w.Episode}
	var (
		wg sync.WaitGroup
		mu sync.Mutex // one done at a time
	)
	for i, ix := range indexers {
		wg.Go(func() {
			start := time.Now()
			f := searchIndexer(ctx, ix, w, ids, category)
			f.Took = time.Since(start)
			if f.Err != nil && ctx.Err() == nil {
				f.Until = health.Fail(ix.Name, f.Err)
			}
			mu.Lock()
			defer mu.Unlock()
			done(i, f)
		})
	}
	wg.Wait()
}

// searchIndexer asks one indexer. By its ids if it can be searched by w's,
// and by w's titles only when that finds nothing, as when the indexer
// doesn't know the ids; and by its titles and the episode's absolute number
// only when that finds nothing either.
func searchIndexer(ctx context.Context, ix config.Indexer, w release.Want, ids torznab.IDs, category int) (f Found) {
	f.Indexer = ix
	rels, byID, err := torznab.SearchByID(ctx, ix, ids, category)
	if err != nil {
		f.Err = err
		return f
	}
	if byID {
		f.Answered = true
		if len(rels) > 0 {
			f.Releases = rels
			return f
		}
	}
	// By absolute number last, as fansubs of anime are named.
	for i, queries := range [][]string{w.Queries(), w.AbsoluteQueries()} {
		found := 0
		for _, q := range queries {
			rels, err := torznab.Search(ctx, ix, q, category)
			if err != nil {
				f.Err = err
				return f
			}
			f.Answered = true
			found += len(rels)
			f.Releases = append(f.Releases, rels...)
		}
		if found > 0 || i > 0 {
			break
		}
	}
	return f
}

// Search searches every indexer for w, all at the same time (see
// SearchEach), and reports whether any of them answered. The releases are in
// the order of the indexers, whichever answers first. Indexers that health
// says are down are skipped, and those that fail are recorded there.
// Warnf is told of each failure, one at a time.
func Search(ctx context.Context, cfg *config.Config, w release.Want, warnf func(string, ...any), health *IndexerHealth) (all []torznab.Release, answered bool) {
	var asking []config.Indexer
	for _, ix := range cfg.Indexers {
		if _, down := health.Down(ix.Name); !down {
			asking = append(asking, ix)
		}
	}
	found := make([]Found, len(asking))
	SearchEach(ctx, asking, w, health, func(i int, f Found) {
		found[i] = f
		if f.Err == nil {
			return
		}
		if health != nil {
			warnf("  indexer error: %v (not asking it again until %s)", f.Err, f.Until.Format("15:04"))
		} else {
			warnf("  indexer error: %v", f.Err)
		}
	})
	for _, f := range found {
		answered = answered || f.Answered
		all = append(all, f.Releases...)
	}
	return all, answered
}

func Clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Describe names a movie, or some episodes of a show: "Severance S02E03 -
// Who Is Alive?", "Severance season 2 (10 episodes)".
func Describe(m store.Media, items []store.Item) string {
	title := m.Title
	if m.Year > 0 {
		title = fmt.Sprintf("%s (%d)", m.Title, m.Year)
	}
	if !m.IsShow() || len(items) == 0 {
		return title
	}
	if len(items) == 1 {
		it := items[0]
		s := fmt.Sprintf("%s S%02dE%02d", m.Title, it.Season, it.Episode)
		if it.Title != "" {
			s += " - " + it.Title
		}
		return s
	}
	for _, it := range items[1:] {
		if it.Season != items[0].Season {
			return fmt.Sprintf("%s (%d episodes)", m.Title, len(items))
		}
	}
	return fmt.Sprintf("%s season %d (%d episodes)", m.Title, items[0].Season, len(items))
}

// DescribePart names some episodes of a season of count episodes, as those
// a season pack is grabbed for: "Severance season 2 (7 of 10 episodes)".
// With all of the season, or episodes of more than one, it is Describe's.
func DescribePart(m store.Media, items []store.Item, count int) string {
	s := Describe(m, items)
	if !m.IsShow() || len(items) < 2 || len(items) >= count {
		return s
	}
	for _, it := range items[1:] {
		if it.Season != items[0].Season {
			return s
		}
	}
	return fmt.Sprintf("%s season %d (%d of %d episodes)", m.Title, items[0].Season, len(items), count)
}

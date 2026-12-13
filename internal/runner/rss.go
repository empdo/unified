package runner

// Indexers' RSS feeds: every few minutes unified reads each indexer's newest
// releases, one request each, and grabs from them what is wanted, rather
// than searching for every wanted item. Searching is left for catching up,
// less often. A PROPER or REPACK of something downloaded lately, the same
// release fixed, replaces it.

import (
	"context"
	"strings"
	"time"

	"unified/internal/config"
	"unified/internal/library"
	"unified/internal/release"
	"unified/internal/store"
	"unified/internal/torznab"
)

const (
	// Feeds are short (some indexers give only their 20 newest releases),
	// so they are read often: each is one request.
	rssInterval = 5 * time.Minute
	// How long after a download finished a PROPER of it still replaces it.
	properWindow = 14 * 24 * time.Hour
)

// feed is the releases an RSS check read, each parsed once.
type feed struct {
	rels   []torznab.Release
	parsed []release.Info
}

// matching are the feed's releases whose title is what w wants, for the
// ranking to judge the rest by.
func (f feed) matching(w release.Want) []torznab.Release {
	var out []torznab.Release
	for i, in := range f.parsed {
		if release.Matches(w, in) {
			out = append(out, f.rels[i])
		}
	}
	return out
}

// checkRSS reads the indexers' newest releases and grabs from them what is
// wanted, and PROPERs of what was downloaded lately, all at once in the
// calling goroutine. The loop instead fetches the feeds in the background
// and reads them when they arrive (see readFeeds).
func (r *Runner) checkRSS() {
	c := r.cfg()
	if len(c.Indexers) == 0 || !r.checkDisk() {
		return
	}
	r.readFeeds(r.fetchFeeds(r.ctx, c.Indexers))
}

// feedPart is one indexer's feed, as fetched.
type feedPart struct {
	indexer string
	rels    []torznab.Release
}

// fetchFeeds asks each indexer that is not failing for its newest releases.
// It touches nothing of the loop's, so it can run in another goroutine.
func (r *Runner) fetchFeeds(ctx context.Context, indexers []config.Indexer) []feedPart {
	var out []feedPart
	for _, ix := range indexers {
		if _, down := r.indexers.Down(ix.Name); down {
			continue
		}
		rels, err := torznab.Recent(ctx, ix)
		if err != nil {
			until := r.indexers.Fail(ix.Name, err)
			r.Warnf("rss: %v (not asking it again until %s)", err, until.Format("15:04"))
			continue
		}
		out = append(out, feedPart{ix.Name, rels})
	}
	return out
}

// readFeeds grabs what is wanted from feeds fetched; only the loop runs it.
func (r *Runner) readFeeds(parts []feedPart) {
	var f feed
	for _, p := range parts {
		r.noteFeedGap(p.indexer, p.rels)
		f.rels = append(f.rels, p.rels...)
	}
	for _, rel := range f.rels {
		f.parsed = append(f.parsed, release.Parse(rel.Title))
	}
	if len(f.rels) == 0 {
		return
	}
	if err := r.grabFromFeed(f); err != nil {
		r.Warnf("rss: %v", err)
	}
	if err := r.replaceWithPropers(f); err != nil {
		r.Warnf("rss: %v", err)
	}
}

// grabFromFeed grabs what is wanted from a feed: a movie, a season pack
// for the wanted episodes of a season, as a search would look for (see
// packFor), else episodes.
func (r *Runner) grabFromFeed(f feed) error {
	wanted, err := r.st.WantedItems()
	if err != nil {
		return err
	}
	for _, g := range bySeason(r.settleUpgrades(r.notHeld(wanted))) {
		items, err := r.stillWanted(g.items)
		if err != nil || len(items) == 0 {
			continue
		}
		m, err := r.st.Media(g.media)
		if err != nil {
			continue
		}
		try := func(items []store.Item, w release.Want) bool {
			w.Have = library.HaveOf(r.st, items)
			rels := f.matching(w)
			if len(rels) == 0 {
				return false
			}
			ok, _ := r.grabFrom(m, items, w, rels, true)
			if ok {
				r.Logf("  (from the RSS feeds)")
				r.setSearch(items, "", "")
			}
			return ok
		}
		if !m.IsShow() {
			try(items, library.SceneWant(m, nil, 0, 0))
			continue
		}
		all, err := r.st.Items(m.ID)
		if err != nil {
			continue
		}
		if pack, ok := r.packFor(m, all, items, g.season); ok && try(items, pack) {
			continue
		}
		for _, it := range items {
			if still, _ := r.stillWanted([]store.Item{it}); len(still) == 0 {
				continue
			}
			season, episode := it.Scene()
			try([]store.Item{it}, library.SceneWant(m, all, season, episode))
		}
	}
	return nil
}

// replaceWithPropers grabs a PROPER or REPACK, from the same group in the
// same resolution and source, of a download finished lately whose items are
// all in the library. Importing it replaces their files.
func (r *Runner) replaceWithPropers(f feed) error {
	dls, err := r.st.FinishedSince(time.Now().Add(-properWindow))
	if err != nil {
		return err
	}
	for _, dl := range dls {
		if dl.State != store.Done || dl.FinishedAt.IsZero() || time.Since(dl.FinishedAt) > properWindow {
			continue
		}
		orig := release.Parse(dl.Name)
		if orig.Group == "" {
			continue
		}
		var fixes []torznab.Release
		for i, in := range f.parsed {
			if in.Proper && f.rels[i].Title != dl.Name && strings.EqualFold(in.Group, orig.Group) &&
				strings.EqualFold(in.Resolution, orig.Resolution) && strings.EqualFold(in.Source, orig.Source) {
				fixes = append(fixes, f.rels[i])
			}
		}
		if len(fixes) == 0 {
			continue
		}
		items, err := r.st.ItemsOfDownload(dl.ID)
		if err != nil || len(items) == 0 {
			continue
		}
		inLibrary := true
		for _, it := range items {
			inLibrary = inLibrary && it.State == store.Imported && it.Path != ""
		}
		if !inLibrary {
			continue
		}
		m, err := r.st.Media(items[0].MediaID)
		if err != nil {
			continue
		}
		w := library.SceneWant(m, nil, 0, 0)
		if m.IsShow() {
			all, err := r.st.Items(m.ID)
			if err != nil {
				continue
			}
			season, episode := items[0].Scene()
			if len(items) > 1 {
				episode = 0 // a season pack
			}
			w = library.SceneWant(m, all, season, episode)
		}
		if ok, _ := r.grabFrom(m, items, w, fixes, true); ok {
			r.Logf("  (a fixed release of %s, which it replaces)", dl.Name)
		}
	}
	return nil
}

// noteFeedGap remembers what an indexer's feed held, and says when none of
// it is left in the next: more was published in between than the feed
// holds, and some of it was not seen. The regular search finds what is
// wanted of that later. Said at most once an hour per indexer.
func (r *Runner) noteFeedGap(indexer string, rels []torznab.Release) {
	if r.feedSeen == nil {
		r.feedSeen, r.feedGapSaid = map[string]map[string]bool{}, map[string]time.Time{}
	}
	prev, now := r.feedSeen[indexer], map[string]bool{}
	overlap := false
	for _, rel := range rels {
		now[rel.Title] = true
		overlap = overlap || prev[rel.Title]
	}
	if len(prev) > 0 && len(rels) > 0 && !overlap && time.Since(r.feedGapSaid[indexer]) > time.Hour {
		r.feedGapSaid[indexer] = time.Now()
		r.Logf("rss: %s published more than its feed holds (%d) since the last look; the regular search finds what was missed",
			indexer, len(rels))
	}
	r.feedSeen[indexer] = now
}

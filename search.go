package main

// Searching the indexers for wanted items and grabbing the best release.

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"unified/internal/engine"
	"unified/internal/release"
	"unified/internal/store"
	"unified/internal/torznab"
)

func (r *runner) grabByHand(g grabRequest, up bool) {
	if !up {
		g.reply <- errors.New("the VPN is down, torrents are paused")
		return
	}
	dl, err := r.start(g.items, g.title, g.link, 0)
	if err == nil {
		r.logf("grabbed [%d] %s (chosen by hand)", dl.ID, dl.Name)
		r.recordDownload(store.EventGrabbed, dl.ID, dl.Name+" (chosen by hand)")
	}
	g.reply <- err
}

// serveRequests handles grabs and removals asked for from the web UI, so
// they need not wait for a whole search round. It does not block.
func (r *runner) serveRequests() {
	for {
		select {
		case g := <-r.grabs:
			r.grabByHand(g, true) // a search round only runs while the VPN is up
		case req := <-r.removes:
			req.reply <- r.remove(req)
		default:
			return
		}
	}
}

// stillWanted returns the items that are still wanted, which a request
// served during a search round may have changed.
func (r *runner) stillWanted(items []store.Item) ([]store.Item, error) {
	var out []store.Item
	for _, it := range items {
		cur, err := r.st.Item(it.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue // removed from the library
		}
		if err != nil {
			return nil, err
		}
		if cur.State == store.Wanted {
			out = append(out, cur)
		} else {
			r.setSearch([]store.Item{it}, "", "")
		}
	}
	return out, nil
}

// refreshScenes updates the scene numbering of every show, which changes as
// new seasons air and TheXEM's mappings are filled in.
func (r *runner) refreshScenes() {
	if r.cfg().TMDBKey == "" {
		return
	}
	media, err := r.st.AllMedia()
	if err != nil {
		r.logf("could not list the library: %v", err)
		return
	}
	for _, m := range media {
		if !m.IsShow() || r.ctx.Err() != nil {
			continue
		}
		if err := refreshScene(r.cfg(), r.st, m); err != nil {
			r.logf("could not look up scene numbering for %s: %v", m.Title, err)
		}
	}
}

// searchPause is the wait after each search; tests make it 0.
var searchPause = time.Second

// itemGroup is wanted items searched for together: a movie, or the
// episodes of one season of a show (by the numbering releases use).
type itemGroup struct {
	media  int64
	season int
	items  []store.Item
}

// bySeason groups items by movie and season, in the order they come.
func bySeason(items []store.Item) []itemGroup {
	var out []itemGroup
	at := map[[2]int64]int{}
	for _, it := range items {
		season, _ := it.Scene()
		k := [2]int64{it.MediaID, int64(season)}
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, itemGroup{media: it.MediaID, season: season})
		}
		out[i].items = append(out[i].items, it)
	}
	return out
}

// grabWanted searches for every wanted item. A scene season that is wanted
// in full is tried as a season pack first, then episode by episode.
func (r *runner) grabWanted() error {
	wanted, err := r.st.WantedItems()
	if err != nil {
		return err
	}
	wanted = r.settleUpgrades(wanted)
	if len(wanted) > 0 && len(r.cfg().Indexers) == 0 {
		r.logf("%d items wanted, but no indexers are configured", len(wanted))
		r.setSearch(wanted, "notFound", "No indexers are set up")
		return nil
	}
	if len(wanted) > 0 && !r.checkDisk() {
		r.logf("%d items wanted, but disk space is low; not searching", len(wanted))
		r.setSearch(wanted, "notFound", "Low on disk space")
		return nil
	}
	var searchable []store.Item
	for _, it := range wanted {
		if !r.exhausted[it.ID] {
			searchable = append(searchable, it)
			r.setSearch([]store.Item{it}, "queued", "")
		}
	}
	groups := bySeason(searchable)
	// Whatever was not reached, as when unified stops, is not waiting.
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for id, s := range r.searches {
			if s.State == "queued" || s.State == "searching" {
				delete(r.searches, id)
			}
		}
	}()

	var names []string
	for _, ix := range r.cfg().Indexers {
		names = append(names, ix.Name)
	}
	for i, g := range groups {
		r.serveRequests()
		items, err := r.stillWanted(g.items)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			continue
		}
		// With every indexer failing, the rest wait until one is back.
		if until, down := r.indexers.allDown(names); down {
			var rest []store.Item
			for _, g := range groups[i:] {
				rest = append(rest, g.items...)
			}
			r.logf("no indexer can be searched until %s; %d items wait until then", until.Format("15:04"), len(rest))
			r.setSearch(rest, "notFound", "Indexers unavailable until "+until.Format("15:04"))
			time.AfterFunc(time.Until(until)+5*time.Second, r.Wake)
			return nil
		}
		m, err := r.st.Media(g.media)
		if err != nil {
			return err
		}
		if !m.IsShow() {
			w := sceneWant(m, nil, 0, 0)
			w.Have = haveResolution(r.st, items)
			if !r.grab(m, items, w) {
				r.exhausted[items[0].ID] = true
			}
			continue
		}
		all, err := r.st.Items(m.ID)
		if err != nil {
			return err
		}
		pack := sceneWant(m, all, g.season, 0)
		pack.Have = haveResolution(r.st, items)
		if len(items) > 1 && len(items) == pack.Count {
			if r.grab(m, items, pack) {
				continue
			}
			// No season pack; the episodes are searched one by one.
			r.setSearch(items, "queued", "")
		}
		for _, it := range items {
			r.serveRequests()
			if still, err := r.stillWanted([]store.Item{it}); err != nil {
				return err
			} else if len(still) == 0 {
				continue
			}
			season, episode := it.Scene()
			w := sceneWant(m, all, season, episode)
			w.Have = haveResolution(r.st, []store.Item{it})
			if !r.grab(m, []store.Item{it}, w) {
				r.exhausted[it.ID] = true
			}
		}
	}
	return nil
}

// grab searches for w and starts the best release that can be added.
func (r *runner) grab(m store.Media, items []store.Item, w release.Want) (ok bool) {
	if r.ctx.Err() != nil {
		return false
	}
	r.setSearch(items, "searching", "")
	r.mu.Lock()
	r.searching = &SearchView{MediaID: m.ID, Label: describe(m, items)}
	r.mu.Unlock()
	note := "No acceptable release found"
	defer func() {
		r.mu.Lock()
		r.searching = nil
		r.mu.Unlock()
		if ok {
			r.setSearch(items, "", "")
		} else {
			r.setSearch(items, "notFound", note)
		}
	}()
	r.logf("searching: %s", w.Query())
	rels, answered := searchAll(r.ctx, r.cfg(), w, r.logf, &r.indexers)
	time.Sleep(searchPause) // go easy on the indexers
	if !answered {
		note = "No indexer could be searched"
		r.logf("  no indexer could be searched")
		return false
	}
	ok, note = r.grabFrom(m, items, w, rels, false)
	return ok
}

// grabFrom starts the best release among rels for items, and says why when
// none would do. Quiet, it logs only what it grabs, as for the releases of
// an RSS feed, which most items are not among.
func (r *runner) grabFrom(m store.Media, items []store.Item, w release.Want, rels []torznab.Release, quiet bool) (bool, string) {
	note := "No acceptable release found"
	logf := r.logf
	if quiet {
		logf = func(string, ...any) {}
	}
	cands := release.Rank(r.cfg().QualityFor(m.Profile), w, rels, r.st.Blocked)

	ids := make([]int64, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	attempts, tooBig, full := 0, 0, false
	for _, c := range cands {
		if c.Reject != "" || attempts == maxAttempts {
			break
		}
		if ok, why := r.fits(c.Size); !ok {
			tooBig++
			full = full || why == "folder"
			continue
		}
		attempts++
		dl, err := r.start(ids, c.Title, c.Link, c.Size)
		if err != nil {
			logf("  skipping %s: %v", c.Title, err)
			continue
		}
		r.logf("  grabbed [%d] %s (%s, %d seeders)", dl.ID, c.Title, engine.Size(c.Size), c.Seeders)
		r.record(store.EventGrabbed, m.ID, describe(m, items),
			fmt.Sprintf("%s (%s, %d seeders, from %s)", c.Title, engine.Size(c.Size), c.Seeders, c.Indexer))
		return true, ""
	}
	if tooBig > 0 && full {
		note = "The download folder is full"
		logf("  %d acceptable releases don't fit in the download folder's %s", tooBig, engine.Size(int64(r.downloadLimit())))
	} else if tooBig > 0 {
		note = "Releases found would leave too little free space"
		logf("  %d acceptable releases would leave less than %s free", tooBig, engine.Size(int64(r.minFree())))
	} else {
		logf("  no acceptable release found")
	}
	return false, note
}

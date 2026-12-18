package runner

// Searching the indexers for wanted items and grabbing the best release.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"unified/internal/engine"
	"unified/internal/library"
	"unified/internal/release"
	"unified/internal/store"
	"unified/internal/torznab"
)

func (r *Runner) grabByHand(g grabRequest, up bool) {
	if !up {
		g.reply <- errors.New("the VPN is down, torrents are paused")
		return
	}
	// The page checked the items when it asked, but a search round, or
	// someone else, may have grabbed for them since: what is downloading now
	// is left out, as the page leaves it out.
	ids, err := r.notDownloading(g.items)
	if err != nil {
		g.reply <- err
		return
	}
	if len(ids) == 0 {
		g.reply <- store.ErrItemDownloading
		return
	}
	dl, err := r.start(ids, g.title, g.link, g.indexer, 0, true)
	if err == nil {
		r.Logf("grabbed [%d] %s (chosen by hand)", dl.ID, dl.Name)
		r.recordDownload(store.EventGrabbed, dl.ID, dl.Name+" (chosen by hand)")
	}
	g.reply <- err
}

// notDownloading returns those of ids that are in the library and not
// downloading.
func (r *Runner) notDownloading(ids []int64) ([]int64, error) {
	var out []int64
	for _, id := range ids {
		it, err := r.st.Item(id)
		if errors.Is(err, sql.ErrNoRows) {
			continue // removed from the library
		}
		if err != nil {
			return nil, err
		}
		if it.State != store.Downloading {
			out = append(out, id)
		}
	}
	return out, nil
}

// stillWanted returns the items that are still wanted, which a request or
// an RSS grab during a search round may have changed.
func (r *Runner) stillWanted(items []store.Item) ([]store.Item, error) {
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
// new seasons air and TheXEM's mappings are filled in, and looks up the ids
// of movies added before ids were kept, and the runtimes of those added
// before they were. It stops early when ctx ends.
func (r *Runner) refreshScenes(ctx context.Context) {
	if r.cfg().TMDBKey == "" {
		return
	}
	media, err := r.st.AllMedia()
	if err != nil {
		r.Warnf("could not list the library: %v", err)
		return
	}
	for _, m := range media {
		if ctx.Err() != nil {
			return
		}
		if m.Runtime == 0 {
			if err := library.RefreshRuntimes(r.cfg(), r.st, m); err != nil {
				r.Warnf("could not look up the runtime of %s: %v", m.Title, err)
			}
		}
		if !m.IsShow() {
			if m.IMDBID == "" {
				if err := library.RefreshIDs(r.cfg(), r.st, m); err != nil {
					r.Warnf("could not look up the ids of %s: %v", m.Title, err)
				}
			}
			continue
		}
		if err := library.RefreshScene(r.cfg(), r.st, m); err != nil {
			r.Warnf("could not look up scene numbering for %s: %v", m.Title, err)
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

// A search round looks for every wanted item that was not searched in vain
// since the last retry. The loop plans it and hands the searches, one at a
// time, to a worker goroutine, since asking the indexers can take minutes
// over a round; meanwhile the loop keeps downloads, imports and seeds going.
// What a search found is judged and grabbed back on the loop.

// searchTask is a step of a round: the wanted items of a movie, or of a
// season of a show as releases number it, tried as a season pack when two
// or more of it are wanted (see packFor); or, with single set, one episode.
type searchTask struct {
	group  itemGroup
	single bool
}

// searchJob is one search the worker runs.
type searchJob struct {
	task  searchTask
	m     store.Media
	items []store.Item
	want  release.Want
	// A season pack: should none do, its episodes are searched one by one.
	pack bool
}

// searchResult is what the worker found for a job.
type searchResult struct {
	job      searchJob
	rels     []torznab.Release
	answered bool // whether any indexer could be searched
}

// How long a wanted item waits to be searched again after a search found
// nothing to grab: firstSearchWait, then twice as long after each such
// search in a row, up to maxSearchWait. Releases mostly come in through the
// RSS feeds meanwhile; searching is for catching up, and asking for the
// same missing items every few hours only wears out the indexers.
const (
	firstSearchWait = 3 * time.Hour
	maxSearchWait   = 24 * time.Hour
)

// searchDue reports whether a wanted item's turn to be searched has come:
// it has not been searched in vain since it became wanted, or it has waited
// long enough since.
func searchDue(it store.Item, now time.Time) bool {
	if it.SearchMisses == 0 || it.SearchedAt.IsZero() {
		return true
	}
	wait := maxSearchWait
	if it.SearchMisses <= 4 { // 3h, 6h, 12h, then 24h
		wait = min(firstSearchWait<<(it.SearchMisses-1), maxSearchWait)
	}
	return !now.Before(it.SearchedAt.Add(wait))
}

// SetHold has the runner leave wanted items alone, not searching for them
// nor grabbing them from feeds, while hold gives a reason, which their
// search status shows: as for someone over their space (see server).
func (r *Runner) SetHold(hold func(store.Item) string) { r.hold.Store(&hold) }

// notHeld leaves out the items SetHold's function holds back, noting why.
func (r *Runner) notHeld(items []store.Item) []store.Item {
	hold := r.hold.Load()
	if hold == nil {
		return items
	}
	var out []store.Item
	for _, it := range items {
		if why := (*hold)(it); why != "" {
			r.setSearch([]store.Item{it}, "notFound", why)
			continue
		}
		out = append(out, it)
	}
	return out
}

// planSearch starts a round, in place of any still under way, of the wanted
// items whose turn has come, or with force, all of them.
func (r *Runner) planSearch(force bool) error {
	wanted, err := r.st.WantedItems()
	if err != nil {
		return err // the round under way, if any, goes on
	}
	r.plan = nil
	wanted = r.settleUpgrades(r.notHeld(wanted))
	if len(wanted) > 0 && len(r.cfg().Indexers) == 0 {
		r.Warnf("%d items wanted, but no indexers are configured", len(wanted))
		r.setSearch(wanted, "notFound", "No indexers are set up")
		return nil
	}
	if len(wanted) > 0 && !r.checkDisk() {
		r.Warnf("%d items wanted, but disk space is low; not searching", len(wanted))
		r.setSearch(wanted, "notFound", "Low on disk space")
		return nil
	}
	var searchable []store.Item
	now := time.Now()
	for _, it := range wanted {
		if (force || searchDue(it, now)) && !r.searchingFor(it.ID) {
			searchable = append(searchable, it)
			r.setSearch([]store.Item{it}, "queued", "")
		}
	}
	for _, g := range bySeason(searchable) {
		r.plan = append(r.plan, searchTask{group: g})
	}
	return nil
}

// searchingFor reports whether the search under way is for an item.
func (r *Runner) searchingFor(id int64) bool {
	if r.inFlight == nil {
		return false
	}
	for _, it := range r.inFlight.items {
		if it.ID == id {
			return true
		}
	}
	return false
}

// nextSearch takes the round's next search, or returns nil when the round
// is over. Should the database fail, the search stays first in the round.
func (r *Runner) nextSearch() (*searchJob, error) {
	var names []string
	for _, ix := range r.cfg().Indexers {
		names = append(names, ix.Name)
	}
	for len(r.plan) > 0 {
		t := r.plan[0]
		r.plan = r.plan[1:]
		putBack := func(err error) (*searchJob, error) {
			r.plan = append([]searchTask{t}, r.plan...)
			return nil, err
		}
		items, err := r.stillWanted(t.group.items)
		if err != nil {
			return putBack(err)
		}
		if len(items) == 0 {
			continue
		}
		// With every indexer failing, the rest wait until one is back.
		if until, down := r.indexers.AllDown(names); down {
			rest := items
			for _, t := range r.plan {
				rest = append(rest, t.group.items...)
			}
			r.plan = nil
			r.Warnf("no indexer can be searched until %s; %d items wait until then", until.Format("15:04"), len(rest))
			r.setSearch(rest, "notFound", "Indexers unavailable until "+until.Format("15:04"))
			time.AfterFunc(time.Until(until)+5*time.Second, r.Wake)
			return nil, nil
		}
		m, err := r.st.Media(t.group.media)
		if err != nil {
			return putBack(err)
		}
		job := &searchJob{task: t, m: m, items: items}
		if !m.IsShow() {
			job.want = library.SceneWant(m, nil, 0, 0)
			job.want.Have = library.HaveOf(r.st, items)
			return job, nil
		}
		all, err := r.st.Items(m.ID)
		if err != nil {
			return putBack(err)
		}
		if t.single {
			season, episode := items[0].Scene()
			job.want = library.SceneWant(m, all, season, episode)
			job.want.Have = library.HaveOf(r.st, items)
			return job, nil
		}
		if pack, ok := r.packFor(m, all, items, t.group.season); ok {
			job.want, job.pack = pack, true
			return job, nil
		}
		r.searchEpisodes(t.group.media, items)
	}
	return nil, nil
}

// packFor is the season pack to look for some wanted episodes of a season
// in, as releases number it, and whether to look for one: when two or more
// of it are wanted, all of it or part, and every episode of it has aired,
// as before then there is no pack of it. Older seasons often have only
// packs, and one search for the pack takes the place of one per episode.
//
// A pack is looked for even when few of its episodes are wanted, as the
// rest are in the library already: only the wanted episodes' files are
// downloaded from it (see importer.Skip), so it costs about what releases
// of those episodes would, and it is more often well seeded. Its size is
// judged against the cap for all the episodes in it, which comes to the
// same as judging what is downloaded against the cap for the wanted ones
// when its episodes are of a size; its Count is the whole season's.
func (r *Runner) packFor(m store.Media, all, items []store.Item, season int) (release.Want, bool) {
	if len(items) < 2 {
		return release.Want{}, false
	}
	today := time.Now().Format("2006-01-02")
	for _, it := range all {
		if s, _ := it.Scene(); s == season && (it.AirDate == "" || it.AirDate > today) {
			return release.Want{}, false
		}
	}
	w := library.SceneWant(m, all, season, 0)
	w.Have = library.HaveOf(r.st, items)
	return w, true
}

// searchEpisodes puts searches for each of some episodes first in the round.
func (r *Runner) searchEpisodes(media int64, items []store.Item) {
	var tasks []searchTask
	for _, it := range items {
		season, _ := it.Scene()
		tasks = append(tasks, searchTask{group: itemGroup{media: media, season: season, items: []store.Item{it}}, single: true})
	}
	r.plan = append(tasks, r.plan...)
}

// IndexerHealth is which indexers failed lately, as the searches here see
// it. The web handlers read and record it too; it is safe to use from any
// goroutine.
func (r *Runner) IndexerHealth() *library.IndexerHealth { return &r.indexers }

// beginSearch shows a search as under way.
func (r *Runner) beginSearch(job *searchJob) {
	r.setSearch(job.items, "searching", "")
	label := library.Describe(job.m, job.items)
	if job.pack {
		label = library.DescribePart(job.m, job.items, job.want.Count)
	}
	r.mu.Lock()
	r.searching = &SearchView{MediaID: job.m.ID, Label: label}
	r.mu.Unlock()
}

// runSearch asks the indexers. It touches nothing of the loop's, so the
// worker runs it.
func (r *Runner) runSearch(ctx context.Context, job searchJob) searchResult {
	r.Logf("searching: %s", job.want.Query())
	rels, answered := library.Search(ctx, r.cfg(), job.want, r.Warnf, &r.indexers)
	// Go easy on the indexers.
	select {
	case <-time.After(searchPause):
	case <-ctx.Done():
	}
	return searchResult{job: job, rels: rels, answered: answered}
}

// finishSearch grabs the best of what a search found, or notes why there was
// nothing, and plans what follows from it. Should the database fail before
// anything is grabbed, it returns the error, and is called again with the
// same result.
func (r *Runner) finishSearch(res searchResult) error {
	job := res.job
	r.mu.Lock()
	r.searching = nil
	r.mu.Unlock()
	// The items may have been grabbed by hand, or removed, meanwhile.
	items, err := r.stillWanted(job.items)
	if err != nil || len(items) == 0 {
		return err
	}
	// With part of a pack's episodes gone meanwhile, as grabbed from an RSS
	// feed, the pack is for the rest, or with only one left, that one is
	// searched on its own.
	if job.pack && len(items) < len(job.items) {
		if len(items) < 2 {
			r.setSearch(items, "queued", "")
			r.searchEpisodes(job.m.ID, items)
			return nil
		}
		job.want.Have = library.HaveOf(r.st, items)
	}
	if !res.answered {
		// Not counted as a search: the indexers are down, and the items are
		// searched as soon as one is back.
		r.Warnf("  no indexer could be searched")
		r.setSearch(items, "notFound", "No indexer could be searched")
		return nil
	}
	ok, note := r.grabFrom(job.m, items, job.want, res.rels, false)
	if ok {
		r.setSearch(items, "", "")
		return nil
	}
	if job.pack {
		// No season pack; the episodes are searched one by one. A round
		// planned meanwhile left them out, as they were being searched.
		r.setSearch(items, "queued", "")
		r.searchEpisodes(job.m.ID, items)
		return nil
	}
	r.setSearch(items, "notFound", note)
	var ids []int64
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	if err := r.st.SearchMissed(ids, time.Now()); err != nil {
		// Not tried again, as that would search again: the items only wait
		// less long for their next search.
		r.warnThrottled("search missed", "could not record that the search found nothing: %v", err)
	}
	return nil
}

// endRound forgets the searches shown as waiting once a round is over, as
// when unified stops before reaching them.
func (r *Runner) endRound() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.searches {
		if s.State == "queued" || s.State == "searching" {
			delete(r.searches, id)
		}
	}
}

// dispatchSearch deals with what the worker found, then hands the round's
// next search to it, when it is free. Should the database fail, what was
// found is kept and the search stays under way, or the next search stays
// first in the round, and that is tried again on the next pass.
func (r *Runner) dispatchSearch() {
	if r.found != nil {
		if err := r.finishSearch(*r.found); err != nil {
			r.dbFailed(kindSearch, err)
			return
		}
		r.found, r.inFlight = nil, nil
	}
	if r.inFlight != nil {
		return
	}
	job, err := r.nextSearch()
	if err != nil {
		r.dbFailed(kindSearch, err)
		return
	}
	r.dbOK(kindSearch)
	if job == nil {
		if r.roundOpen {
			r.roundOpen = false
			r.endRound()
		}
		return
	}
	r.roundOpen = true
	r.beginSearch(job)
	r.inFlight = job
	r.searchJobs <- *job // the worker is idle, and the channel holds one
}

// searchWorker runs the searches the loop hands it, one at a time, until
// ctx ends.
func (r *Runner) searchWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-r.searchJobs:
			res := r.runSearch(ctx, job)
			select {
			case r.searchDone <- res:
			case <-ctx.Done():
				return
			}
		}
	}
}

// grabWanted runs a whole round at once, in the calling goroutine, of the
// items whose turn has come.
func (r *Runner) grabWanted() error {
	if err := r.planSearch(false); err != nil {
		return err
	}
	defer r.endRound()
	for {
		job, err := r.nextSearch()
		if err != nil || job == nil {
			return err
		}
		r.beginSearch(job)
		if err := r.finishSearch(r.runSearch(r.ctx, *job)); err != nil {
			return err
		}
	}
}

// grabFrom starts the best release among rels for items, and says why when
// none would do. Quiet, it logs only what it grabs, as for the releases of
// an RSS feed, which most items are not among.
func (r *Runner) grabFrom(m store.Media, items []store.Item, w release.Want, rels []torznab.Release, quiet bool) (bool, string) {
	note := "No acceptable release found"
	logf, warnf := r.Logf, r.Warnf
	if quiet {
		logf, warnf = func(string, ...any) {}, func(string, ...any) {}
	}
	cands := release.Rank(r.cfg().QualityFor(m.Profile), w, rels, r.st.Blocked)

	ids := make([]int64, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	// A season pack grabbed for part of the season downloads only the wanted
	// episodes' files. Which they are, and their size, is known once the
	// torrent's metadata is; until then, the episodes are taken to be of a
	// size, for whether it fits.
	partial := w.Show && w.Episode == 0 && w.Count > len(items)
	what := library.Describe(m, items)
	if partial {
		what = library.DescribePart(m, items, w.Count)
	}
	attempts, tooBig, full := 0, 0, false
	for _, c := range cands {
		if c.Reject != "" || attempts == maxAttempts {
			break
		}
		need := c.Size
		if partial {
			need = c.Size * int64(len(items)) / int64(w.Count)
		}
		if ok, why := r.fits(need); !ok {
			tooBig++
			full = full || why == "folder"
			continue
		}
		attempts++
		dl, err := r.start(ids, c.Title, c.Link, c.Indexer, need, false)
		if err != nil {
			warnf("  skipping %s: %v", c.Title, err)
			continue
		}
		size := engine.Size(c.Size)
		if partial {
			size = fmt.Sprintf("%s, %d of its %d episodes wanted", size, len(items), w.Count)
		}
		r.Logf("  grabbed [%d] %s (%s, %d seeders)", dl.ID, c.Title, size, c.Seeders)
		r.record(store.EventGrabbed, m.ID, what,
			fmt.Sprintf("%s (%s, %d seeders, from %s)", c.Title, size, c.Seeders, c.Indexer))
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

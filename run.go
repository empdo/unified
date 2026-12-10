package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"

	"unified/internal/config"
	"unified/internal/engine"
	"unified/internal/notify"
	"unified/internal/store"
)

const (
	// A release that cannot produce metadata, or makes no progress, for this
	// long is blocklisted and replaced with the next best one.
	metadataTimeout = 3 * time.Minute
	stallTimeout    = 20 * time.Minute
	// A download that has nothing yet is given up on sooner when no
	// connected peer has any of it either: no seeder is reachable, and
	// waiting rarely changes that.
	noSeederTimeout = 5 * time.Minute
	// Releases to try per item before giving up for this round.
	maxAttempts = 5
	// How often the loop looks for wanted items whose turn to be searched
	// has come; see searchDue. In between, the indexers' RSS feeds bring
	// what is new.
	searchCheck = 15 * time.Minute
	logLines    = 100
	// How often the bytes downloaded and uploaded are saved, so a crash
	// loses little of the totals and seed ratios.
	saveInterval = time.Minute
)

type activeDownload struct {
	dl       store.Download
	mediaID  int64
	t        *torrent.Torrent
	added    time.Time
	started  bool
	lastDone int64
	progress time.Time
	// When a connected peer last had any of the torrent.
	seedSeen time.Time
	// For the download rate shown in the UI.
	rateDone int64
	rateAt   time.Time
	rate     float64
	// The connection limit last set, -1 before the first.
	maxConns int
	// For the upload rate shown in the UI.
	upDone int64
	upAt   time.Time
	upRate float64
	// For seeding: since when, and whether it waits for a seeding slot.
	seedSince time.Time
	paused    bool
	// Bytes downloaded and uploaded in earlier runs, before the torrent was
	// added this time; the torrent's own counts start from 0.
	downBefore, upBefore int64
	// Whether a seed's data is still a file of the library, as of the last
	// check, which is made at most once a minute.
	inLibrary        bool
	inLibraryChecked time.Time
	// A seed added back after a restart, whose files are yet to be checked.
	resumed bool
	// Finished, its files being placed into the library.
	importing bool
}

// transferred is the torrent data the download has downloaded and uploaded,
// over all runs.
func (a *activeDownload) transferred() (down, up int64) {
	st := a.t.Stats()
	return a.downBefore + st.BytesReadUsefulData.Int64(), a.upBefore + st.BytesWrittenData.Int64()
}

// ratio is the data uploaded, over all runs, as a multiple of its size.
func (a *activeDownload) ratio() float64 {
	if !engine.HasInfo(a.t) || a.t.Length() == 0 {
		return 0
	}
	_, up := a.transferred()
	return float64(up) / float64(a.t.Length())
}

// measureUpload returns the upload rate, in bytes per second, updating it
// every couple of seconds.
func (a *activeDownload) measureUpload(now time.Time) float64 {
	st := a.t.Stats()
	up := st.BytesWrittenData.Int64()
	if el := now.Sub(a.upAt).Seconds(); el >= 2 {
		if !a.upAt.IsZero() {
			a.upRate = float64(up-a.upDone) / el
		}
		a.upDone, a.upAt = up, now
	}
	return a.upRate
}

// runner drives items through wanted -> downloading -> imported. Everything
// except the snapshot and the request channels belongs to the loop goroutine.
type runner struct {
	ctx    context.Context
	cfg    func() *config.Config // the current config; it can change while running
	st     *store.Store
	eng    *engine.Engine
	active map[int64]*activeDownload
	// Downloads waiting for a slot in active, oldest first.
	queue []queuedDownload
	// Imported downloads still in the client, until they reach the seed ratio.
	seeding map[int64]*activeDownload
	// The searches left in the round under way, the one the worker is
	// running, and whether a round is open, to tidy up after it.
	plan      []searchTask
	inFlight  *searchJob
	roundOpen bool
	// To and from the search worker, and the feeds fetched in the
	// background; feedsBusy while a fetch is under way.
	searchJobs chan searchJob
	searchDone chan searchResult
	feeds      chan []feedPart
	feedsBusy  bool
	// Print a progress line per download every tick (terminal mode).
	printProgress bool
	// Indexers that failed recently are skipped for a while.
	indexers indexerHealth
	// Told the movies and episodes just imported, for their subtitles; it
	// must not block.
	imported func(items []int64)
	// Told the library files added or deleted, for Jellyfin; it must not
	// block.
	changed func(paths []string)

	// wake searches for what is due, wakeAll for everything wanted.
	wake    chan struct{}
	wakeAll chan struct{}
	fails   chan int64
	grabs   chan grabRequest
	removes chan removeRequest
	imports chan importDone
	// The releases each indexer's RSS feed held when last read, and when a
	// gap in it was last told; only the loop goroutine uses these.
	feedSeen    map[string]map[string]bool
	feedGapSaid map[string]time.Time
	// The download folder's size when last measured, for its limit; only
	// the loop goroutine uses these.
	folderUsed   uint64
	folderUsedAt time.Time

	// Original languages looked up for the after-import hooks, by media id.
	langMu sync.Mutex
	langs  map[int64]string

	mu        sync.Mutex
	snapshot  []Progress
	queued    []Progress
	seeds     []Progress
	limits    LimitStatus
	limitsSet bool
	lines     []string
	vpn       string // interface and addresses, "" when not bound
	vpnErr    string
	disk      DiskStatus
	// Where the search for each wanted item stands, by item, and what is
	// being searched for right now.
	searches  map[int64]ItemSearch
	searching *SearchView
	transfer  TransferStatus

	// The engine's totals when last measured and last saved, and the totals
	// of earlier runs. Only the loop goroutine uses these.
	measured, saved     [2]int64
	measuredAt, savedAt time.Time
	before              [2]int64
}

func newRunner(ctx context.Context, cfg func() *config.Config, st *store.Store) (*runner, error) {
	c := cfg()
	eng, err := engine.New(c.DownloadDir, filepath.Join(c.DataDir, "torrents"), c.ListenPort, c.VPNInterface)
	if err != nil {
		return nil, err
	}
	r := &runner{
		ctx: ctx, cfg: cfg, st: st, eng: eng,
		active:   map[int64]*activeDownload{},
		seeding:  map[int64]*activeDownload{},
		searches: map[int64]ItemSearch{},
		wake:     make(chan struct{}, 1),
		wakeAll:  make(chan struct{}, 1),
		fails:    make(chan int64, 16),
		grabs:    make(chan grabRequest),
		removes:  make(chan removeRequest),
		imports:  make(chan importDone),

		searchJobs: make(chan searchJob, 1),
		searchDone: make(chan searchResult),
		feeds:      make(chan []feedPart),
	}
	if vpn, _ := eng.VPN(); vpn != "" {
		r.vpn = vpn
		r.logf("torrent traffic is bound to %s", vpn)
	}
	return r, nil
}

func (r *runner) Close() { r.eng.Close() }

func cmdRun(ctx context.Context, cfg *config.Config, st *store.Store, seed bool) error {
	r, err := newRunner(ctx, func() *config.Config { return cfg }, st)
	if err != nil {
		return err
	}
	defer r.Close()
	r.printProgress = true
	if seed {
		r.logf("running until Ctrl-C; finished downloads keep seeding")
	}
	return r.loop(seed)
}

// Wake asks the loop to search now for the wanted items whose turn has come,
// as those that just became wanted.
func (r *runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// SearchAll asks the loop to search now for everything wanted, also what
// was searched for in vain lately.
func (r *runner) SearchAll() {
	select {
	case r.wakeAll <- struct{}{}:
	default:
	}
}

// Fail blocklists a download, stopping its torrent if it is running, and
// lets the loop look for another release.
func (r *runner) Fail(id int64) {
	select {
	case r.fails <- id:
	case <-r.ctx.Done():
	}
}

type grabRequest struct {
	items       []int64
	title, link string
	reply       chan error
}

// Grab starts a release chosen by hand for the given items, whatever its
// ranking.
func (r *runner) Grab(ctx context.Context, items []int64, title, link string) error {
	g := grabRequest{items, title, link, make(chan error, 1)}
	select {
	case r.grabs <- g:
	case <-ctx.Done():
		return ctx.Err()
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
	select {
	case err := <-g.reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// notify sends a notification, if they are set up, without holding up the
// caller.
func (r *runner) notify(title, message string) {
	u := r.cfg().NotifyURL
	if u == "" {
		return
	}
	go func() {
		if err := notify.Send(r.ctx, u, title, message); err != nil && r.ctx.Err() == nil {
			r.warnf("could not send a notification: %v", err)
		}
	}()
}

// logf logs what unified does, and keeps it for the web UI's Activity list.
func (r *runner) logf(format string, args ...any) { r.log(slog.LevelInfo, format, args...) }

// warnf logs something that went wrong, which unified gets over or retries,
// and keeps it for the Activity list too.
func (r *runner) warnf(format string, args ...any) { r.log(slog.LevelWarn, format, args...) }

func (r *runner) log(level slog.Level, format string, args ...any) {
	line := strings.TrimSpace(fmt.Sprintf(format, args...))
	slog.Log(context.Background(), level, line)
	r.mu.Lock()
	r.lines = append(r.lines, time.Now().Format("15:04  ")+line)
	if len(r.lines) > logLines {
		r.lines = r.lines[len(r.lines)-logLines:]
	}
	r.mu.Unlock()
}

// loop runs until ctx is cancelled, or with keepRunning false, until nothing
// is left to download.
func (r *runner) loop(keepRunning bool) error {
	r.before = [2]int64{r.st.Counter(store.TotalDownloaded), r.st.Counter(store.TotalUploaded)}
	r.measureTransfer()
	defer r.saveTransfers()
	if err := r.resume(keepRunning); err != nil {
		return err
	}
	r.backfillFolders()
	// The goroutines the loop starts end with it, also when it returns an
	// error, and it waits for them, so nothing searches or logs after it.
	bgCtx, stopBg := context.WithCancel(r.ctx)
	var bg sync.WaitGroup
	defer bg.Wait()
	defer stopBg()
	// Scene numbering only changes as new seasons air, and what is stored
	// from the last run will do until it is refreshed, which takes a TMDB and
	// TheXEM lookup per show: not worth holding up the start for.
	bg.Go(func() { r.refreshScenes(bgCtx) })
	bg.Go(func() { r.searchWorker(bgCtx) })
	r.applyRateLimits()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	retry := time.NewTicker(searchCheck)
	defer retry.Stop()
	rss := time.NewTicker(rssInterval)
	defer rss.Stop()
	// Wanted items may need a search: those whose turn has come, or with
	// force, all of them.
	pending, force := true, false
	for {
		up := r.checkVPN()
		r.checkDisk()
		r.applyRateLimits()
		r.measureTransfer()
		if pending && up {
			if err := r.planSearch(force); err != nil {
				return err
			}
			pending, force = false, false
		}
		if up {
			if err := r.dispatchSearch(); err != nil {
				return err
			}
		}
		r.publish()
		searching := r.inFlight != nil || len(r.plan) > 0
		if len(r.active) == 0 && len(r.queue) == 0 && !searching && !keepRunning {
			r.logf("nothing left to download")
			return nil
		}
		select {
		case <-r.ctx.Done():
			r.endRound()
			r.logf("stopped; unfinished downloads resume on the next start")
			return nil
		case <-r.wake:
			pending = true
			continue
		case <-r.wakeAll:
			pending, force = true, true
			continue
		case <-retry.C:
			pending = true
			continue
		case res := <-r.searchDone:
			r.inFlight = nil
			if !up {
				// Nothing is grabbed while the VPN is down; it is searched
				// again once it is back.
				r.setSearch(res.job.items, "queued", "")
				r.plan = append([]searchTask{res.job.task}, r.plan...)
				continue
			}
			if err := r.finishSearch(res); err != nil {
				return err
			}
			continue
		case <-rss.C:
			if c := r.cfg(); up && !r.feedsBusy && len(c.Indexers) > 0 && r.checkDisk() {
				r.feedsBusy = true
				bg.Go(func() {
					parts := r.fetchFeeds(bgCtx, c.Indexers)
					select {
					case r.feeds <- parts:
					case <-bgCtx.Done():
					}
				})
			}
			continue
		case parts := <-r.feeds:
			r.feedsBusy = false
			if up {
				r.readFeeds(parts)
			}
			continue
		case id := <-r.fails:
			if a, ok := r.active[id]; ok {
				delete(r.active, id)
				if err := r.fail(a, "marked as failed", true); err != nil {
					return err
				}
			} else {
				for _, q := range r.unqueue(func(q queuedDownload) bool { return q.dl.ID == id }) {
					r.recordDownload(store.EventFailed, q.dl.ID, q.dl.Name+": marked as failed")
				}
				if err := r.st.FailDownload(id, "marked as failed", time.Time{}); err != nil {
					return err
				}
			}
			pending = true
			continue
		case g := <-r.grabs:
			r.grabByHand(g, up)
			continue
		case req := <-r.removes:
			req.reply <- r.remove(req)
			continue
		case d := <-r.imports:
			// One removed meanwhile is left as the removal left it.
			if r.active[d.a.dl.ID] != d.a {
				r.stillAwaited(d) // only to delete what was copied for nothing
				continue
			}
			delete(r.active, d.a.dl.ID)
			if err := r.finishImport(d); err != nil {
				return err
			}
			pending = true
			continue
		case <-tick.C:
		}
		if !up {
			continue
		}
		for id, a := range r.active {
			changed, err := r.step(a)
			if err != nil {
				return err
			}
			if changed {
				delete(r.active, id)
				pending = true
			}
		}
		if err := r.fillSlots(); err != nil {
			return err
		}
		r.stopSeeding()
		r.limitSeeds()
		r.balanceConns()
	}
}

// reportChanged passes on library files that were added or deleted.
func (r *runner) reportChanged(paths []string) {
	if r.changed != nil && len(paths) > 0 {
		r.changed(paths)
	}
}

// record adds an event to the history.
func (r *runner) record(event string, mediaID int64, title, detail string) {
	if err := r.st.AddEvent(event, mediaID, title, detail); err != nil {
		r.warnf("could not add to the history: %v", err)
	}
}

// recordDownload adds an event about a download to the history, naming what
// it was meant to bring.
func (r *runner) recordDownload(event string, id int64, detail string) {
	items, _ := r.st.DownloadItems(id)
	if len(items) == 0 {
		mediaID := r.st.DownloadMedia(id)
		r.record(event, mediaID, r.mediaTitle(mediaID, ""), detail)
		return
	}
	m, err := r.st.Media(items[0].MediaID)
	if err != nil {
		r.record(event, 0, "", detail)
		return
	}
	r.record(event, m.ID, describe(m, items), detail)
}

// mediaTitle names a movie or show for the history, or returns fallback when
// it is not in the library.
func (r *runner) mediaTitle(mediaID int64, fallback string) string {
	m, err := r.st.Media(mediaID)
	if err != nil {
		return fallback
	}
	return describe(m, nil)
}

// describe names a movie, or some episodes of a show: "Severance S02E03 -
// Who Is Alive?", "Severance season 2 (10 episodes)".
func describe(m store.Media, items []store.Item) string {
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

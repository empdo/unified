// Package runner is unified's download loop: it searches for what is wanted,
// grabs releases, drives the torrents, imports what finishes into the
// library, and seeds. Everything else asks it to do things through its
// methods; its state belongs to the loop.
package runner

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"

	"unified/internal/config"
	"unified/internal/engine"
	"unified/internal/library"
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
	// How long after an import failed, as when the library's disk was full,
	// it is tried again.
	importRetry = 5 * time.Minute
)

// tickEvery is how often the loop follows the downloads; tests make it
// shorter.
var tickEvery = 5 * time.Second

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
	// An import that finished, its result yet to be recorded: kept while the
	// database fails, to be recorded on a later tick (see recordImport).
	imported *importDone
	// After an import failed, when to try it again.
	importAgain time.Time
	// Whether a seed's data is still a file of the library, as of the last
	// check, which is made at most once a minute.
	inLibrary        bool
	inLibraryChecked time.Time
	// A seed added back after a restart, whose files are yet to be checked.
	resumed bool
	// Finished, its files being placed into the library.
	importing bool
	// The files left out, by their place in the torrent's files: of a
	// season pack grabbed for some of its episodes, the others' (see
	// importer.Skip). Nil when it downloads, or seeds, every file.
	skip []bool
}

// bytes is how much the download has of the files it downloads, and their
// size.
func (a *activeDownload) bytes() (done, total int64) { return engine.Progress(a.t, a.skip) }

// transferred is the torrent data the download has downloaded and uploaded,
// over all runs.
func (a *activeDownload) transferred() (down, up int64) {
	st := a.t.Stats()
	return a.downBefore + st.BytesReadUsefulData.Int64(), a.upBefore + st.BytesWrittenData.Int64()
}

// ratio is the data uploaded, over all runs, as a multiple of the size of
// the files it downloaded.
func (a *activeDownload) ratio() float64 {
	if !engine.HasInfo(a.t) {
		return 0
	}
	_, size := a.bytes()
	if size == 0 {
		return 0
	}
	_, up := a.transferred()
	return float64(up) / float64(size)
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

// Runner drives items through wanted -> downloading -> imported. Everything
// except the snapshot and the request channels belongs to the loop goroutine.
type Runner struct {
	// Says why a wanted item waits rather than being searched for or
	// grabbed, or "" (see SetHold).
	hold atomic.Pointer[func(store.Item) string]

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
	// running, and whether a round is open, to tidy up after it. found is
	// what the worker found, kept while the database fails, and inFlight
	// stays set until it is dealt with.
	plan      []searchTask
	inFlight  *searchJob
	found     *searchResult
	roundOpen bool
	// To and from the search worker, and the feeds fetched in the
	// background; feedsBusy while a fetch is under way.
	searchJobs chan searchJob
	searchDone chan searchResult
	feeds      chan []feedPart
	feedsBusy  bool
	// Print a progress line per download every tick (terminal mode).
	PrintProgress bool
	// Indexers that failed recently are skipped for a while.
	indexers library.IndexerHealth
	// Told the movies and episodes just imported, for their subtitles; it
	// must not block.
	OnImported func(items []int64)
	// Told the library files added or deleted, for Jellyfin; it must not
	// block.
	OnChanged func(paths []string)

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
	// The .strm files each download put in the library for Jellyfin; see
	// strm.go. Only the loop goroutine uses it.
	strms map[int64][]string
	// The download folder's size when last measured, for its limit; only
	// the loop goroutine uses these.
	folderUsed   uint64
	folderUsedAt time.Time
	// Downloads marked as failed whose failure is yet to be recorded, as the
	// database failed; only the loop goroutine uses it.
	toFail map[int64]bool
	// What fails in the database, by the kind of work, and when each kind of
	// warning was last logged (see dberr.go); only the loop goroutine uses
	// these.
	dbFailing map[string]string
	warnedAt  map[string]time.Time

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
	dbErr     string // the database's latest error, while it fails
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

// New starts the torrent client and makes a runner around it; Run runs it,
// Close stops the client.
func New(ctx context.Context, cfg func() *config.Config, st *store.Store) (*Runner, error) {
	c := cfg()
	eng, err := engine.New(c.DownloadDir, filepath.Join(c.DataDir, "torrents"), c.ListenPort, c.VPNInterface)
	if err != nil {
		return nil, err
	}
	r := &Runner{
		ctx: ctx, cfg: cfg, st: st, eng: eng,
		active:   map[int64]*activeDownload{},
		seeding:  map[int64]*activeDownload{},
		strms:    map[int64][]string{},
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
		r.Logf("torrent traffic is bound to %s", vpn)
	}
	return r, nil
}

func (r *Runner) Close() { r.eng.Close() }

// Engine is the torrent client the runner drives, for showing its peers.
func (r *Runner) Engine() *engine.Engine { return r.eng }

// Wake asks the loop to search now for the wanted items whose turn has come,
// as those that just became wanted.
func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// SearchAll asks the loop to search now for everything wanted, also what
// was searched for in vain lately.
func (r *Runner) SearchAll() {
	select {
	case r.wakeAll <- struct{}{}:
	default:
	}
}

// Fail blocklists a download, stopping its torrent if it is running, and
// lets the loop look for another release.
func (r *Runner) Fail(id int64) {
	select {
	case r.fails <- id:
	case <-r.ctx.Done():
	}
}

type grabRequest struct {
	items       []int64
	title, link string
	// The indexer it comes from, when the page knows.
	indexer string
	reply   chan error
}

// Grab starts a release chosen by hand for the given items, whatever its
// ranking. The indexer, by name, may be "" when it is not known; the
// download then follows the global seeding rules.
func (r *Runner) Grab(ctx context.Context, items []int64, title, link, indexer string) error {
	g := grabRequest{items, title, link, indexer, make(chan error, 1)}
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
func (r *Runner) notify(title, message string) {
	u := r.cfg().NotifyURL
	if u == "" {
		return
	}
	go func() {
		if err := notify.Send(r.ctx, u, title, message); err != nil && r.ctx.Err() == nil {
			r.Warnf("could not send a notification: %v", err)
		}
	}()
}

// Logf logs what unified does, and keeps it for the web UI's Activity list.
func (r *Runner) Logf(format string, args ...any) { r.log(slog.LevelInfo, format, args...) }

// Warnf logs something that went wrong, which unified gets over or retries,
// and keeps it for the Activity list too.
func (r *Runner) Warnf(format string, args ...any) { r.log(slog.LevelWarn, format, args...) }

func (r *Runner) log(level slog.Level, format string, args ...any) {
	line := strings.TrimSpace(fmt.Sprintf(format, args...))
	slog.Log(context.Background(), level, line)
	r.mu.Lock()
	r.lines = append(r.lines, time.Now().Format("15:04  ")+line)
	if len(r.lines) > logLines {
		r.lines = r.lines[len(r.lines)-logLines:]
	}
	r.mu.Unlock()
}

// Run runs the loop until ctx is cancelled, or with keepRunning false, until nothing
// is left to download.
func (r *Runner) Run(keepRunning bool) error {
	r.before = [2]int64{r.st.Counter(store.TotalDownloaded), r.st.Counter(store.TotalUploaded)}
	r.measureTransfer()
	defer r.saveTransfers()
	if err := r.loadStrms(); err != nil {
		return err
	}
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
	bg.Go(func() { r.maintain(bgCtx) })
	r.applyRateLimits()
	tick := time.NewTicker(tickEvery)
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
			// Should the database fail, pending stays set, and the round is
			// planned again on the next pass.
			if err := r.planSearch(force); err != nil {
				r.dbFailed(kindPlan, err)
			} else {
				r.dbOK(kindPlan)
				pending, force = false, false
			}
		}
		if up {
			r.dispatchSearch()
		}
		r.publish()
		searching := r.inFlight != nil || len(r.plan) > 0
		if len(r.active) == 0 && len(r.queue) == 0 && len(r.toFail) == 0 && !searching && !keepRunning {
			r.Logf("nothing left to download")
			return nil
		}
		select {
		case <-r.ctx.Done():
			r.endRound()
			r.Logf("stopped; unfinished downloads resume on the next start")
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
			if !up {
				// Nothing is grabbed while the VPN is down; it is searched
				// again once it is back.
				r.inFlight = nil
				r.setSearch(res.job.items, "queued", "")
				r.plan = append([]searchTask{res.job.task}, r.plan...)
				continue
			}
			r.found = &res // dealt with at the top of the loop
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
			if r.toFail == nil {
				r.toFail = map[int64]bool{}
			}
			r.toFail[id] = true
			r.failMarked()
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
			// Should the database fail, the download stays as it is, shown
			// as importing, and the result is recorded on a later tick.
			left, err := r.finishImport(d)
			if err != nil {
				r.dbFailed(kindDownloads, fmt.Errorf("[%d] %w", d.a.dl.ID, err))
			}
			if left {
				delete(r.active, d.a.dl.ID)
				pending = true
			}
			continue
		case <-tick.C:
		}
		if len(r.toFail) > 0 {
			r.failMarked()
		}
		if !up {
			continue
		}
		// A download whose step failed in the database stays as it is, and
		// its step is tried again on the next tick.
		var stepErr error
		for id, a := range r.active {
			left, err := r.step(a)
			if err != nil {
				stepErr = fmt.Errorf("[%d] %w", id, err)
			}
			if left {
				delete(r.active, id)
				pending = true
			}
		}
		if stepErr != nil {
			r.dbFailed(kindDownloads, stepErr)
		} else {
			r.dbOK(kindDownloads)
		}
		r.fillSlots()
		r.sweepStrms()
		r.stopSeeding()
		r.limitSeeds()
		r.balanceConns()
	}
}

// maintain does the upkeep of the database that is due once a day, a backup
// and trimming the history, away from the loop, since a backup of a large
// database takes a while. It checks every
// hour whether a day has passed, and not only once a day from the start, so a
// program restarted often still gets its backups, and one that is not still
// gets them on time.
func (r *Runner) maintain(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	var trimmed time.Time
	for {
		if c := r.cfg(); c.BackupKeep > 0 {
			if path, err := r.st.BackupDaily(c.BackupKeep); err != nil {
				r.Warnf("could not back up the database: %v", err)
			} else if path != "" {
				r.Logf("backed up the database to %s", path)
			}
		}
		if c := r.cfg(); c.HistoryDays > 0 && time.Since(trimmed) >= 24*time.Hour {
			trimmed = time.Now()
			if n, err := r.st.TrimHistory(c.HistoryDays); err != nil {
				r.Warnf("could not trim the history: %v", err)
			} else if n > 0 {
				r.Logf("trimmed %d events older than %d days from the history", n, c.HistoryDays)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// reportChanged passes on library files that were added or deleted.
func (r *Runner) reportChanged(paths []string) {
	if r.OnChanged != nil && len(paths) > 0 {
		r.OnChanged(paths)
	}
}

// record adds an event to the history.
func (r *Runner) record(event string, mediaID int64, title, detail string) {
	if err := r.st.AddEvent(event, mediaID, title, detail); err != nil {
		r.Warnf("could not add to the history: %v", err)
	}
}

// recordDownload adds an event about a download to the history, naming what
// it was meant to bring.
func (r *Runner) recordDownload(event string, id int64, detail string) {
	mediaID, title := r.aboutDownload(id)
	r.record(event, mediaID, title, detail)
}

// aboutDownload is the movie or show a download is meant to bring, and what
// of it, for the history. Ask before the download ends: its items no longer
// point at it then.
func (r *Runner) aboutDownload(id int64) (mediaID int64, title string) {
	items, _ := r.st.DownloadItems(id)
	if len(items) == 0 {
		mediaID := r.st.DownloadMedia(id)
		return mediaID, r.mediaTitle(mediaID, "")
	}
	m, err := r.st.Media(items[0].MediaID)
	if err != nil {
		return 0, ""
	}
	return m.ID, library.Describe(m, items)
}

// mediaTitle names a movie or show for the history, or returns fallback when
// it is not in the library.
func (r *Runner) mediaTitle(mediaID int64, fallback string) string {
	m, err := r.st.Media(mediaID)
	if err != nil {
		return fallback
	}
	return library.Describe(m, nil)
}

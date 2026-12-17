package runner

// Starting downloads, following them, giving up on them, and importing
// them into the library when they finish.

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anacrolix/torrent"

	"unified/internal/engine"
	"unified/internal/importer"
	"unified/internal/library"
	"unified/internal/store"
)

// resume puts the downloads that were unfinished when unified last stopped
// back in line, oldest first, and starts as many as there are slots for.
// With seed set, finished downloads that were still seeding seed again.
func (r *Runner) resume(seed bool) error {
	dls, err := r.st.Downloads(true)
	if err != nil {
		return err
	}
	for _, dl := range dls {
		r.Logf("resuming %s", dl.Name)
		r.enqueue(dl, 0)
	}
	if seed {
		if err := r.resumeSeeds(); err != nil {
			return err
		}
	}
	if !r.checkVPN() {
		return nil // they start once the VPN is up
	}
	r.fillSlots()
	return nil
}

func (r *Runner) track(dl store.Download, mediaID int64, t *torrent.Torrent) {
	now := time.Now()
	r.active[dl.ID] = &activeDownload{
		dl: dl, mediaID: mediaID, t: t, added: now, progress: now, seedSeen: now, maxConns: -1,
		downBefore: dl.Downloaded, upBefore: dl.Uploaded,
	}
	r.balanceConns()
	r.publish()
}

// start records a release as the download for the given items, and starts
// it, or queues it when all download slots are taken. size is the release's
// size as the indexer gave it, 0 when unknown. byHand is set for a release
// someone chose, which may be a torrent grabbed before.
func (r *Runner) start(ids []int64, title, link, indexer string, size int64, byHand bool) (store.Download, error) {
	source, err := r.eng.Resolve(r.ctx, link)
	if err != nil {
		return store.Download{}, err
	}
	hash, err := engine.InfoHash(source)
	if err != nil {
		return store.Download{}, err
	}
	var dl store.Download
	switch {
	case !r.st.HasInfoHash(hash):
		dl, err = r.st.CreateDownload(hash, title, source, ids)
	case byHand:
		dl, err = r.regrab(hash, ids, title, source)
	default:
		// Same torrent as an earlier download, maybe under another name: one
		// that failed, or was a fake, is not tried again by itself.
		err = errors.New("this torrent was grabbed before")
	}
	if err != nil {
		return store.Download{}, err
	}
	if indexer != "" {
		if err := r.st.SetIndexer(dl.ID, indexer); err != nil {
			r.Warnf("[%d] could not record its indexer: %v", dl.ID, err)
		}
		dl.Indexer = indexer
	}
	// Recorded, it is grabbed, whatever happens next: starting it is the
	// queue's to do, and tried again should it fail.
	r.enqueue(dl, size)
	r.fillSlots()
	if _, running := r.active[dl.ID]; !running {
		r.Logf("[%d] queued; %d downloads are running", dl.ID, len(r.active))
	}
	r.publish()
	return dl, nil
}

// regrab has a torrent grabbed before download again, for the given items,
// as someone chose it: after its files were deleted, or it failed or was
// cancelled. A seed stops seeding to download again: what of it is still on
// disk counts, so it is done at once when nothing is missing. One that is
// downloading, or waiting to, is left as it is.
func (r *Runner) regrab(hash string, ids []int64, title, source string) (store.Download, error) {
	old, err := r.st.DownloadByInfoHash(hash)
	if err != nil {
		return store.Download{}, err
	}
	if old.State == store.Active {
		return store.Download{}, store.ErrDownloading
	}
	// What a seed uploaded is saved first, as the restarted download carries
	// it on, but the seed stops only once the restart is recorded: should
	// that fail, it seeds on as the database has it.
	a, seeding := r.seeding[old.ID]
	if seeding {
		r.saveDownload(a)
	}
	dl, err := r.st.RestartDownload(old.ID, title, source, ids)
	if err != nil {
		return store.Download{}, err
	}
	if seeding {
		a.t.Drop()
		delete(r.seeding, old.ID)
	}
	r.Logf("[%d] downloading again, as chosen by hand (it was %s)", dl.ID, old.State)
	return dl, nil
}

// step advances one download and reports whether it left the active set.
// When the database fails it returns the error, and the download is as it
// was, to be stepped again on the next tick.
func (r *Runner) step(a *activeDownload) (left bool, err error) {
	if r.PrintProgress {
		fmt.Printf("[%d] %-50s %s\n", a.dl.ID, library.Clip(a.dl.Name, 50), engine.Status(a.t, a.skip))
	}
	if a.importing {
		if a.imported != nil {
			return r.recordImport(a)
		}
		return false, nil
	}
	if !engine.HasInfo(a.t) {
		if time.Since(a.added) > metadataTimeout {
			return r.failed(a, "no metadata from peers", false)
		}
		return false, nil
	}
	if !a.started {
		// The files are known before any is downloaded: turn down fakes.
		if why := importer.Check(torrentFiles(a.t)); why != "" {
			return r.failed(a, "not downloaded: "+why, true)
		}
		a.skip = r.skipFiles(a, false)
		if a.skip != nil {
			_, total := a.bytes()
			r.Logf("[%d] leaving out the episodes not wanted: downloading %s of its %s", a.dl.ID,
				engine.Size(total), engine.Size(a.t.Length()))
		}
		engine.Download(a.t, a.skip)
		// Ready to be played, and jumped around in, from the start.
		for i, f := range a.t.Files() {
			if importer.IsVideo(f.Path()) && (a.skip == nil || !a.skip[i]) {
				engine.FetchEndsFirst(f)
			}
		}
		a.started = true
		r.writeStrms(a)
	}
	if done, _ := a.bytes(); done != a.lastDone {
		a.lastDone, a.progress = done, time.Now()
	}
	if _, _, best := engine.Swarm(a.t); best > 0 {
		a.seedSeen = time.Now()
	}
	if engine.Complete(a.t, a.skip) {
		if time.Now().Before(a.importAgain) {
			return false, nil // its import failed lately
		}
		return r.startImport(a)
	}
	if at, why := giveUpAt(a.progress, a.seedSeen, a.lastDone); time.Now().After(at) {
		return r.failed(a, why, false)
	}
	return false, nil
}

// skipFiles is the files a download leaves out, by their place in its
// torrent's files: in a season pack grabbed for some of its episodes, the
// others' (see importer.Skip). The episodes are those it is downloading,
// or with brought set, as for a seed, those it brought into the library.
// It is nil, for every file, when they cannot be told.
func (r *Runner) skipFiles(a *activeDownload, brought bool) []bool {
	items, err := r.st.DownloadItems(a.dl.ID)
	if brought {
		items, err = r.st.ItemsOfDownload(a.dl.ID)
	}
	if err != nil || len(items) == 0 {
		return nil
	}
	m, err := r.st.Media(items[0].MediaID)
	if err != nil {
		return nil
	}
	return importer.Skip(m, items, a.t.Name(), torrentFiles(a.t))
}

// torrentFiles lists a torrent's files, once its metadata is known, as the
// importer takes them.
func torrentFiles(t *torrent.Torrent) []importer.File {
	var files []importer.File
	for _, f := range t.Files() {
		files = append(files, importer.File{Path: f.Path(), Size: f.Length()})
	}
	return files
}

// giveUpAt returns when a download is given up on, and why: once it has made
// no progress for stallTimeout, or sooner when it has nothing at all and no
// connected peer has had any of it for noSeederTimeout.
func giveUpAt(progress, seedSeen time.Time, done int64) (time.Time, string) {
	at, why := progress.Add(stallTimeout), "stalled"
	if done == 0 {
		if t := seedSeen.Add(noSeederTimeout); t.Before(at) {
			at, why = t, "no seeders"
		}
	}
	return at, why
}

// fail gives up on a download and blocklists its release: for good when the
// release itself is to blame or someone marked it as failed, else for
// swarmBlock, as peers may have it later. The failure is recorded before
// the torrent stops: should the database fail, the download runs on as the
// database has it, and giving up on it is tried again.
func (r *Runner) fail(a *activeDownload, why string, forGood bool) error {
	until, howLong := time.Time{}, ""
	if !forGood {
		until, howLong = time.Now().Add(swarmBlock), " for a week"
	}
	mediaID, title := r.aboutDownload(a.dl.ID)
	r.saveDownload(a)
	if err := r.st.FailDownload(a.dl.ID, why, until); err != nil {
		return err
	}
	a.t.Drop()
	r.Warnf("[%d] failed (%s), blocklisting%s and looking for another release", a.dl.ID, why, howLong)
	r.notify("Download failed", fmt.Sprintf("%s failed (%s). Looking for another release.", a.dl.Name, why))
	r.record(store.EventFailed, mediaID, title, a.dl.Name+": "+why)
	return nil
}

// failed is fail for step: whether the download left the active set, and
// the database's error when it did not.
func (r *Runner) failed(a *activeDownload, why string, forGood bool) (bool, error) {
	err := r.fail(a, why, forGood)
	return err == nil, err
}

// failMarked gives up on the downloads marked as failed by hand (see Fail).
// One whose failure could not be recorded stays marked, running or queued
// as it was, and is tried again on the next tick.
func (r *Runner) failMarked() {
	var failErr error
	for id := range r.toFail {
		if err := r.failByHand(id); err != nil {
			failErr = fmt.Errorf("[%d] %w", id, err)
			continue
		}
		delete(r.toFail, id)
	}
	if failErr != nil {
		r.dbFailed(kindFail, failErr)
	} else {
		r.dbOK(kindFail)
	}
}

func (r *Runner) failByHand(id int64) error {
	const why = "marked as failed"
	if a, ok := r.active[id]; ok {
		if err := r.fail(a, why, true); err != nil {
			return err
		}
		delete(r.active, id)
		return nil
	}
	mediaID, title := r.aboutDownload(id)
	if err := r.st.FailDownload(id, why, time.Time{}); err != nil {
		return err
	}
	for _, q := range r.unqueue(func(q queuedDownload) bool { return q.dl.ID == id }) {
		r.record(store.EventFailed, mediaID, title, q.dl.Name+": "+why)
	}
	return nil
}

// swarmBlock is how long a release that failed for want of peers (no
// metadata, no seeders, stalled) stays on the blocklist. Peers come and go,
// so after that it may be tried again, while what is blocked for being a
// fake, or by hand, stays blocked until taken off the list.
const swarmBlock = 7 * 24 * time.Hour

// startImport starts placing a finished download's files into the library,
// in the background, as copying to another disk can take minutes. The
// download keeps its slot, shown as importing, until finishImport. It
// reports whether the download is done already, having nothing to import.
// Should the database fail, it is as it was, and started again on the next
// tick.
func (r *Runner) startImport(a *activeDownload) (bool, error) {
	items, err := r.st.DownloadItems(a.dl.ID)
	if err != nil {
		return false, err
	}
	if len(items) == 0 {
		if err := r.done(a); err != nil {
			return false, err
		}
		return true, nil
	}
	m, err := r.st.Media(items[0].MediaID)
	if err != nil {
		return false, err
	}
	files := torrentFiles(a.t)
	cfg, name := r.cfg(), a.t.Name()
	a.importing = true
	go func() {
		results, err := importer.Import(cfg, m, items, name, files)
		select {
		case r.imports <- importDone{a: a, m: m, items: items, results: results, err: err}:
		case <-r.ctx.Done():
		}
	}()
	return false, nil
}

// stillAwaited keeps the results of an import whose items still await this
// download: not removed, cancelled or given another download while it was
// copied. An item recorded as imported from it already, by an earlier try
// to record the import that the database failed halfway through, is still
// awaited. The files placed for the others are deleted again, unless one is
// an item's file now, as when an upgrade was called off under the same name.
func (r *Runner) stillAwaited(d importDone) []importer.Result {
	var keep []importer.Result
	for _, res := range d.results {
		cur, err := r.st.Item(res.ItemID)
		ours := err == nil && cur.Download.Valid && cur.Download.Int64 == d.a.dl.ID
		if ours && (cur.State == store.Downloading || cur.State == store.Imported && cur.Path == res.Dest) {
			keep = append(keep, res)
			continue
		}
		if err == nil && cur.Path == res.Dest {
			continue
		}
		if err := importer.RemoveReplaced(r.cfg(), res.Dest); err != nil {
			r.Warnf("[%d] could not delete %s, no longer wanted: %v", d.a.dl.ID, res.Dest, err)
		} else {
			r.Logf("[%d] deleted %s again: it was cancelled or removed while being copied", d.a.dl.ID, res.Dest)
		}
	}
	return keep
}

// importDone is a finished import, for the loop to record.
type importDone struct {
	a       *activeDownload
	m       store.Media
	items   []store.Item
	results []importer.Result
	err     error
	// How many files the import placed, before any was found unwanted.
	placed int
}

// finishImport records an import that finished, as recordImport, and
// reports whether the download left the active set. Should the database
// fail, the download keeps the result and is shown as importing until it is
// recorded on a later tick.
func (r *Runner) finishImport(d importDone) (left bool, err error) {
	d.placed = len(d.results)
	d.a.imported = &d
	return r.recordImport(d.a)
}

// recordImport records the import a download finished: the items in the
// library, the files they replaced gone, and the download seeding, or
// failed when none of its files was wanted. When the import itself failed,
// what it placed is recorded, and the rest is imported again after
// importRetry.
//
// Everything is written to the database first, each write one that can be
// made again, and only then are the files replaced, the history and hooks
// told, and the download moved on: should a write fail, the whole is tried
// again on the next tick, and none of that happens twice.
func (r *Runner) recordImport(a *activeDownload) (left bool, err error) {
	d := a.imported
	// Sorted out again on each try, as items may be cancelled in between;
	// the files of those no longer wanted go, and are not looked at again.
	d.results = r.stillAwaited(*d)
	m, items, results := d.m, d.items, d.results
	if m.Folder == "" && len(results) > 0 && results[0].Root != "" {
		// Its folder from now on, whatever the naming says later.
		if err := r.st.SetFolder(m.ID, results[0].Root); err == nil {
			m.Folder = results[0].Root
			d.m.Folder = m.Folder
		}
	}
	for _, res := range results {
		if err := r.st.SetImported(res.ItemID, res.Dest); err != nil {
			return false, err
		}
	}
	switch {
	case d.err != nil:
		// What was not placed is imported again later; until then the
		// download keeps its slot.
	case d.placed > 0 && len(results) == 0:
		// All it brought was cancelled meanwhile: it is not a failure.
		if err := r.done(a); err != nil {
			return false, err
		}
		a.imported = nil
		r.Logf("[%d] imported, but nothing of it is wanted any more", a.dl.ID)
		return true, nil
	case len(results) == 0:
		if err := r.fail(a, "no file matched what was wanted", true); err != nil {
			return false, err
		}
		a.imported = nil
		return true, nil
	default:
		if err := r.done(a); err != nil {
			return false, err
		}
	}
	a.imported = nil
	r.announceImport(a, m, items, results)
	if d.err != nil {
		a.importing, a.importAgain = false, time.Now().Add(importRetry)
		r.Warnf("[%d] could not import all of it, trying again in %s: %v", a.dl.ID, importRetry, d.err)
		return false, nil
	}
	return true, nil
}

// announceImport does what follows from items imported, once they are
// recorded: the files they replace go, and the history, the after-import
// hooks, Jellyfin, subtitles and notifications are told.
func (r *Runner) announceImport(a *activeDownload, m store.Media, items []store.Item, results []importer.Result) {
	var imported []store.Item
	var dests []string
	for _, res := range results {
		dests = append(dests, res.Dest)
		// An upgrade under another name, as .mkv for .mp4: the old file goes.
		for _, it := range items {
			if it.ID == res.ItemID && it.Path != "" && it.Path != res.Dest {
				if err := importer.RemoveReplaced(r.cfg(), it.Path); err != nil {
					r.Warnf("[%d] could not delete the replaced %s: %v", a.dl.ID, it.Path, err)
				} else {
					r.Logf("[%d] replaced %s", a.dl.ID, it.Path)
					dests = append(dests, it.Path)
				}
			}
		}
		r.Logf("[%d] imported %s", a.dl.ID, res.Dest)
		for _, it := range items {
			if it.ID == res.ItemID {
				imported = append(imported, it)
				r.record(store.EventImported, m.ID, library.Describe(m, []store.Item{it}), res.Dest)
				now := it
				now.Path, now.Download = res.Dest, sql.NullInt64{Int64: a.dl.ID, Valid: true}
				r.autoUpgrade(m, now)
				r.runImportHooks(a.dl.Name, m, it, res.Dest)
			}
		}
	}
	// The real files take the place of the .strm files, in one change for
	// Jellyfin.
	dests = append(dests, r.clearStrms(a.dl.ID)...)
	r.reportChanged(dests)
	if len(imported) > 0 {
		r.notify("Imported", library.Describe(m, imported)+" is in your library.")
		if r.OnImported != nil {
			var ids []int64
			for _, it := range imported {
				ids = append(ids, it.ID)
			}
			r.OnImported(ids)
		}
	}
}

// done records a download as finished and has it seed. Should the database
// fail, it can be called again: every write is one that can be made twice.
func (r *Runner) done(a *activeDownload) error {
	if err := r.st.FinishDownload(a.dl.ID); err != nil {
		return err
	}
	// Seeding resumes after a restart, which is quicker from the .torrent
	// file than from a magnet, whose metadata would come from peers again.
	if strings.HasPrefix(a.dl.Source, "magnet:") {
		if path, err := r.eng.SaveMetainfo(a.t); err != nil {
			r.Warnf("[%d] could not save its .torrent file: %v", a.dl.ID, err)
		} else if err := r.st.SetSource(a.dl.ID, path); err != nil {
			return err
		} else {
			a.dl.Source = path
		}
	}
	if err := r.st.SetSeeding(a.dl.ID, true); err != nil {
		return err
	}
	r.saveDownload(a)
	a.seedSince, a.paused = time.Now(), false
	r.seeding[a.dl.ID] = a
	return nil
}

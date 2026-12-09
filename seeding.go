package main

// Seeding finished downloads, after a restart too, until they reach the
// seed ratio.

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/anacrolix/torrent"

	"unified/internal/engine"
	"unified/internal/store"
)

// stopSeeding removes imported downloads that reached the seed ratio from
// the client. Their files stay where they are.
// Seeds whose files are gone, as when they were deleted while unified was
// not running, are stopped too.
func (r *runner) stopSeeding() {
	limit := r.cfg().SeedRatio
	for id, a := range r.seeding {
		if a.resumed && engine.HasInfo(a.t) {
			a.resumed = false
			if missing := r.missingFile(a.t); missing != "" {
				r.logf("[%d] %s is gone, stopped seeding %s", id, missing, a.dl.Name)
				r.stopSeed(a)
				continue
			}
		}
		if ratio := a.ratio(); limit > 0 && ratio >= limit {
			r.logf("[%d] reached seed ratio %.2f, stopped seeding", id, ratio)
			_, up := a.transferred()
			r.record(store.EventSeeded, a.mediaID, r.mediaTitle(a.mediaID, a.dl.Name),
				fmt.Sprintf("%s: uploaded %s, ratio %.2f", a.dl.Name, engine.Size(up), ratio))
			files := r.torrentFiles(a)
			r.stopSeed(a)
			r.dropCopy(a.dl, files)
		}
	}
}

// stopSeed removes a seed from the client for good: it is not seeded again
// after a restart. Its files stay.
func (r *runner) stopSeed(a *activeDownload) {
	r.saveDownload(a)
	a.t.Drop()
	delete(r.seeding, a.dl.ID)
	if err := r.st.SetSeeding(a.dl.ID, false); err != nil {
		r.logf("[%d] %v", a.dl.ID, err)
	}
}

// missingFile returns the first of a torrent's files that is not in the
// download directory at its full size, or "" when all are.
func (r *runner) missingFile(t *torrent.Torrent) string {
	for _, f := range t.Files() {
		fi, err := os.Stat(filepath.Join(r.cfg().DownloadDir, f.Path()))
		if err != nil || fi.Size() < f.Length() {
			return f.Path()
		}
	}
	return ""
}

// resumeSeeds adds the downloads that were seeding when unified last
// stopped back to the client. They keep their place in line for a seeding
// slot and their seed ratio.
func (r *runner) resumeSeeds() error {
	dls, err := r.st.SeedingDownloads()
	if err != nil {
		return err
	}
	for _, dl := range dls {
		t, err := r.eng.Add(dl.Source)
		if err != nil {
			r.logf("[%d] cannot seed %s again: %v", dl.ID, dl.Name, err)
			if err := r.st.SetSeeding(dl.ID, false); err != nil {
				return err
			}
			continue
		}
		r.seeding[dl.ID] = &activeDownload{
			dl: dl, mediaID: r.st.DownloadMedia(dl.ID), t: t, added: time.Now(), maxConns: -1,
			seedSince: cmp.Or(dl.FinishedAt, time.Now()), downBefore: dl.Downloaded, upBefore: dl.Uploaded, resumed: true,
		}
	}
	if len(dls) > 0 {
		r.logf("seeding %d finished downloads again", len(r.seeding))
	}
	r.limitSeeds()
	r.balanceConns()
	return nil
}

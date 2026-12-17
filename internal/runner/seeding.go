package runner

// Seeding finished downloads, after a restart too, until they reach the
// seed ratio.

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"unified/internal/engine"
	"unified/internal/store"
)

// stopSeeding removes imported downloads that reached the seed ratio from
// the client. Their files stay where they are. Each follows the rules of the
// indexer it came from, or the global ones; see config.SeedRulesFor.
// Seeds whose files are gone, as when they were deleted while unified was
// not running, are stopped too. A seed whose stop the database fails to
// record seeds on, and is looked at again on the next tick.
func (r *Runner) stopSeeding() {
	cfg := r.cfg()
	var stopErr error
	defer func() {
		if stopErr != nil {
			r.dbFailed(kindSeeds, stopErr)
		} else {
			r.dbOK(kindSeeds)
		}
	}()
	for id, a := range r.seeding {
		if a.resumed && engine.HasInfo(a.t) {
			a.skip = r.skipFiles(a, true)
			if missing := r.missingFile(a); missing != "" {
				if err := r.stopSeed(a); err != nil {
					stopErr = err
					continue
				}
				r.Logf("[%d] %s is gone, stopped seeding %s", id, missing, a.dl.Name)
				continue
			}
			a.resumed = false
		}
		rules := cfg.SeedRulesFor(a.dl.Indexer)
		if rules.Ratio <= 0 && cfg.SeedDays <= 0 && !rules.TimeOnly {
			continue
		}
		ratio := a.ratio()
		seeded := time.Since(a.seedSince)
		var reason string
		switch {
		case seeded < time.Duration(rules.MinHours*float64(time.Hour)):
		case cfg.SeedWhileInLibrary && r.inLibrary(a):
		case rules.Ratio > 0 && ratio >= rules.Ratio:
			reason = fmt.Sprintf("reached seed ratio %.2f", ratio)
		case rules.TimeOnly:
			reason = fmt.Sprintf("seeded for %.1f hours", seeded.Hours())
		case cfg.SeedDays > 0 && seeded >= time.Duration(cfg.SeedDays*24*float64(time.Hour)):
			reason = fmt.Sprintf("seeded for %.1f days", seeded.Hours()/24)
		}
		if reason != "" {
			_, up := a.transferred()
			files := r.torrentFiles(a)
			if err := r.stopSeed(a); err != nil {
				stopErr = err
				continue
			}
			r.Logf("[%d] %s, stopped seeding", id, reason)
			r.record(store.EventSeeded, a.mediaID, r.mediaTitle(a.mediaID, a.dl.Name),
				fmt.Sprintf("%s: uploaded %s, ratio %.2f (%s)", a.dl.Name, engine.Size(up), ratio, reason))
			r.dropCopy(a.dl, files)
		}
	}
}

// inLibrary tells whether any file the seed serves is the same file as a
// library file the download brought, a hardlink that costs no extra space.
// Seeds are checked every few seconds, so the answer is kept for a minute.
func (r *Runner) inLibrary(a *activeDownload) bool {
	if !a.inLibraryChecked.IsZero() && time.Since(a.inLibraryChecked) < time.Minute {
		return a.inLibrary
	}
	a.inLibraryChecked = time.Now()
	a.inLibrary = false
	items, err := r.st.ItemsOfDownload(a.dl.ID)
	if err != nil {
		r.warnThrottled("seed in library", "[%d] %v", a.dl.ID, err)
		return false
	}
	files := r.torrentFiles(a)
	for _, it := range items {
		lib, err := os.Stat(it.Path)
		if it.Path == "" || err != nil {
			continue
		}
		for _, f := range files {
			if fi, err := os.Stat(f); err == nil && os.SameFile(fi, lib) {
				a.inLibrary = true
				return true
			}
		}
	}
	return false
}

// stopSeed removes a seed from the client for good: it is not seeded again
// after a restart. Its files stay. Should the database fail to record that,
// it seeds on, as the database has it.
func (r *Runner) stopSeed(a *activeDownload) error {
	r.saveDownload(a)
	if err := r.st.SetSeeding(a.dl.ID, false); err != nil {
		return fmt.Errorf("[%d] %w", a.dl.ID, err)
	}
	a.t.Drop()
	delete(r.seeding, a.dl.ID)
	return nil
}

// missingFile returns the first of a seed's files that is not in the
// download directory at its full size, or "" when all are. Files it left
// out, of episodes not wanted, are not looked for.
func (r *Runner) missingFile(a *activeDownload) string {
	for i, f := range a.t.Files() {
		if a.skip != nil && a.skip[i] {
			continue
		}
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
func (r *Runner) resumeSeeds() error {
	dls, err := r.st.SeedingDownloads()
	if err != nil {
		return err
	}
	for _, dl := range dls {
		t, err := r.eng.Add(dl.Source)
		if err != nil {
			r.Warnf("[%d] cannot seed %s again: %v", dl.ID, dl.Name, err)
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
		r.Logf("seeding %d finished downloads again", len(r.seeding))
	}
	r.limitSeeds()
	r.balanceConns()
	return nil
}

package runner

// The download folder on its own disk, such as an SSD with the library on an
// HDD: finished downloads are copied to the library, seed from the download
// folder, and their copy there is deleted once they stop. With a limit on
// the folder, room is made for new downloads by stopping seeding early, the
// most uploaded first, unless new downloads are to wait instead.

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"unified/internal/disk"
	"unified/internal/engine"
	"unified/internal/importer"
	"unified/internal/store"
)

// sameDisk tells whether two paths are on one filesystem; tests replace it.
var sameDisk = disk.SameDisk

// How long the download folder's measured size is trusted.
const folderUsedLife = 30 * time.Second

// downloadLimit is the most the download folder may hold, in bytes; 0 is
// no limit.
func (r *Runner) downloadLimit() uint64 {
	return uint64(r.cfg().MaxDownloadGB * (1 << 30))
}

// downloadFolderUsed is the space the download folder takes, measured now
// and then.
func (r *Runner) downloadFolderUsed() uint64 {
	if time.Since(r.folderUsedAt) > folderUsedLife {
		ctx := r.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		f, err := disk.Measure(ctx, r.cfg().DownloadDir)
		if err != nil {
			return r.folderUsed
		}
		r.folderUsed, r.folderUsedAt = f.Size, time.Now()
	}
	return r.folderUsed
}

// stillToCome is what the running and queued downloads have yet to write.
func (r *Runner) stillToCome() uint64 {
	var n uint64
	for _, a := range r.active {
		if engine.HasInfo(a.t) {
			done, total := a.bytes()
			n += uint64(max(total-done, 0))
		}
	}
	for _, q := range r.queue {
		n += uint64(max(q.size, 0))
	}
	return n
}

// fitsDownloadFolder reports whether a download of size bytes fits within
// the download folder's limit, making room when it would not and that is
// allowed and enough.
func (r *Runner) fitsDownloadFolder(size uint64) bool {
	limit := r.downloadLimit()
	if limit == 0 {
		return true
	}
	if size > limit {
		return false // never would
	}
	need := r.downloadFolderUsed() + r.stillToCome() + size
	if need <= limit {
		return true
	}
	if r.cfg().WaitWhenDownloadsFull {
		return false
	}
	return r.makeRoom(need - limit)
}

// copyToFree is a download whose files in the download folder could go.
type copyToFree struct {
	dl    store.Download
	seed  *activeDownload // nil when it no longer seeds
	files []string
	size  uint64
	ratio float64
}

// makeRoom frees bytes in the download folder: first the copies of
// downloads that no longer seed, oldest first, then those still seeding,
// the most uploaded first. It frees nothing unless that is enough.
func (r *Runner) makeRoom(bytes uint64) bool {
	var leftovers, seeds []copyToFree
	if dls, err := r.st.Downloads(false); err == nil {
		for _, dl := range dls {
			if dl.State != store.Done || dl.Seeding || r.seeding[dl.ID] != nil || !r.separateCopy(dl.ID) {
				continue
			}
			files := r.leftoverFiles(dl)
			if size := sizeOf(files); size > 0 {
				leftovers = append(leftovers, copyToFree{dl: dl, files: files, size: size})
			}
		}
	}
	sort.Slice(leftovers, func(i, j int) bool { return leftovers[i].dl.FinishedAt.Before(leftovers[j].dl.FinishedAt) })
	for _, a := range r.seeding {
		if !engine.HasInfo(a.t) || !r.separateCopy(a.dl.ID) {
			continue
		}
		files := r.torrentFiles(a)
		if size := sizeOf(files); size > 0 {
			seeds = append(seeds, copyToFree{dl: a.dl, seed: a, files: files, size: size, ratio: a.ratio()})
		}
	}
	sort.Slice(seeds, func(i, j int) bool { return seeds[i].ratio > seeds[j].ratio })

	candidates := append(leftovers, seeds...)
	var can uint64
	for _, c := range candidates {
		can += c.size
	}
	if can < bytes {
		return false
	}
	var freed uint64
	for _, c := range candidates {
		if freed >= bytes {
			break
		}
		if c.seed != nil {
			// A seed that cannot be stopped keeps its files.
			if err := r.stopSeed(c.seed); err != nil {
				r.warnThrottled("make room", "could not stop seeding to make room in the download folder: %v", err)
				continue
			}
			r.Logf("[%d] stopped seeding early at ratio %.2f, to make room in the download folder", c.dl.ID, c.ratio)
			r.record(store.EventSeeded, c.seed.mediaID, r.mediaTitle(c.seed.mediaID, c.dl.Name),
				fmt.Sprintf("%s: stopped early at ratio %.2f to make room for a new download", c.dl.Name, c.ratio))
		}
		freed += r.dropCopy(c.dl, c.files)
	}
	return freed >= bytes
}

// separateCopy reports whether a download's files are only a copy of what
// is in the library on another disk: every item it brought has its file
// there. On the same disk they are hardlinks, which cost nothing, and stay.
func (r *Runner) separateCopy(downloadID int64) bool {
	items, err := r.st.ItemsOfDownload(downloadID)
	if err != nil || len(items) == 0 {
		return false
	}
	for _, it := range items {
		if it.Path == "" {
			return false
		}
		if _, err := os.Stat(it.Path); err != nil {
			return false
		}
		if sameDisk(r.cfg().DownloadDir, it.Path) {
			return false
		}
	}
	return true
}

// dropCopy deletes a download's files from the download folder when they
// are a separate copy of what the library has, and says how much it freed.
func (r *Runner) dropCopy(dl store.Download, files []string) uint64 {
	if len(files) == 0 || !r.separateCopy(dl.ID) {
		return 0
	}
	size := sizeOf(files)
	if err := importer.Delete(r.cfg(), nil, files); err != nil {
		r.Warnf("[%d] deleting its copy in the download folder: %v", dl.ID, err)
	} else {
		r.Logf("[%d] deleted its copy in the download folder (%s); the library has it", dl.ID, engine.Size(int64(size)))
	}
	r.folderUsedAt = time.Time{} // measure again
	return size
}

// torrentFiles are a torrent's files in the download folder.
func (r *Runner) torrentFiles(a *activeDownload) []string {
	if !engine.HasInfo(a.t) {
		return nil
	}
	var out []string
	for _, f := range a.t.Files() {
		out = append(out, filepath.Join(r.cfg().DownloadDir, f.Path()))
	}
	return out
}

// leftoverFiles are the files left in the download folder by a download
// that no longer runs: under its name, a folder or a single file.
func (r *Runner) leftoverFiles(dl store.Download) []string {
	root := filepath.Join(r.cfg().DownloadDir, dl.Name)
	if dl.Name == "" || filepath.Dir(root) != filepath.Clean(r.cfg().DownloadDir) {
		return nil
	}
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// sizeOf is the space files take on disk.
func sizeOf(files []string) uint64 {
	var n uint64
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			n += disk.Allocated(fi)
		}
	}
	return n
}

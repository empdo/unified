package runner

// .strm files for Jellyfin. With strm_url set, a movie or episode that
// starts downloading shows in Jellyfin at once: a .strm file in the library,
// named as its video will be, holds a link to play it while it downloads
// (see the server's stream.go). Once the download is imported, fails, or is
// cancelled or removed, its .strm files go again; the real file takes the
// place of the .strm.
//
// Which download put which .strm files is kept in the database, so those
// of a download that ended while unified was not running are removed at the
// next start. Only the loop goroutine uses r.strms.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"unified/internal/engine"
	"unified/internal/importer"
	"unified/internal/store"
)

// strmExt is the extension of the files Jellyfin plays a link from.
const strmExt = ".strm"

// loadStrms reads which downloads have .strm files in the library, at the
// start; those not running then are removed at the loop's first round.
func (r *Runner) loadStrms() error {
	strms, err := r.st.StrmFiles()
	if err != nil {
		return err
	}
	r.strms = strms
	return nil
}

// writeStrms puts a .strm file in the library for each item a download that
// has just started brings and the library has no file for yet. An item
// with a file, as one being upgraded, plays from that file already.
func (r *Runner) writeStrms(a *activeDownload) {
	// Those from before a restart are made anew, with the address as it is
	// now.
	cleared := r.clearStrms(a.dl.ID)
	defer func() { r.reportChanged(cleared) }()
	cfg := r.cfg()
	if cfg.StrmURL == "" {
		return
	}
	items, err := r.st.DownloadItems(a.dl.ID)
	if err != nil || len(items) == 0 {
		return
	}
	m, err := r.st.Media(items[0].MediaID)
	if err != nil {
		return
	}
	items = slices.DeleteFunc(items, func(it store.Item) bool { return it.Path != "" })
	plan := importer.Plan(cfg, m, items, a.t.Name(), torrentFiles(a.t))
	if len(plan) == 0 {
		return
	}
	token, err := r.st.StreamToken(a.dl.ID)
	if err != nil {
		r.Warnf("[%d] could not make its stream link for Jellyfin: %v", a.dl.ID, err)
		return
	}
	files := a.t.Files()
	var paths []string
	links := map[string]string{}
	for _, p := range plan {
		if a.skip != nil && a.skip[p.File] {
			continue
		}
		path := strmPath(p.Dest)
		if _, err := os.Stat(p.Dest); err == nil {
			continue // its video is there already, whatever the item says
		}
		paths = append(paths, path)
		links[path] = cfg.StrmURL + "/" + engine.StreamLink(token, p.File, engine.FileName(files[p.File]))
	}
	if len(paths) == 0 {
		return
	}
	// Recorded first, so that whatever of them is written is removed again
	// even should unified stop halfway.
	if err := r.st.SetStrmFiles(a.dl.ID, paths); err != nil {
		r.Warnf("[%d] could not record its .strm files: %v", a.dl.ID, err)
		return
	}
	r.strms[a.dl.ID] = paths
	var written []string
	for _, path := range paths {
		if err := writeStrm(path, links[path]); err != nil {
			r.Warnf("[%d] could not write %s: %v", a.dl.ID, path, err)
			continue
		}
		written = append(written, path)
	}
	if len(written) > 0 {
		r.Logf("[%d] in Jellyfin to play while it downloads: %s", a.dl.ID, strings.Join(written, ", "))
		cleared = append(cleared, written...)
	}
}

// strmPath is the .strm file for a video to be placed at dest: its name
// with the extension .strm, which Jellyfin takes for the same movie or
// episode.
func strmPath(dest string) string {
	return strings.TrimSuffix(dest, filepath.Ext(dest)) + strmExt
}

// writeStrm writes a .strm file holding link, replacing one there, as
// from before a restart, in one go.
func writeStrm(path, link string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(link+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// clearStrms removes a download's .strm files, and the folders that held
// only them, and returns the paths removed, for Jellyfin.
func (r *Runner) clearStrms(id int64) []string {
	paths, ok := r.strms[id]
	if !ok {
		return nil
	}
	cfg := r.cfg()
	roots := []string{cfg.MoviesDir, cfg.TVDir}
	var removed []string
	for _, path := range paths {
		// Only what a download wrote: a .strm in the library folders.
		if filepath.Ext(path) != strmExt || libraryRoot(path, roots) == "" {
			continue
		}
		if err := os.Remove(path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				r.Warnf("[%d] could not remove %s: %v", id, path, err)
			}
			continue
		}
		removed = append(removed, path)
		removeEmptyDirs(filepath.Dir(path), libraryRoot(path, roots))
	}
	if err := r.st.SetStrmFiles(id, nil); err != nil {
		r.warnThrottled("strm", "[%d] could not record its .strm files as removed: %v", id, err)
		return removed // tried again next round
	}
	delete(r.strms, id)
	return removed
}

// sweepStrms removes the .strm files of downloads no longer running: done,
// failed, cancelled, removed, or back in the queue.
func (r *Runner) sweepStrms() {
	for id := range r.strms {
		if _, running := r.active[id]; !running {
			r.reportChanged(r.clearStrms(id))
		}
	}
}

// libraryRoot is the library folder, of roots, that path is in, "" for
// none.
func libraryRoot(path string, roots []string) string {
	for _, root := range roots {
		if root == "" {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return root
		}
	}
	return ""
}

// removeEmptyDirs removes dir if it is empty, then its parents that are,
// up to root, which stays: a movie's or show's folder made only for its
// .strm files goes with them.
func removeEmptyDirs(dir, root string) {
	for dir != root && libraryRoot(dir, []string{root}) != "" {
		if os.Remove(dir) != nil {
			return // not empty, or already gone
		}
		dir = filepath.Dir(dir)
	}
}

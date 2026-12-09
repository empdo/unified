package main

// Wanting movies and episodes in the library again in another quality
// profile's quality: unified looks for a release of a more preferred
// resolution than the file's, and replaces the file once it is imported.

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"unified/internal/config"
	"unified/internal/release"
	"unified/internal/store"
	"unified/internal/subtitles"
)

// fileResolution is the resolution of an item's file: as the release it
// came from was named, else as an MKV's video track tells, else as its
// file's name says. "" when unknown, or it has no file.
func fileResolution(st *store.Store, it store.Item) string {
	if it.Path == "" {
		return ""
	}
	// Pages ask every few seconds: once per version of the file will do.
	fi, err := os.Stat(it.Path)
	if err != nil {
		return ""
	}
	key := resolutionKey{it.Path, it.Download.Int64, fi.Size(), fi.ModTime().UnixNano()}
	if res, ok := resolutions.Load(key); ok {
		return res.(string)
	}
	res := readResolution(st, it)
	resolutions.Store(key, res)
	return res
}

type resolutionKey struct {
	path          string
	download      int64
	size, modTime int64
}

var resolutions sync.Map // resolutionKey → string

func readResolution(st *store.Store, it store.Item) string {
	if it.Download.Valid {
		if res := release.Parse(st.DownloadName(it.Download.Int64)).Resolution; res != "" {
			return res
		}
	}
	if info, err := subtitles.Probe(it.Path); err == nil {
		if res := subtitles.Resolution(info.Width); res != "" {
			return res
		}
	}
	return release.Parse(filepath.Base(it.Path)).Resolution
}

// haveResolution is what a release must beat for some wanted items: the
// best resolution among their files, when all have one, as items wanted in
// better quality do. "" when any has none, so anything accepted will do.
func haveResolution(st *store.Store, items []store.Item) string {
	best, bestRank := "", -1
	for _, it := range items {
		res := fileResolution(st, it)
		if res == "" {
			return ""
		}
		// Ranked by a fixed order, not a profile's, to compare any two.
		if r := resolutionOrder(res); r > bestRank {
			best, bestRank = res, r
		}
	}
	return best
}

func resolutionOrder(res string) int {
	for i, r := range []string{"480p", "576p", "720p", "1080p", "2160p"} {
		if strings.EqualFold(r, res) {
			return i
		}
	}
	return -1
}

// upgradable are the items in the library whose file is not in the quality
// a profile prefers most: what wanting them again would replace.
func upgradable(c *config.Config, st *store.Store, m store.Media, items []store.Item) []store.Item {
	top := c.Profile(m.Profile).Resolutions
	if len(top) == 0 {
		return nil
	}
	var out []store.Item
	for _, it := range items {
		if it.State != store.Imported || it.Path == "" {
			continue
		}
		if res := fileResolution(st, it); !strings.EqualFold(res, top[0]) {
			out = append(out, it)
		}
	}
	return out
}

// autoUpgrade wants an item just imported again when its profile upgrades
// until a resolution its file is below.
func (r *runner) autoUpgrade(m store.Media, it store.Item) {
	until := r.cfg().Profile(m.Profile).UpgradeUntil
	if until == "" {
		return
	}
	res := fileResolution(r.st, it)
	if res == "" || resolutionOrder(res) >= resolutionOrder(until) {
		return
	}
	if err := r.st.WantUpgrade([]int64{it.ID}); err != nil {
		r.logf("%v", err)
		return
	}
	r.logf("%s is %s; looking for %s to replace it", describe(m, []store.Item{it}), res, until)
}

// settleUpgrades stops wanting items being upgraded whose file is in the
// resolution their profile prefers most already, as nothing would be
// better, and returns the others.
func (r *runner) settleUpgrades(items []store.Item) []store.Item {
	var out []store.Item
	for _, it := range items {
		if it.Upgrade && it.Path != "" {
			m, err := r.st.Media(it.MediaID)
			if err == nil {
				top := r.cfg().Profile(m.Profile).Resolutions
				if res := fileResolution(r.st, it); res != "" && len(top) > 0 && strings.EqualFold(res, top[0]) {
					r.st.SetItemWanted(it.ID, false)
					r.logf("%s is in %s already; not looking for better", describe(m, []store.Item{it}), res)
					continue
				}
			}
		}
		out = append(out, it)
	}
	return out
}

// backfillFolders gives movies and shows in the library without a folder
// on record the folder their files are in, as for those added before
// unified kept it, so new files join them rather than a new folder.
func (r *runner) backfillFolders() {
	media, err := r.st.AllMedia()
	if err != nil {
		return
	}
	c := r.cfg()
	for _, m := range media {
		if m.Folder != "" {
			continue
		}
		base := c.MoviesDir
		if m.IsShow() {
			base = c.TVDir
		}
		items, err := r.st.Items(m.ID)
		if err != nil {
			continue
		}
		for _, it := range items {
			if folder := topFolder(base, it.Path); folder != "" {
				if err := r.st.SetFolder(m.ID, folder); err == nil {
					r.logf("%s is in %s", m.Title, folder)
				}
				break
			}
		}
	}
}

// topFolder is the folder right under base that holds path, or "" when
// path is not in one there.
func topFolder(base, path string) string {
	if base == "" || path == "" {
		return ""
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	first, rest, ok := strings.Cut(filepath.ToSlash(rel), "/")
	if !ok || rest == "" {
		return "" // a file straight in base
	}
	return filepath.Join(base, first)
}

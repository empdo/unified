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

// fileHave describes an item's file: its resolution as the release it came
// from was named, else as an MKV's video track tells, else as its file's
// name says; its source and HDR as the release or else the file was named.
// The zero Have when it has no file, or its resolution is unknown.
func fileHave(st *store.Store, it store.Item) release.Have {
	if it.Path == "" {
		return release.Have{}
	}
	// Pages ask every few seconds: once per version of the file will do.
	fi, err := os.Stat(it.Path)
	if err != nil {
		return release.Have{}
	}
	key := resolutionKey{it.Path, it.Download.Int64, fi.Size(), fi.ModTime().UnixNano()}
	if h, ok := resolutions.Load(key); ok {
		return h.(release.Have)
	}
	h := readHave(st, it)
	resolutions.Store(key, h)
	return h
}

type resolutionKey struct {
	path          string
	download      int64
	size, modTime int64
}

var resolutions sync.Map // resolutionKey → release.Have

func readHave(st *store.Store, it store.Item) release.Have {
	info := release.Info{}
	if it.Download.Valid {
		info = release.Parse(st.DownloadName(it.Download.Int64))
	}
	byFile := release.Parse(filepath.Base(it.Path))
	// Only the release's name tells the source and HDR; the file's name is
	// the next best.
	if it.Download.Valid && info.Source == "" && !info.HDR {
		info.Source, info.HDR = byFile.Source, byFile.HDR
	} else if !it.Download.Valid {
		info = byFile
	}
	h := release.Have{Resolution: info.Resolution, Source: info.Source, HDR: info.HDR}
	if h.Resolution == "" {
		// An MKV's video track only tells the resolution.
		if p, err := subtitles.Probe(it.Path); err == nil {
			h.Resolution = subtitles.Resolution(p.Width)
		}
	}
	if h.Resolution == "" {
		h.Resolution = byFile.Resolution
	}
	return h
}

// haveOf is what a release must beat for some wanted items: their best
// resolution, when all have one, as items wanted in better quality do; and
// of the files in it, a WEB source or no HDR when any has so, as a release
// that improves any of them is worth taking. The zero Have when any has no
// resolution, so anything accepted will do.
func haveOf(st *store.Store, items []store.Item) release.Have {
	var haves []release.Have
	best, bestRank := "", -1
	for _, it := range items {
		h := fileHave(st, it)
		if h.Resolution == "" {
			return release.Have{}
		}
		haves = append(haves, h)
		// Ranked by a fixed order, not a profile's, to compare any two.
		if r := resolutionOrder(h.Resolution); r > bestRank {
			best, bestRank = h.Resolution, r
		}
	}
	out := release.Have{Resolution: best, HDR: true}
	for _, h := range haves {
		if resolutionOrder(h.Resolution) != bestRank {
			continue
		}
		if out.Source == "" || release.IsWeb(h.Source) {
			out.Source = h.Source
		}
		out.HDR = out.HDR && h.HDR
	}
	return out
}

func resolutionOrder(res string) int {
	for i, r := range []string{"480p", "576p", "720p", "1080p", "2160p"} {
		if strings.EqualFold(r, res) {
			return i
		}
	}
	return -1
}

// betterPossible tells whether a release could improve on a file in a
// profile: when the file is not in the resolution the profile prefers most,
// or is but is from WEB and the profile upgrades to BluRay, or has no HDR
// and the profile upgrades to HDR.
func betterPossible(p config.Profile, h release.Have) bool {
	if len(p.Resolutions) == 0 {
		return false
	}
	if !strings.EqualFold(h.Resolution, p.Resolutions[0]) {
		return true
	}
	return lacksUpgrade(p, h)
}

// lacksUpgrade tells whether a file lacks what a profile upgrades to in the
// same resolution: BluRay as source, or HDR.
func lacksUpgrade(p config.Profile, h release.Have) bool {
	return p.UpgradeToBluRay && release.IsWeb(h.Source) || p.UpgradeToHDR && !h.HDR
}

// upgradable are the items in the library whose file is not in the quality
// a profile prefers most, nor BluRay or HDR where it asks for those: what
// wanting them again would replace.
func upgradable(c *config.Config, st *store.Store, m store.Media, items []store.Item) []store.Item {
	p := c.Profile(m.Profile)
	var out []store.Item
	for _, it := range items {
		if it.State != store.Imported || it.Path == "" {
			continue
		}
		if betterPossible(p, fileHave(st, it)) {
			out = append(out, it)
		}
	}
	return out
}

// autoUpgrade wants an item just imported again when its profile upgrades
// until a resolution its file is below, or its file reached that but lacks
// the BluRay source or HDR the profile upgrades to.
func (r *runner) autoUpgrade(m store.Media, it store.Item) {
	p := r.cfg().Profile(m.Profile)
	if p.UpgradeUntil == "" {
		return
	}
	h := fileHave(r.st, it)
	res := h.Resolution
	if res == "" {
		return
	}
	until := p.UpgradeUntil
	if resolutionOrder(res) >= resolutionOrder(until) && !lacksUpgrade(p, h) {
		return
	}
	if err := r.st.WantUpgrade([]int64{it.ID}); err != nil {
		r.warnf("%v", err)
		return
	}
	r.logf("%s is %s; looking for %s to replace it", describe(m, []store.Item{it}), res, until)
}

// settleUpgrades stops wanting items being upgraded whose file is in the
// resolution their profile prefers most already, and has the BluRay source
// and HDR it upgrades to, as nothing would be better, and returns the
// others.
func (r *runner) settleUpgrades(items []store.Item) []store.Item {
	var out []store.Item
	for _, it := range items {
		if it.Upgrade && it.Path != "" {
			m, err := r.st.Media(it.MediaID)
			if err == nil {
				p := r.cfg().Profile(m.Profile)
				if h := fileHave(r.st, it); h.Resolution != "" && !betterPossible(p, h) {
					if err := r.st.SetItemWanted(it.ID, false); err != nil {
						r.warnf("could not stop looking for better quality for %s: %v", describe(m, []store.Item{it}), err)
					}
					r.logf("%s is in %s already; not looking for better", describe(m, []store.Item{it}), h.Resolution)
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

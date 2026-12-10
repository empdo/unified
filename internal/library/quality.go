package library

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

// FileHave describes an item's file: its resolution as the release it came
// from was named, else as an MKV's video track tells, else as its file's
// name says; its source and HDR as the release or else the file was named.
// The zero Have when it has no file, or its resolution is unknown.
func FileHave(st *store.Store, it store.Item) release.Have {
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

// HaveOf is what a release must beat for some wanted items: their best
// resolution, when all have one, as items wanted in better quality do; and
// of the files in it, a WEB source or no HDR when any has so, as a release
// that improves any of them is worth taking. The zero Have when any has no
// resolution, so anything accepted will do.
func HaveOf(st *store.Store, items []store.Item) release.Have {
	var haves []release.Have
	best, bestRank := "", -1
	for _, it := range items {
		h := FileHave(st, it)
		if h.Resolution == "" {
			return release.Have{}
		}
		haves = append(haves, h)
		// Ranked by a fixed order, not a profile's, to compare any two.
		if r := ResolutionOrder(h.Resolution); r > bestRank {
			best, bestRank = h.Resolution, r
		}
	}
	out := release.Have{Resolution: best, HDR: true}
	for _, h := range haves {
		if ResolutionOrder(h.Resolution) != bestRank {
			continue
		}
		if out.Source == "" || release.IsWeb(h.Source) {
			out.Source = h.Source
		}
		out.HDR = out.HDR && h.HDR
	}
	return out
}

func ResolutionOrder(res string) int {
	for i, r := range []string{"480p", "576p", "720p", "1080p", "2160p"} {
		if strings.EqualFold(r, res) {
			return i
		}
	}
	return -1
}

// BetterPossible tells whether a release could improve on a file in a
// profile: when the file is not in the resolution the profile prefers most,
// or is but is from WEB and the profile upgrades to BluRay, or has no HDR
// and the profile upgrades to HDR.
func BetterPossible(p config.Profile, h release.Have) bool {
	if len(p.Resolutions) == 0 {
		return false
	}
	if !strings.EqualFold(h.Resolution, p.Resolutions[0]) {
		return true
	}
	return LacksUpgrade(p, h)
}

// LacksUpgrade tells whether a file lacks what a profile upgrades to in the
// same resolution: BluRay as source, or HDR.
func LacksUpgrade(p config.Profile, h release.Have) bool {
	return p.UpgradeToBluRay && release.IsWeb(h.Source) || p.UpgradeToHDR && !h.HDR
}

// Upgradable are the items in the library whose file is not in the quality
// a profile prefers most, nor BluRay or HDR where it asks for those: what
// wanting them again would replace.
func Upgradable(c *config.Config, st *store.Store, m store.Media, items []store.Item) []store.Item {
	p := c.Profile(m.Profile)
	var out []store.Item
	for _, it := range items {
		if it.State != store.Imported || it.Path == "" {
			continue
		}
		if BetterPossible(p, FileHave(st, it)) {
			out = append(out, it)
		}
	}
	return out
}

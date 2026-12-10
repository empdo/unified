package runner

// Wanting movies and episodes in the library again in another quality
// profile's quality: unified looks for a release of a more preferred
// resolution than the file's, and replaces the file once it is imported.

import (
	"path/filepath"
	"strings"

	"unified/internal/library"
	"unified/internal/store"
)

// autoUpgrade wants an item just imported again when its profile upgrades
// until a resolution its file is below, or its file reached that but lacks
// the BluRay source or HDR the profile upgrades to.
func (r *Runner) autoUpgrade(m store.Media, it store.Item) {
	p := r.cfg().Profile(m.Profile)
	if p.UpgradeUntil == "" {
		return
	}
	h := library.FileHave(r.st, it)
	res := h.Resolution
	if res == "" {
		return
	}
	until := p.UpgradeUntil
	if library.ResolutionOrder(res) >= library.ResolutionOrder(until) && !library.LacksUpgrade(p, h) {
		return
	}
	if err := r.st.WantUpgrade([]int64{it.ID}); err != nil {
		r.Warnf("%v", err)
		return
	}
	r.Logf("%s is %s; looking for %s to replace it", library.Describe(m, []store.Item{it}), res, until)
}

// settleUpgrades stops wanting items being upgraded whose file is in the
// resolution their profile prefers most already, and has the BluRay source
// and HDR it upgrades to, as nothing would be better, and returns the
// others.
func (r *Runner) settleUpgrades(items []store.Item) []store.Item {
	var out []store.Item
	for _, it := range items {
		if it.Upgrade && it.Path != "" {
			m, err := r.st.Media(it.MediaID)
			if err == nil {
				p := r.cfg().Profile(m.Profile)
				if h := library.FileHave(r.st, it); h.Resolution != "" && !library.BetterPossible(p, h) {
					if err := r.st.SetItemWanted(it.ID, false); err != nil {
						r.Warnf("could not stop looking for better quality for %s: %v", library.Describe(m, []store.Item{it}), err)
					}
					r.Logf("%s is in %s already; not looking for better", library.Describe(m, []store.Item{it}), h.Resolution)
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
func (r *Runner) backfillFolders() {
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
					r.Logf("%s is in %s", m.Title, folder)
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

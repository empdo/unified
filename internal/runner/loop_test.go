package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unified/internal/importer"

	"unified/internal/store"
)

func TestBySeason(t *testing.T) {
	items := []store.Item{
		{ID: 1, MediaID: 1, Season: 1, Episode: 1},
		{ID: 2, MediaID: 2},
		{ID: 3, MediaID: 1, Season: 1, Episode: 2},
		{ID: 4, MediaID: 1, Season: 2, Episode: 1},
		// Releases number it season 2, as a scene mapping says.
		{ID: 5, MediaID: 1, Season: 1, Episode: 13, SceneSeason: 2, SceneEpisode: 1},
	}
	var got [][]int64
	for _, g := range bySeason(items) {
		var ids []int64
		for _, it := range g.items {
			ids = append(ids, it.ID)
		}
		got = append(got, ids)
	}
	if want := "[[1 3] [2] [4 5]]"; fmt.Sprint(got) != want {
		t.Errorf("groups %v, want %s", got, want)
	}
}

// wantedShow adds a show with a season of episodes, all wanted and aired.
func wantedShow(t *testing.T, r *Runner, title string, episodes int) []store.Item {
	id, _ := r.st.AddMedia(store.Media{Kind: "show", TMDBID: 7, Title: title, Year: 2020})
	for e := 1; e <= episodes; e++ {
		r.st.UpsertItem(id, 1, e, "", "2020-01-01", true)
	}
	items, _ := r.st.Items(id)
	return items
}

func TestSearchGrabsTheBest(t *testing.T) {
	r := loopRunner(t, fakeIndexer(t,
		"Film.2020.720p.WEB-DL.x264-SMALL",
		"Film.2020.1080p.WEB-DL.x264-BEST",
		"Film.2020.1080p.HDCAM.x264-CAM",
		"Film.2020.1080p.WEB-DL.DUBBED.x264-DUB",
	))
	film := wantedMovie(t, r, "Film", 2020)
	if err := r.grabWanted(); err != nil {
		t.Fatal(err)
	}
	dls, _ := r.st.Downloads(false)
	if len(dls) != 1 || dls[0].Name != "Film.2020.1080p.WEB-DL.x264-BEST" {
		t.Fatalf("downloads %+v", dls)
	}
	if got, _ := r.st.Item(film.ID); got.State != store.Downloading {
		t.Errorf("film %s", got.State)
	}
	if evs, _ := r.st.History(store.HistoryQuery{Events: []string{store.EventGrabbed}, Limit: 5}); len(evs) != 1 {
		t.Errorf("history %+v", evs)
	}
}

func TestSearchPrefersSeasonPack(t *testing.T) {
	r := loopRunner(t, fakeIndexer(t,
		"Show.S01E01.1080p.WEB.h264-EP",
		"Show.S01.1080p.WEB.h264-PACK",
	))
	items := wantedShow(t, r, "Show", 3)
	if err := r.grabWanted(); err != nil {
		t.Fatal(err)
	}
	dls, _ := r.st.Downloads(false)
	if len(dls) != 1 || dls[0].Name != "Show.S01.1080p.WEB.h264-PACK" {
		t.Fatalf("downloads %+v", dls)
	}
	for _, it := range items {
		if got, _ := r.st.Item(it.ID); got.State != store.Downloading || got.Download.Int64 != dls[0].ID {
			t.Errorf("episode %d: %+v", it.Episode, got)
		}
	}
}

func TestSearchEpisodesWithoutPack(t *testing.T) {
	r := loopRunner(t, fakeIndexer(t,
		"Show.S01E01.1080p.WEB.h264-EP",
		"Show.S01E02.1080p.WEB.h264-EP",
	))
	items := wantedShow(t, r, "Show", 3)
	if err := r.grabWanted(); err != nil {
		t.Fatal(err)
	}
	states := map[int]string{}
	for _, it := range items {
		got, _ := r.st.Item(it.ID)
		states[got.Episode] = got.State
	}
	// The third has no release: it waits, and is not searched again until
	// its turn comes.
	third, _ := r.st.Item(items[2].ID)
	if states[1] != store.Downloading || states[2] != store.Downloading || states[3] != store.Wanted || third.SearchMisses != 1 {
		t.Errorf("states %v, third searched in vain %d times", states, third.SearchMisses)
	}
	if s := r.Searches()[items[2].ID]; s.State != "notFound" {
		t.Errorf("search of the third: %+v", s)
	}
}

func TestSearchWithoutIndexers(t *testing.T) {
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)
	if err := r.grabWanted(); err != nil {
		t.Fatal(err)
	}
	if s := r.Searches()[film.ID]; s.State != "notFound" || s.Note != "No indexers are set up" {
		t.Errorf("search %+v", s)
	}
}

// A download none of whose files is what was wanted fails, and its release
// is blocklisted, so another is looked for.
func TestImportOfNothingWanted(t *testing.T) {
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)
	dl, _ := r.st.CreateDownload(fmt.Sprintf("%040x", 5), "Film.2020.1080p-GRP", "magnet:", []int64{film.ID})
	m, _ := r.st.Media(film.MediaID)
	it, _ := r.st.Item(film.ID)
	tor, _ := r.eng.Add(magnet(5))
	a := &activeDownload{dl: dl, t: tor, mediaID: m.ID}
	if _, err := r.finishImport(importDone{a: a, m: m, items: []store.Item{it}}); err != nil {
		t.Fatal(err)
	}
	if !r.st.Blocked(dl.Name) {
		t.Error("not blocklisted")
	}
	if got, _ := r.st.Item(film.ID); got.State != store.Wanted {
		t.Errorf("film %s, want wanted again", got.State)
	}
}

func TestFits(t *testing.T) {
	r := loopRunner(t)
	if ok, _ := r.fits(1 << 20); !ok {
		t.Error("a small release does not fit with no limits")
	}
	// Keeping more free than the disk has: nothing fits.
	r.cfg().MinFreeGB = 1 << 20
	if ok, why := r.fits(1 << 20); ok || why != "free" {
		t.Errorf("past the free space: %v %q", ok, why)
	}
	// The download folder's limit, with nothing to make room with.
	r.cfg().MinFreeGB = 0
	os.MkdirAll(r.cfg().DownloadDir, 0o755)
	r.cfg().MaxDownloadGB = 0.001
	if ok, why := r.fits(10 << 20); ok || why != "folder" {
		t.Errorf("past the folder limit: %v %q", ok, why)
	}
}

// A show added before unified kept folders, in a folder of its own name:
// on start it gets that folder, and new episodes go there.
func TestBackfillFolders(t *testing.T) {
	r := loopRunner(t)
	cfg := r.cfg()
	id, _ := r.st.AddMedia(store.Media{Kind: "show", TMDBID: 1405, Title: "Dexter", Year: 2006})
	r.st.UpsertItem(id, 1, 1, "Dexter", "2006-10-01", false)
	r.st.UpsertItem(id, 9, 1, "Cold Snap", "2021-11-07", true)
	items, _ := r.st.Items(id)
	old := filepath.Join(cfg.TVDir, "Dexter", "Season 1", "Dexter.S01E01.mkv")
	os.MkdirAll(filepath.Dir(old), 0o755)
	os.WriteFile(old, []byte("x"), 0o644)
	r.st.SetImported(items[0].ID, old)

	r.backfillFolders()
	m, _ := r.st.Media(id)
	if m.Folder != filepath.Join(cfg.TVDir, "Dexter") {
		t.Fatalf("folder %q", m.Folder)
	}
	// The new episode's file goes into that folder, as Season 9.
	dl := filepath.Join(cfg.DownloadDir, "Dexter.S09E01.1080p.WEB.h264-GRP", "Dexter.S09E01.mkv")
	os.MkdirAll(filepath.Dir(dl), 0o755)
	os.WriteFile(dl, make([]byte, 64<<10), 0o644)
	results, err := importer.Import(cfg, m, items[1:], "Dexter.S09E01.1080p.WEB.h264-GRP",
		[]importer.File{{Path: "Dexter.S09E01.1080p.WEB.h264-GRP/Dexter.S09E01.mkv", Size: 64 << 10}})
	if err != nil || len(results) != 1 {
		t.Fatalf("import: %v %v", results, err)
	}
	if want := filepath.Join(cfg.TVDir, "Dexter", "Season 9", "Dexter - S09E01 - Cold Snap.mkv"); results[0].Dest != want {
		t.Errorf("new episode at %s, want %s", results[0].Dest, want)
	}

	for path, want := range map[string]string{
		filepath.Join(cfg.TVDir, "Show", "S1", "e.mkv"): filepath.Join(cfg.TVDir, "Show"),
		filepath.Join(cfg.TVDir, "loose.mkv"):           "",
		"/elsewhere/Show/e.mkv":                         "",
	} {
		if got := topFolder(cfg.TVDir, path); got != want {
			t.Errorf("topFolder(%s) = %q, want %q", path, got, want)
		}
	}
}

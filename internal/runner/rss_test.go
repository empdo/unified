package runner

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"unified/internal/config"
	"unified/internal/library"
	"unified/internal/store"
	"unified/internal/torznab"
)

// magnet makes a magnet link with a made-up info hash.
func magnet(n int) string {
	return fmt.Sprintf("magnet:?xt=urn:btih:%040x", n)
}

// fakeIndexer serves a Torznab feed of the given release names, all with
// seeders, for searches with or without words.
func fakeIndexer(t *testing.T, names ...string) config.Indexer {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		b.WriteString(`<?xml version="1.0"?><rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel>`)
		for i, n := range names {
			fmt.Fprintf(&b, `<item><title>%s</title><link>%s</link><size>%d</size>`+
				`<torznab:attr name="seeders" value="50"/></item>`, n, strings.ReplaceAll(magnet(i+1), "&", "&amp;"), 1<<30)
		}
		b.WriteString(`</channel></rss>`)
		w.Write([]byte(b.String()))
	}))
	t.Cleanup(srv.Close)
	return config.Indexer{Name: "fake", URL: srv.URL}
}

// loopRunner is a runner with a torrent engine and a fresh library, as the
// loop has it.
func loopRunner(t *testing.T, indexers ...config.Indexer) *Runner {
	dir := t.TempDir()
	cfg := &config.Config{
		Startup: config.Startup{
			DataDir: filepath.Join(dir, "data"), DownloadDir: filepath.Join(dir, "dl"),
			MoviesDir: filepath.Join(dir, "movies"), TVDir: filepath.Join(dir, "tv"),
		},
		Settings: config.Settings{
			Quality:  config.Quality{Resolutions: []string{"1080p", "720p"}, AvoidDubbed: true},
			Indexers: indexers,
		},
	}
	cfg.Profiles = config.DefaultProfiles(cfg.Quality)
	os.MkdirAll(cfg.DataDir, 0o755)
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	r := newSeedRunner(t, cfg, st)
	old := searchPause
	searchPause = 0
	t.Cleanup(func() { searchPause = old })
	r.searches = map[int64]ItemSearch{}
	return r
}

// wantedMovie adds a movie to the library, wanted.
func wantedMovie(t *testing.T, r *Runner, title string, year int) store.Item {
	id, _ := r.st.AddMedia(store.Media{Kind: "movie", TMDBID: year, Title: title, Year: year})
	r.st.UpsertItem(id, 0, 0, title, "", true)
	items, _ := r.st.Items(id)
	return items[0]
}

func TestRSSGrabsWhatIsWanted(t *testing.T) {
	ix := fakeIndexer(t,
		"Other.Film.2021.1080p.WEB-DL.x264-GRP",
		"Film.2020.720p.WEB-DL.x264-SMALL",
		"Film.2020.1080p.WEB-DL.x264-BEST",
		"Film.2020.1080p.HDCAM.x264-CAM",
	)
	r := loopRunner(t, ix)
	film := wantedMovie(t, r, "Film", 2020)
	unwanted := wantedMovie(t, r, "Elsewhere", 2019)

	r.checkRSS()

	got, _ := r.st.Item(film.ID)
	if got.State != store.Downloading {
		t.Fatalf("film %s, want downloading", got.State)
	}
	dls, _ := r.st.Downloads(false)
	if len(dls) != 1 || dls[0].Name != "Film.2020.1080p.WEB-DL.x264-BEST" {
		t.Errorf("downloads %+v", dls)
	}
	if other, _ := r.st.Item(unwanted.ID); other.State != store.Wanted {
		t.Errorf("a movie not in the feed: %s", other.State)
	}
}

// A season pack in a feed is grabbed for the episodes of its season still
// wanted, as a search would, also when the rest are in the library; with
// only one wanted, that one's own release is.
func TestRSSGrabsPackForPartOfASeason(t *testing.T) {
	ix := fakeIndexer(t,
		"Show.S01E02.1080p.WEB.h264-EP",
		"Show.S01.1080p.WEB.h264-PACK",
		"Other.S01E02.1080p.WEB.h264-EP",
		"Other.S01.1080p.WEB.h264-PACK",
	)
	r := loopRunner(t, ix)
	items := wantedShow(t, r, "Show", 3)
	r.st.SetImported(items[0].ID, filepath.Join(r.cfg().TVDir, "Show", "S01E01.mkv"))
	id, _ := r.st.AddMedia(store.Media{Kind: "show", TMDBID: 8, Title: "Other", Year: 2020})
	for e := 1; e <= 3; e++ {
		r.st.UpsertItem(id, 1, e, "", "2020-01-01", e == 2)
	}

	r.checkRSS()

	dls, _ := r.st.Downloads(false)
	names := map[string]bool{}
	for _, dl := range dls {
		names[dl.Name] = true
	}
	if len(dls) != 2 || !names["Show.S01.1080p.WEB.h264-PACK"] || !names["Other.S01E02.1080p.WEB.h264-EP"] {
		t.Fatalf("downloads %+v, want Show's pack and Other's episode", dls)
	}
	for _, it := range items[1:] {
		if got, _ := r.st.Item(it.ID); got.State != store.Downloading {
			t.Errorf("episode %d is %s, want downloading", it.Episode, got.State)
		}
	}
	if got, _ := r.st.Item(items[0].ID); got.State != store.Imported {
		t.Errorf("the episode in the library is %s", got.State)
	}
}

func TestRSSReplacesWithProper(t *testing.T) {
	ix := fakeIndexer(t,
		"Show.S01E02.PROPER.1080p.WEB.h264-OTHER", // another group
		"Show.S01E02.REPACK.720p.WEB.h264-GRP",    // another resolution
		"Show.S01E02.PROPER.1080p.WEB.h264-GRP",
	)
	r := loopRunner(t, ix)
	id, _ := r.st.AddMedia(store.Media{Kind: "show", TMDBID: 1, Title: "Show", Year: 2020})
	r.st.UpsertItem(id, 1, 2, "", "2020-01-08", true)
	items, _ := r.st.Items(id)
	dl, _ := r.st.CreateDownload(fmt.Sprintf("%040x", 99), "Show.S01E02.1080p.WEB.h264-GRP", "magnet:", []int64{items[0].ID})
	r.st.SetImported(items[0].ID, filepath.Join(r.cfg().TVDir, "Show", "S01E02.mkv"))
	r.st.FinishDownload(dl.ID)

	r.checkRSS()

	got, _ := r.st.Item(items[0].ID)
	dls, _ := r.st.Downloads(true)
	if got.State != store.Downloading || len(dls) != 1 || dls[0].Name != "Show.S01E02.PROPER.1080p.WEB.h264-GRP" {
		t.Fatalf("item %s, downloads %+v", got.State, dls)
	}
	// Failing, it leaves the file in the library, not wanted.
	r.st.FailDownload(dls[0].ID, "stalled", time.Time{})
	if got, _ := r.st.Item(items[0].ID); got.State != store.Imported || got.Path == "" {
		t.Errorf("after the PROPER failed: %+v", got)
	}
}

// A torrent whose files are a program, not a film, is turned down once its
// files are known, before anything is downloaded.
func TestFakeTorrentTurnedDown(t *testing.T) {
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)

	root := filepath.Join(t.TempDir(), "Film.2020.1080p.WEB-DL.x264-FAKE")
	os.MkdirAll(root, 0o755)
	os.WriteFile(filepath.Join(root, "Film.2020.1080p.mkv.exe"), make([]byte, 40<<10), 0o644)
	os.WriteFile(filepath.Join(root, "readme.txt"), []byte("run it"), 0o644)
	info := metainfo.Info{PieceLength: 16 << 10}
	if err := info.BuildFromFilePath(root); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{}
	mi.InfoBytes, _ = bencode.Marshal(info)
	source := filepath.Join(r.cfg().DataDir, "fake.torrent")
	f, _ := os.Create(source)
	mi.Write(f)
	f.Close()

	dl, err := r.st.CreateDownload(mi.HashInfoBytes().HexString(), filepath.Base(root), source, []int64{film.ID})
	if err != nil {
		t.Fatal(err)
	}
	tor, err := r.eng.Add(source)
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	a := &activeDownload{dl: dl, mediaID: film.MediaID, t: tor, added: time.Now(), maxConns: -1}
	r.active[dl.ID] = a

	done, err := r.step(a)
	if err != nil || !done || a.started {
		t.Fatalf("step: done %v, err %v, started %v", done, err, a.started)
	}
	if !r.st.Blocked(dl.Name) {
		t.Error("the fake is not blocklisted")
	}
	if got, _ := r.st.Item(film.ID); got.State != store.Wanted {
		t.Errorf("film %s, want wanted again", got.State)
	}
}

func TestUpgradeUntil(t *testing.T) {
	r := loopRunner(t)
	id, _ := r.st.AddMedia(store.Media{Kind: "movie", TMDBID: 1, Title: "Film", Year: 2020, Profile: "4k"})
	r.st.UpsertItem(id, 0, 0, "Film", "", true)
	items, _ := r.st.Items(id)
	file := filepath.Join(r.cfg().MoviesDir, "Film (2020)", "Film (2020).mkv")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("x"), 0o644)
	m, _ := r.st.Media(id)

	// Imported in 1080p, the fallback: wanted again for 2160p.
	dl, _ := r.st.CreateDownload(fmt.Sprintf("%040x", 1), "Film.2020.1080p.WEB-DL.x264-GRP", "magnet:", []int64{items[0].ID})
	r.st.SetImported(items[0].ID, file)
	it, _ := r.st.Item(items[0].ID)
	r.autoUpgrade(m, it)
	if it, _ = r.st.Item(items[0].ID); it.State != store.Wanted || !it.Upgrade {
		t.Fatalf("after a 1080p import: %+v", it)
	}
	_ = dl

	// Its file in 2160p already, as when found so: it settles.
	r.st.CreateDownload(fmt.Sprintf("%040x", 2), "Film.2020.2160p.WEB-DL.HDR.x265-GRP", "magnet:", []int64{items[0].ID})
	r.st.SetImported(items[0].ID, file)
	r.st.WantUpgrade([]int64{items[0].ID})
	it, _ = r.st.Item(items[0].ID)
	if left := r.settleUpgrades([]store.Item{it}); len(left) != 0 {
		t.Errorf("still wanted: %+v", left)
	}
	if it, _ = r.st.Item(items[0].ID); it.State != store.Imported || it.Upgrade {
		t.Errorf("after settling: %+v", it)
	}
}

func TestUpgradeToHDRAndBluRay(t *testing.T) {
	r := loopRunner(t)
	id, _ := r.st.AddMedia(store.Media{Kind: "movie", TMDBID: 1, Title: "Film", Year: 2020, Profile: "4k"})
	r.st.UpsertItem(id, 0, 0, "Film", "", true)
	items, _ := r.st.Items(id)
	file := filepath.Join(r.cfg().MoviesDir, "Film (2020)", "Film (2020).mkv")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("x"), 0o644)
	m, _ := r.st.Media(id)
	state := func() store.Item { it, _ := r.st.Item(items[0].ID); return it }

	// 2160p without HDR: the default 4K HDR profile wants HDR.
	r.st.CreateDownload(fmt.Sprintf("%040x", 1), "Film.2020.2160p.WEB-DL.x265-GRP", "magnet:", []int64{items[0].ID})
	r.st.SetImported(items[0].ID, file)
	r.autoUpgrade(m, state())
	if it := state(); it.State != store.Wanted || !it.Upgrade {
		t.Fatalf("2160p without HDR: %+v", it)
	}
	if got := library.HaveOf(r.st, []store.Item{state()}); got.Resolution != "2160p" || got.HDR || got.Source != "WEB-DL" {
		t.Errorf("have: %+v", got)
	}
	if left := r.settleUpgrades([]store.Item{state()}); len(left) != 1 {
		t.Errorf("settled without HDR: %+v", left)
	}

	// With HDR, nothing is better: it settles, and is not upgradable.
	r.st.CreateDownload(fmt.Sprintf("%040x", 2), "Film.2020.2160p.WEB-DL.HDR.x265-GRP", "magnet:", []int64{items[0].ID})
	r.st.SetImported(items[0].ID, file)
	r.st.WantUpgrade([]int64{items[0].ID})
	if left := r.settleUpgrades([]store.Item{state()}); len(left) != 0 {
		t.Errorf("still wanted with HDR: %+v", left)
	}
	if up := library.Upgradable(r.cfg(), r.st, m, []store.Item{state()}); len(up) != 0 {
		t.Errorf("upgradable with HDR: %+v", up)
	}

	// A profile upgrading to BluRay finds a WEB file with HDR upgradable.
	cfg := *r.cfg()
	cfg.Profiles = append([]config.Profile(nil), cfg.Profiles...)
	for i := range cfg.Profiles {
		cfg.Profiles[i].UpgradeToBluRay = true
	}
	if up := library.Upgradable(&cfg, r.st, m, []store.Item{state()}); len(up) != 1 {
		t.Errorf("WEB with BluRay wanted: %+v", up)
	}
}

func TestFeedGap(t *testing.T) {
	r := loopRunner(t)
	var said []string
	feed := func(names ...string) []torznab.Release {
		var out []torznab.Release
		for _, n := range names {
			out = append(out, torznab.Release{Title: n})
		}
		return out
	}
	r.noteFeedGap("ix", feed("a", "b"))
	r.noteFeedGap("ix", feed("b", "c")) // overlaps: nothing missed
	r.noteFeedGap("ix", feed("x", "y")) // none left: some missed
	r.noteFeedGap("ix", feed("p", "q")) // again, but told within the hour
	for _, l := range r.Snapshot().Log {
		if strings.Contains(l, "published more than its feed holds") {
			said = append(said, l)
		}
	}
	if len(said) != 1 {
		t.Errorf("told %d times: %v", len(said), said)
	}
}

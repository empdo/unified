package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"unified/internal/config"
	"unified/internal/engine"
	"unified/internal/store"
)

// seedRunner has a finished download of a movie that was still seeding when
// unified stopped, with its file in the download directory.
func seedRunner(t *testing.T) (*config.Config, *store.Store, store.Download, string) {
	dir := t.TempDir()
	cfg := &config.Config{
		Startup: config.Startup{
			DataDir: filepath.Join(dir, "data"), DownloadDir: filepath.Join(dir, "dl"),
			MoviesDir: filepath.Join(dir, "movies"), TVDir: filepath.Join(dir, "tv"),
		},
		Settings: config.Settings{SeedRatio: 1},
	}
	file := filepath.Join(cfg.DownloadDir, "Film.2020.1080p.mkv")
	os.MkdirAll(cfg.DownloadDir, 0o755)
	if err := os.WriteFile(file, make([]byte, 100<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 16 << 10}
	if err := info.BuildFromFilePath(file); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{}
	var err error
	if mi.InfoBytes, err = bencode.Marshal(info); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(cfg.DataDir, 0o755)
	source := filepath.Join(cfg.DataDir, "film.torrent")
	f, _ := os.Create(source)
	mi.Write(f)
	f.Close()

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	id, _ := st.AddMedia(store.Media{Kind: "movie", TMDBID: 1, Title: "Film", Year: 2020})
	st.UpsertItem(id, 0, 0, "Film", "", true)
	items, _ := st.Items(id)
	dl, err := st.CreateDownload(mi.HashInfoBytes().HexString(), "Film.2020.1080p", source, []int64{items[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	st.SetImported(items[0].ID, filepath.Join(cfg.MoviesDir, "Film (2020)", "Film (2020).mkv"))
	st.FinishDownload(dl.ID)
	st.SetSeeding(dl.ID, true)
	// Half its size uploaded before the restart.
	st.SetTransferred(dl.ID, 100<<10, 50<<10)
	return cfg, st, dl, file
}

func newSeedRunner(t *testing.T, cfg *config.Config, st *store.Store) *Runner {
	eng, err := engine.New(cfg.DownloadDir, filepath.Join(cfg.DataDir, "torrents"), 0, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	return &Runner{
		ctx: context.Background(), cfg: func() *config.Config { return cfg }, st: st, eng: eng,
		active: map[int64]*activeDownload{}, seeding: map[int64]*activeDownload{}, strms: map[int64][]string{},
	}
}

func TestResumeSeeds(t *testing.T) {
	cfg, st, dl, _ := seedRunner(t)
	r := newSeedRunner(t, cfg, st)
	if err := r.resumeSeeds(); err != nil {
		t.Fatal(err)
	}
	a := r.seeding[dl.ID]
	if a == nil {
		t.Fatal("not seeding after a restart")
	}
	if a.mediaID == 0 || a.seedSince.IsZero() {
		t.Errorf("seed: media %d, since %v", a.mediaID, a.seedSince)
	}
	<-a.t.GotInfo()
	// Its ratio counts what it uploaded before the restart.
	if ratio := a.ratio(); ratio < 0.49 || ratio > 0.51 {
		t.Errorf("ratio %.2f, want 0.5", ratio)
	}
	r.stopSeeding()
	if r.seeding[dl.ID] == nil {
		t.Fatal("stopped seeding with its file in place")
	}
	if seeds, _ := st.SeedingDownloads(); len(seeds) != 1 {
		t.Errorf("seeding in the store: %+v", seeds)
	}
}

func TestResumeSeedsWithoutFiles(t *testing.T) {
	cfg, st, dl, file := seedRunner(t)
	os.Remove(file)
	r := newSeedRunner(t, cfg, st)
	if err := r.resumeSeeds(); err != nil {
		t.Fatal(err)
	}
	a := r.seeding[dl.ID]
	if a == nil {
		t.Fatal("not added back")
	}
	select {
	case <-a.t.GotInfo():
	case <-time.After(5 * time.Second):
		t.Fatal("no info from a .torrent file")
	}
	r.stopSeeding()
	if r.seeding[dl.ID] != nil {
		t.Error("still seeding without its file")
	}
	if seeds, _ := st.SeedingDownloads(); len(seeds) != 0 {
		t.Errorf("seeding again on the next start: %+v", seeds)
	}
}

// seedingInLibrary resumes the seed of seedRunner at half its ratio, with the
// seed ratio at 0.4 so that it is due to stop, and links the library file to
// the download's file when link is set.
func seedingInLibrary(t *testing.T, link bool) (*Runner, store.Download) {
	cfg, st, dl, file := seedRunner(t)
	cfg.SeedRatio = 0.4
	if link {
		items, _ := st.ItemsOfDownload(dl.ID)
		os.MkdirAll(filepath.Dir(items[0].Path), 0o755)
		if err := os.Link(file, items[0].Path); err != nil {
			t.Fatal(err)
		}
	}
	r := newSeedRunner(t, cfg, st)
	if err := r.resumeSeeds(); err != nil {
		t.Fatal(err)
	}
	<-r.seeding[dl.ID].t.GotInfo()
	return r, dl
}

func TestSeedWhileInLibrary(t *testing.T) {
	r, dl := seedingInLibrary(t, true)
	r.cfg().SeedWhileInLibrary = true
	r.stopSeeding()
	if r.seeding[dl.ID] == nil {
		t.Fatal("stopped seeding a file that is hardlinked into the library")
	}
	// The answer is kept for a minute, then checked again.
	a := r.seeding[dl.ID]
	items, _ := r.st.ItemsOfDownload(dl.ID)
	os.Remove(items[0].Path)
	r.stopSeeding()
	if r.seeding[dl.ID] == nil {
		t.Fatal("checked the library again within a minute")
	}
	a.inLibraryChecked = time.Now().Add(-2 * time.Minute)
	r.stopSeeding()
	if r.seeding[dl.ID] != nil {
		t.Error("still seeding after the library file went")
	}
}

func TestSeedWhileInLibraryOff(t *testing.T) {
	r, dl := seedingInLibrary(t, true)
	r.stopSeeding()
	if r.seeding[dl.ID] != nil {
		t.Error("kept seeding past the ratio with the option off")
	}
}

func TestSeedWithoutHardlink(t *testing.T) {
	r, dl := seedingInLibrary(t, false)
	r.cfg().SeedWhileInLibrary = true
	r.stopSeeding()
	if r.seeding[dl.ID] != nil {
		t.Error("kept seeding past the ratio without a library file")
	}
}

func TestSeedDays(t *testing.T) {
	r, dl := seedingInLibrary(t, false)
	r.cfg().SeedRatio = 0
	r.cfg().SeedDays = 2
	a := r.seeding[dl.ID]
	a.seedSince = time.Now().Add(-47 * time.Hour)
	r.stopSeeding()
	if r.seeding[dl.ID] == nil {
		t.Fatal("stopped before the days were up")
	}
	a.seedSince = time.Now().Add(-49 * time.Hour)
	r.stopSeeding()
	if r.seeding[dl.ID] != nil {
		t.Error("still seeding after the days were up")
	}
}

func TestMinSeedHours(t *testing.T) {
	r, dl := seedingInLibrary(t, false)
	r.cfg().MinSeedHours = 10
	a := r.seeding[dl.ID]
	a.seedSince = time.Now().Add(-9 * time.Hour)
	r.stopSeeding()
	if r.seeding[dl.ID] == nil {
		t.Fatal("stopped by ratio before the minimum hours")
	}
	a.seedSince = time.Now().Add(-11 * time.Hour)
	r.stopSeeding()
	if r.seeding[dl.ID] != nil {
		t.Error("still seeding past the ratio after the minimum hours")
	}
}

// seedingFrom is seedingInLibrary without a link, for a download grabbed from
// an indexer with the given rules, at half its ratio.
func seedingFrom(t *testing.T, ix config.Indexer) (*Runner, *activeDownload) {
	r, dl := seedingInLibrary(t, false)
	r.cfg().SeedRatio = 5
	ix.Name = "tracker"
	r.cfg().Indexers = []config.Indexer{ix}
	a := r.seeding[dl.ID]
	a.dl.Indexer = "tracker"
	return r, a
}

func TestIndexerSeedRatio(t *testing.T) {
	ratio := 0.4
	r, a := seedingFrom(t, config.Indexer{SeedRatio: &ratio})
	r.stopSeeding()
	if r.seeding[a.dl.ID] != nil {
		t.Error("still seeding past the indexer's ratio, below the global one")
	}
}

func TestIndexerMinSeedHours(t *testing.T) {
	ratio, hours := 0.4, 72.0
	r, a := seedingFrom(t, config.Indexer{SeedRatio: &ratio, MinSeedHours: &hours})
	a.seedSince = time.Now().Add(-71 * time.Hour)
	r.stopSeeding()
	if r.seeding[a.dl.ID] == nil {
		t.Fatal("stopped by ratio before the indexer's minimum hours")
	}
	a.seedSince = time.Now().Add(-73 * time.Hour)
	r.stopSeeding()
	if r.seeding[a.dl.ID] != nil {
		t.Error("still seeding after the indexer's hours, at its ratio")
	}
}

func TestIndexerSeedTimeOnly(t *testing.T) {
	zero, hours := 0.0, 48.0
	r, a := seedingFrom(t, config.Indexer{SeedRatio: &zero, MinSeedHours: &hours})
	a.seedSince = time.Now().Add(-47 * time.Hour)
	r.stopSeeding()
	if r.seeding[a.dl.ID] == nil {
		t.Fatal("stopped before the hours were up")
	}
	a.seedSince = time.Now().Add(-49 * time.Hour)
	r.stopSeeding()
	if r.seeding[a.dl.ID] != nil {
		t.Error("still seeding after the hours, with no ratio set")
	}
}

func TestIndexerGoneUsesGlobalRules(t *testing.T) {
	ratio := 0.4
	r, a := seedingFrom(t, config.Indexer{SeedRatio: &ratio})
	a.dl.Indexer = "renamed"
	r.stopSeeding()
	if r.seeding[a.dl.ID] == nil {
		t.Error("stopped by the rules of an indexer that is gone")
	}
}

func TestIndexerKeptAcrossRestart(t *testing.T) {
	cfg, st, dl, _ := seedRunner(t)
	if err := st.SetIndexer(dl.ID, "tracker"); err != nil {
		t.Fatal(err)
	}
	r := newSeedRunner(t, cfg, st)
	if err := r.resumeSeeds(); err != nil {
		t.Fatal(err)
	}
	if got := r.seeding[dl.ID].dl.Indexer; got != "tracker" {
		t.Errorf("indexer after a restart: %q", got)
	}
}

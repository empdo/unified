package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"unified/internal/store"
)

// onSeparateDisks makes the download folder count as another disk than the
// library, as an SSD and an HDD are.
func onSeparateDisks(t *testing.T, separate bool) {
	old := sameDisk
	sameDisk = func(a, b string) bool { return !separate }
	t.Cleanup(func() { sameDisk = old })
}

// seedingWithLibraryCopy is seedRunner's movie seeding, with its library
// file in place, and the runner seeding it.
func seedingWithLibraryCopy(t *testing.T) (*Runner, store.Download, string, string) {
	cfg, st, dl, file := seedRunner(t)
	items, _ := st.ItemsOfDownload(dl.ID)
	lib := items[0].Path
	os.MkdirAll(filepath.Dir(lib), 0o755)
	os.WriteFile(lib, make([]byte, 100<<10), 0o644)
	r := newSeedRunner(t, cfg, st)
	if err := r.resumeSeeds(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.seeding[dl.ID].t.GotInfo():
	case <-time.After(5 * time.Second):
		t.Fatal("no info")
	}
	return r, dl, file, lib
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestCopyDroppedWhenSeedingEnds(t *testing.T) {
	for _, separate := range []bool{true, false} {
		onSeparateDisks(t, separate)
		r, dl, file, lib := seedingWithLibraryCopy(t)
		r.cfg().SeedRatio = 0.4 // it has uploaded half its size
		r.stopSeeding()
		if r.seeding[dl.ID] != nil {
			t.Fatal("still seeding past its ratio")
		}
		// On another disk the copy goes; on the same one, a hardlink, it stays.
		if exists(file) == separate || !exists(lib) {
			t.Errorf("separate %v: download copy %v, library %v", separate, exists(file), exists(lib))
		}
	}
}

func TestCopyKeptWithoutLibraryFile(t *testing.T) {
	onSeparateDisks(t, true)
	r, dl, file, lib := seedingWithLibraryCopy(t)
	os.Remove(lib) // the download is now the only copy
	if r.separateCopy(dl.ID) {
		t.Fatal("counted as a copy without the library file")
	}
	r.cfg().SeedRatio = 0.4
	r.stopSeeding()
	if !exists(file) {
		t.Error("deleted the only copy")
	}
}

func TestMakeRoomInDownloadFolder(t *testing.T) {
	onSeparateDisks(t, true)
	r, seed, seedFile, _ := seedingWithLibraryCopy(t)
	cfg := r.cfg()

	// An older download no longer seeding, its copy left behind.
	id, _ := r.st.AddMedia(store.Media{Kind: "movie", TMDBID: 2, Title: "Old", Year: 2019})
	r.st.UpsertItem(id, 0, 0, "Old", "", true)
	items, _ := r.st.Items(id)
	old, _ := r.st.CreateDownload("oldhash", "Old.2019.1080p", "magnet:", []int64{items[0].ID})
	oldFile := filepath.Join(cfg.DownloadDir, "Old.2019.1080p", "old.mkv")
	oldLib := filepath.Join(cfg.MoviesDir, "Old (2019)", "Old (2019).mkv")
	for _, p := range []string{oldFile, oldLib} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, make([]byte, 100<<10), 0o644)
	}
	r.st.SetImported(items[0].ID, oldLib)
	r.st.FinishDownload(old.ID)

	const kb = 1 << 10
	used := r.downloadFolderUsed()
	cfg.MaxDownloadGB = float64(used+50*kb) / (1 << 30)

	// Bigger than the whole folder: nothing is touched.
	if r.fitsDownloadFolder(uint64(cfg.MaxDownloadGB*(1<<30)) + 1) {
		t.Error("fits though bigger than the limit")
	}
	// Waiting instead: nothing is touched either.
	cfg.WaitWhenDownloadsFull = true
	if r.fitsDownloadFolder(100*kb) || !exists(oldFile) || r.seeding[seed.ID] == nil {
		t.Fatal("made room though told to wait")
	}
	cfg.WaitWhenDownloadsFull = false

	// 100 KB more: the leftover copy goes first; the seed keeps seeding.
	if !r.fitsDownloadFolder(100*kb) || exists(oldFile) || r.seeding[seed.ID] == nil {
		t.Fatalf("first room: fits, leftover %v, seeding %v", exists(oldFile), r.seeding[seed.ID] != nil)
	}
	if !exists(oldLib) {
		t.Error("the library copy went")
	}
	// 200 KB more: only stopping the seed makes room.
	if !r.fitsDownloadFolder(200*kb) || r.seeding[seed.ID] != nil || exists(seedFile) {
		t.Fatalf("second room: seeding %v, copy %v", r.seeding[seed.ID] != nil, exists(seedFile))
	}
	if evs, _ := r.st.History(store.HistoryQuery{Events: []string{store.EventSeeded}, Limit: 5}); len(evs) != 1 {
		t.Errorf("history %+v", evs)
	}
}

// importing has seedRunner's movie downloaded, not yet imported, and its
// import started in the background.
func importing(t *testing.T) (*Runner, *activeDownload, store.Item) {
	cfg, st, dl, _ := seedRunner(t)
	// Not finished yet: its item is still downloading.
	items, _ := st.ItemsOfDownload(dl.ID)
	st.ClearItemsByID([]int64{items[0].ID})
	st.SetItemWanted(items[0].ID, true)
	if _, err := st.CreateDownload("other", dl.Name, dl.Source, []int64{items[0].ID}); err != nil {
		t.Fatal(err)
	}
	dls, _ := st.Downloads(true)
	dl = dls[len(dls)-1]
	r := newSeedRunner(t, cfg, st)
	r.imports = make(chan importDone, 1)
	tor, err := r.eng.Add(dl.Source)
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	a := &activeDownload{dl: dl, mediaID: items[0].MediaID, t: tor, added: time.Now(), maxConns: -1}
	r.active[dl.ID] = a
	if done, err := r.startImport(a); done || err != nil || !a.importing {
		t.Fatalf("start: done %v, err %v, importing %v", done, err, a.importing)
	}
	return r, a, items[0]
}

func (r *Runner) awaitImport(t *testing.T) importDone {
	t.Helper()
	select {
	case d := <-r.imports:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("no import result")
	}
	return importDone{}
}

// The import of a finished download runs beside the loop, and its result
// comes back to it: the item in the library, the download seeding.
func TestImportInBackground(t *testing.T) {
	r, a, item := importing(t)
	// While it imports, the loop moves on and shows it as importing.
	if done, _ := r.step(a); done {
		t.Fatal("stepped past an import")
	}
	r.publish()
	if st := r.Snapshot(); len(st.Active) != 1 || st.Active[0].Status != "importing" {
		t.Errorf("status %+v", st.Active)
	}
	d := r.awaitImport(t)
	delete(r.active, a.dl.ID)
	if _, err := r.finishImport(d); err != nil {
		t.Fatal(err)
	}
	it, _ := r.st.Item(item.ID)
	if it.State != store.Imported || !exists(it.Path) || r.seeding[a.dl.ID] == nil {
		t.Errorf("after import: %+v, seeding %v", it, r.seeding[a.dl.ID] != nil)
	}
}

// A season pack grabbed for part of the season downloads only the wanted
// episodes' files, imports only those, and leaves the episode in the
// library as it was. Seeding after a restart, it does not miss the files
// it left out.
func TestPackForPartOfASeason(t *testing.T) {
	r := loopRunner(t)
	r.imports = make(chan importDone, 1)
	cfg := r.cfg()
	items := wantedShow(t, r, "Show", 3)
	m, _ := r.st.Media(items[0].MediaID)
	// The first episode is in the library.
	have := filepath.Join(cfg.TVDir, "Show (2020)", "Season 01", "Show - S01E01.mkv")
	os.MkdirAll(filepath.Dir(have), 0o755)
	os.WriteFile(have, []byte("old"), 0o644)
	r.st.SetImported(items[0].ID, have)

	// The pack, its files in the download folder as though downloaded:
	// sparse, and of sizes that leave pieces across files.
	name := "Show.S01.1080p.WEB.h264-PACK"
	root := filepath.Join(cfg.DownloadDir, name)
	os.MkdirAll(root, 0o755)
	for i, f := range []string{"Show.S01E01.mkv", "Show.S01E02.mkv", "Show.S01E03.mkv"} {
		fh, err := os.Create(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		fh.Truncate(int64(21<<20 + i*1000))
		fh.Close()
	}
	os.WriteFile(filepath.Join(root, "Show.S01E01.en.srt"), []byte("1"), 0o644)
	info := metainfo.Info{PieceLength: 1 << 20}
	if err := info.BuildFromFilePath(root); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{}
	mi.InfoBytes, _ = bencode.Marshal(info)
	source := filepath.Join(cfg.DataDir, "pack.torrent")
	f, _ := os.Create(source)
	mi.Write(f)
	f.Close()

	dl, err := r.st.CreateDownload(mi.HashInfoBytes().HexString(), name, source, []int64{items[1].ID, items[2].ID})
	if err != nil {
		t.Fatal(err)
	}
	tor, err := r.eng.Add(source)
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	a := &activeDownload{dl: dl, mediaID: m.ID, t: tor, added: time.Now(), progress: time.Now(), seedSeen: time.Now(), maxConns: -1}
	r.active[dl.ID] = a
	if done, err := r.step(a); done || err != nil || !a.started {
		t.Fatalf("step: done %v, err %v, started %v", done, err, a.started)
	}
	var want int64
	for i, f := range tor.Files() {
		first := strings.Contains(f.Path(), "S01E01")
		if a.skip == nil || a.skip[i] != first {
			t.Fatalf("skip %v for %s", a.skip, f.Path())
		}
		if (f.Priority() == torrent.PiecePriorityNone) != first {
			t.Errorf("%s at priority %v", f.Path(), f.Priority())
		}
		if !first {
			want += f.Length()
		}
	}
	if _, total := a.bytes(); total != want {
		t.Errorf("downloading %d bytes, want %d", total, want)
	}

	// The client may have found the files complete on disk already, and
	// started the import.
	if !a.importing {
		if done, err := r.startImport(a); done || err != nil {
			t.Fatalf("import: done %v, err %v", done, err)
		}
	}
	d := r.awaitImport(t)
	delete(r.active, a.dl.ID)
	if _, err := r.finishImport(d); err != nil {
		t.Fatal(err)
	}
	for _, it := range items[1:] {
		if got, _ := r.st.Item(it.ID); got.State != store.Imported || !exists(got.Path) {
			t.Errorf("episode %d: %+v", it.Episode, got)
		}
	}
	if got, _ := r.st.Item(items[0].ID); got.Path != have || got.Download.Valid {
		t.Errorf("the episode in the library: %+v", got)
	}
	if b, _ := os.ReadFile(have); string(b) != "old" {
		t.Errorf("the episode in the library was replaced")
	}
	var videos []string
	filepath.WalkDir(cfg.TVDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			videos = append(videos, filepath.Base(p))
		}
		return nil
	})
	if len(videos) != 3 {
		t.Errorf("library files %v, want the first episode's and the two imported", videos)
	}

	// Seeding again after a restart, without the files it never downloaded.
	if r.seeding[dl.ID] == nil {
		t.Fatal("not seeding")
	}
	a.resumed, a.skip = true, nil
	os.Remove(filepath.Join(root, "Show.S01E01.mkv"))
	os.Remove(filepath.Join(root, "Show.S01E01.en.srt"))
	r.stopSeeding()
	if r.seeding[dl.ID] == nil {
		t.Error("stopped seeding for the files it left out")
	}
}

// Cancelled while being copied: what was copied goes again, and the
// download is not counted as failed.
func TestImportCancelledMeanwhile(t *testing.T) {
	r, a, item := importing(t)
	d := r.awaitImport(t)
	r.st.CancelItems([]int64{item.ID})
	delete(r.active, a.dl.ID)
	if _, err := r.finishImport(d); err != nil {
		t.Fatal(err)
	}
	it, _ := r.st.Item(item.ID)
	if it.State != store.Ignored || exists(d.results[0].Dest) {
		t.Errorf("after cancelling: %+v, copied file left: %v", it, exists(d.results[0].Dest))
	}
	if r.st.Blocked(a.dl.Name) {
		t.Error("blocklisted, as though it had failed")
	}
}

// Removed while being copied: the loop drops the result, and what was
// copied goes.
func TestImportRemovedMeanwhile(t *testing.T) {
	r, a, item := importing(t)
	d := r.awaitImport(t)
	r.st.RemoveMedia(item.MediaID)
	delete(r.active, a.dl.ID) // as remove does
	r.stillAwaited(d)
	if exists(d.results[0].Dest) {
		t.Error("the copy of a removed movie is left in the library")
	}
}

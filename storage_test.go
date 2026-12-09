package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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
func seedingWithLibraryCopy(t *testing.T) (*runner, store.Download, string, string) {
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

// The import of a finished download runs beside the loop, and its result
// comes back to it: the item in the library, the download seeding.
func TestImportInBackground(t *testing.T) {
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
	// While it imports, the loop moves on and shows it as importing.
	if done, _ := r.step(a); done {
		t.Fatal("stepped past an import")
	}
	r.publish()
	if st := r.Snapshot(); len(st.Active) != 1 || st.Active[0].Status != "importing" {
		t.Errorf("status %+v", st.Active)
	}
	var d importDone
	select {
	case d = <-r.imports:
	case <-time.After(5 * time.Second):
		t.Fatal("no import result")
	}
	delete(r.active, dl.ID)
	if err := r.finishImport(d); err != nil {
		t.Fatal(err)
	}
	it, _ := st.Item(items[0].ID)
	if it.State != store.Imported || !exists(it.Path) || r.seeding[dl.ID] == nil {
		t.Errorf("after import: %+v, seeding %v", it, r.seeding[dl.ID] != nil)
	}
}

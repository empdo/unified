package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"unified/internal/importer"
	"unified/internal/store"
)

// strmPack sets up a show of three episodes, the third with a file the
// download would upgrade, and a season pack of them started as a download
// by the loop, with strm_url set. It returns the episodes, the download,
// the .strm files it is to put in the library for the first two, and the
// paths told to Jellyfin as they change.
func strmPack(t *testing.T, r *Runner) ([]store.Item, *activeDownload, []string, *[]string) {
	t.Helper()
	r.cfg().StrmURL = "http://nas:8080"
	changed := &[]string{}
	r.OnChanged = func(paths []string) { *changed = append(*changed, paths...) }
	items := wantedShow(t, r, "Show", 3)
	if err := r.st.SetImported(items[2].ID, "/elsewhere/Show - S01E03.mkv"); err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(t.TempDir(), "Show.S01.1080p.WEB-DL-GRP")
	os.MkdirAll(root, 0o755)
	for _, name := range []string{"Show.S01E01.1080p.WEB-DL-GRP.mkv", "Show.S01E02.1080p.WEB-DL-GRP.mkv", "Show.S01E03.1080p.WEB-DL-GRP.mkv", "sample.mkv"} {
		// Sparse, and big enough not to be taken for samples.
		os.WriteFile(filepath.Join(root, name), nil, 0o644)
		os.Truncate(filepath.Join(root, name), 21<<20)
	}
	info := metainfo.Info{PieceLength: 1 << 20}
	if err := info.BuildFromFilePath(root); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{}
	mi.InfoBytes, _ = bencode.Marshal(info)
	source := filepath.Join(r.cfg().DataDir, "pack.torrent")
	f, _ := os.Create(source)
	mi.Write(f)
	f.Close()
	dl, err := r.st.CreateDownload(mi.HashInfoBytes().HexString(), filepath.Base(root), source,
		[]int64{items[0].ID, items[1].ID, items[2].ID})
	if err != nil {
		t.Fatal(err)
	}
	tor, err := r.eng.Add(source)
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	now := time.Now()
	a := &activeDownload{dl: dl, mediaID: items[0].MediaID, t: tor, added: now, progress: now, seedSeen: now, maxConns: -1}
	r.active[dl.ID] = a
	if finished, err := r.step(a); err != nil || finished {
		t.Fatalf("starting the download: finished %v, %v", finished, err)
	}
	season := filepath.Join(r.cfg().TVDir, "Show (2020)", "Season 01")
	return items, a, []string{filepath.Join(season, "Show - S01E01.strm"), filepath.Join(season, "Show - S01E02.strm")}, changed
}

// A season pack that starts downloading puts a .strm file in the library
// for each episode it brings that has no file yet, linking to where it is
// played while it downloads; once the download is no longer running they
// go again, with the folders made for them, also after a restart.
func TestStrmFiles(t *testing.T) {
	r := loopRunner(t)
	_, a, want, changed := strmPack(t, r)
	token, _ := r.st.StreamToken(a.dl.ID)
	for i, path := range want {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		link := fmt.Sprintf("http://nas:8080/stream/%s/%d/Show.S01E%02d.1080p.WEB-DL-GRP.mkv\n", token, i, i+1)
		if string(body) != link {
			t.Errorf("%s holds %q, want %q", path, body, link)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(want[0]), "Show - S01E03.strm")); err == nil {
		t.Error("a .strm for the episode that has a file")
	}
	if !slices.Equal(*changed, want) {
		t.Errorf("told Jellyfin of %v, want %v", *changed, want)
	}
	if got, _ := r.st.StrmFiles(); !slices.Equal(got[a.dl.ID], want) {
		t.Errorf("recorded %v", got)
	}

	// Running, they stay.
	r.sweepStrms()
	if _, err := os.Stat(want[0]); err != nil {
		t.Fatal("removed while it runs")
	}

	// A restart: a new runner finds them in the database, and as the
	// download no longer runs, removes them.
	r.strms = map[int64][]string{}
	delete(r.active, a.dl.ID)
	if err := r.loadStrms(); err != nil {
		t.Fatal(err)
	}
	*changed = nil
	r.sweepStrms()
	for _, path := range want {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s still there", path)
		}
	}
	if _, err := os.Stat(filepath.Join(r.cfg().TVDir, "Show (2020)")); err == nil {
		t.Error("the show's folder, made only for them, is still there")
	}
	if _, err := os.Stat(r.cfg().TVDir); err != nil {
		t.Error("the TV folder itself went too")
	}
	if !slices.Equal(*changed, want) {
		t.Errorf("told Jellyfin of %v, want %v", *changed, want)
	}
	if got, _ := r.st.StrmFiles(); len(got) != 0 {
		t.Errorf("still recorded: %v", got)
	}
}

// When the download is imported, the real files take the place of the
// .strm files, and Jellyfin is told of both at once.
func TestStrmReplacedOnImport(t *testing.T) {
	r := loopRunner(t)
	items, a, strms, changed := strmPack(t, r)
	m, _ := r.st.Media(items[0].MediaID)
	dest := strings.TrimSuffix(strms[0], ".strm") + ".mkv"
	os.WriteFile(dest, []byte("video"), 0o644)
	got, _ := r.st.Item(items[0].ID)
	delete(r.active, a.dl.ID)
	*changed = nil
	if _, err := r.finishImport(importDone{a: a, m: m, items: []store.Item{got},
		results: []importer.Result{{ItemID: got.ID, Dest: dest}}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range strms {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s still there", path)
		}
	}
	if _, err := os.Stat(dest); err != nil {
		t.Error("the imported file went too")
	}
	if want := append([]string{dest}, strms...); !slices.Equal(*changed, want) {
		t.Errorf("told Jellyfin of %v, want %v", *changed, want)
	}
}

// Without strm_url, nothing is put in the library.
func TestNoStrmFilesWithoutAddress(t *testing.T) {
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)
	dl, _ := r.st.CreateDownload(strings.Repeat("ab", 20), "Film.2020.1080p-GRP", "magnet:", []int64{film.ID})
	tor, _ := r.eng.Add(magnet(5))
	r.writeStrms(&activeDownload{dl: dl, t: tor, mediaID: film.MediaID})
	if got, _ := r.st.StrmFiles(); len(got) != 0 || len(r.strms) != 0 {
		t.Errorf("recorded %v", got)
	}
	if entries, _ := os.ReadDir(r.cfg().MoviesDir); len(entries) != 0 {
		t.Errorf("movie folder holds %v", entries)
	}
}

// Only .strm files in the library folders are removed, whatever the
// database says.
func TestClearStrmsOnlyRemovesStrm(t *testing.T) {
	r := loopRunner(t)
	video := filepath.Join(r.cfg().MoviesDir, "Film (2020)", "Film (2020).mkv")
	outside := filepath.Join(t.TempDir(), "x.strm")
	for _, p := range []string{video, outside} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	r.strms[1] = []string{video, outside}
	r.clearStrms(1)
	for _, p := range []string{video, outside} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed", p)
		}
	}
	if _, ok := r.strms[1]; ok {
		t.Error("still recorded")
	}
}

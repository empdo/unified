package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func TestReadahead(t *testing.T) {
	for _, c := range []struct {
		start, pos, want int64
	}{
		{0, 0, minReadahead},                 // just opened
		{0, 1 << 20, minReadahead},           // read a little
		{100 << 20, 100 << 20, minReadahead}, // just jumped
		{0, 64 << 20, 64 << 20},              // grows as it keeps reading
		{0, 4 << 30, maxReadahead},           // but only so far
		{1 << 30, 1<<30 + 300<<20, maxReadahead},
	} {
		if got := readahead(torrent.ReadaheadContext{ContiguousReadStartPos: c.start, CurrentPos: c.pos}); got != c.want {
			t.Errorf("read from %d to %d: readahead %d, want %d", c.start, c.pos, got, c.want)
		}
	}
}

// The start and end of a video are fetched first, the middle as the rest
// of the torrent is; other files are left as they are.
func TestFetchEndsFirst(t *testing.T) {
	dir := t.TempDir()
	e, err := New(filepath.Join(dir, "dl"), filepath.Join(dir, "torrents"), 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	const mib = 1 << 20
	// Real files, with real hashes, outside the download folder: the
	// client has none of it, and wants nothing yet.
	src := filepath.Join(dir, "src", "Movie.2024.1080p.WEB-DL")
	os.MkdirAll(src, 0o755)
	for name, size := range map[string]int64{"Movie.mkv": 40 * mib, "Movie.nfo": 100 << 10, "Movie.srt": mib} {
		os.WriteFile(filepath.Join(src, name), nil, 0o644)
		os.Truncate(filepath.Join(src, name), size)
	}
	info := metainfo.Info{PieceLength: mib}
	if err := info.BuildFromFilePath(src); err != nil {
		t.Fatal(err)
	}
	var mi metainfo.MetaInfo
	if mi.InfoBytes, err = bencode.Marshal(info); err != nil {
		t.Fatal(err)
	}
	tor, _, err := e.client.AddTorrentSpec(torrent.TorrentSpecFromMetaInfo(&mi))
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	// The files in order: the video first, from 0 to 40 MiB, its first
	// 8 MiB in pieces 0 to 7 and its last in 32 to 39; then the nfo and
	// the subtitles, in pieces 40 and 41.
	if filepath.Base(tor.Files()[0].Path()) != "Movie.mkv" {
		t.Fatalf("files %v", tor.Files())
	}
	FetchEndsFirst(tor.Files()[0])
	// A piece's priority shows once the client has checked what it has
	// of it, which it does when the torrent is added.
	deadline := time.Now().Add(10 * time.Second)
	for i := 0; i < tor.NumPieces(); {
		if tor.PieceState(i).Completion.Ok {
			i++
		} else if time.Now().After(deadline) {
			t.Fatalf("piece %d not checked", i)
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	for i := range tor.NumPieces() {
		want := torrent.PiecePriorityNone
		if i <= 7 || (i >= 32 && i <= 39) {
			want = torrent.PiecePriorityHigh
		}
		if got := tor.PieceState(i).Priority; got != want {
			t.Errorf("piece %d: priority %v, want %v", i, got, want)
		}
	}
}

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"unified/internal/engine"
)

// TestStream plays the files of a season pack that is in the torrent
// client, through the links the Downloads page hands out: whole, by range
// as players ask, and as a playlist, and not with a wrong secret.
func TestStream(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	c := s.conf.Get()
	pack := filepath.Join(c.DownloadDir, "Show.S01.1080p.WEB-DL")
	ep1 := bytes.Repeat([]byte("episode one "), 10000)
	files := map[string][]byte{
		"Show.S01E01.1080p.WEB-DL.mkv": ep1,
		"Show.S01E02.1080p.WEB-DL.mkv": bytes.Repeat([]byte("episode two "), 10000),
		"Show.S01E03.1080p.WEB-DL.mkv": bytes.Repeat([]byte("episode three "), 10000),
		"notes.txt":                    []byte("not a video"),
	}
	if err := os.MkdirAll(pack, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(pack, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info := metainfo.Info{PieceLength: 16 << 10}
	if err := info.BuildFromFilePath(pack); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: bencode.MustMarshal(info)}
	torrentFile := filepath.Join(t.TempDir(), "pack.torrent")
	f, err := os.Create(torrentFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := mi.Write(f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	// The third episode is left out, as one not wanted of a pack: it is
	// not on disk, and nothing set it to download.
	if err := os.Remove(filepath.Join(pack, "Show.S01E03.1080p.WEB-DL.mkv")); err != nil {
		t.Fatal(err)
	}
	tor, err := s.run.Engine().Add(torrentFile)
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	if err := tor.VerifyData(); err != nil {
		t.Fatal(err)
	}
	// As the runner starts it: all but the episode left out (and the notes,
	// which nothing imports anyway). The second episode's last piece holds
	// the start of the third, so it is not all there.
	engine.Download(tor, []bool{false, false, true, true})
	dl, err := s.st.CreateDownload(tor.InfoHash().HexString(), tor.Name(), torrentFile, nil)
	if err != nil {
		t.Fatal(err)
	}

	if w := do(h, "GET", fmt.Sprintf("/api/downloads/%d/stream", dl.ID), "", ""); w.Code != 401 {
		t.Fatalf("listing the files without signing in: %d, want 401", w.Code)
	}
	w := do(h, "GET", fmt.Sprintf("/api/downloads/%d/stream", dl.ID), "", "hunter2")
	if w.Code != 200 {
		t.Fatalf("listing the files: %d %s", w.Code, w.Body)
	}
	var v streamView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range v.Files {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ","); got != "Show.S01E01.1080p.WEB-DL.mkv,Show.S01E02.1080p.WEB-DL.mkv" {
		t.Fatalf("files %s, want the two episodes it has", got)
	}
	first := v.Files[0]
	if first.Done != int64(len(ep1)) || first.Size != int64(len(ep1)) {
		t.Errorf("first episode: %d of %d bytes, want all %d", first.Done, first.Size, len(ep1))
	}

	// A player has no password; the link is enough.
	w = do(h, "GET", "/"+first.URL, "", "")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), ep1) {
		t.Fatalf("playing the first episode: %d, %d bytes, want 200 and %d", w.Code, w.Body.Len(), len(ep1))
	}
	if ct := w.Header().Get("Content-Type"); ct != "video/x-matroska" {
		t.Errorf("Content-Type %q", ct)
	}
	for rng, want := range map[string][]byte{
		"bytes=50000-50011": ep1[50000:50012],
		"bytes=-12":         ep1[len(ep1)-12:], // the end, as for an MKV's index
	} {
		r := httptest.NewRequest("GET", "http://localhost:8080/"+first.URL, nil)
		r.Header.Set("Range", rng)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), want) {
			t.Errorf("Range %s: %d %q, want 206 %q", rng, w.Code, w.Body, want)
		}
	}

	// The end of the second episode is not there yet: the read waits for
	// it, until the player goes away.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "GET", "http://localhost:8080/"+v.Files[1].URL, nil)
	r.Header.Set("Range", "bytes=-100")
	start := time.Now()
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if took := time.Since(start); took < 250*time.Millisecond || took > 5*time.Second || w.Body.Len() != 0 {
		t.Errorf("reading what is not downloaded: returned after %v with %d bytes, want after the player left with none", took, w.Body.Len())
	}

	w = do(h, "GET", "/"+v.Playlist, "", "")
	want := "#EXTM3U\n#EXTINF:-1,Show.S01E01.1080p.WEB-DL.mkv\n0/Show.S01E01.1080p.WEB-DL.mkv\n#EXTINF:-1,Show.S01E02.1080p.WEB-DL.mkv\n1/Show.S01E02.1080p.WEB-DL.mkv\n"
	if w.Code != 200 || w.Body.String() != want {
		t.Errorf("playlist: %d\n%s\nwant\n%s", w.Code, w.Body, want)
	}

	token := strings.Split(first.URL, "/")[1]
	for _, p := range []string{
		"/stream/" + strings.Repeat("0", len(token)) + "/0/x.mkv", // wrong secret
		"/stream/" + token + "/2/Show.S01E03.1080p.WEB-DL.mkv",    // left out
		"/stream/" + token + "/3/notes.txt",                       // not a video
		"/stream/" + token + "/9/x.mkv",
		"/stream/" + token + "/x/x.mkv",
	} {
		if w := do(h, "GET", p, "", ""); w.Code != 404 {
			t.Errorf("GET %s: %d, want 404", p, w.Code)
		}
	}

	// Asking again keeps the links that were handed out.
	w = do(h, "GET", fmt.Sprintf("/api/downloads/%d/stream", dl.ID), "", "hunter2")
	if !strings.Contains(w.Body.String(), first.URL) {
		t.Errorf("the link changed: %s", w.Body)
	}

	// Once the torrent leaves the client, the link says so.
	tor.Drop()
	if w := do(h, "GET", "/"+first.URL, "", ""); w.Code != 410 {
		t.Errorf("after the torrent was dropped: %d, want 410", w.Code)
	}
	if w := do(h, "GET", fmt.Sprintf("/api/downloads/%d/stream", dl.ID), "", "hunter2"); w.Code != 409 {
		t.Errorf("listing after the torrent was dropped: %d, want 409", w.Code)
	}
}

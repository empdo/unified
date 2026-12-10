package server

// Playing downloads before they finish: links to their video files that a
// player (VLC, mpv, Infuse, Kodi) opens, served from the torrent as it
// downloads. A player can't sign in, so a link carries a secret of its own
// (see store.StreamToken) instead of the web UI's sign-in.

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/torrent"

	"unified/internal/engine"
	"unified/internal/importer"
)

// streamFile is a video file of a download that can be played, for the
// web UI. URL is relative to the app, as the app may sit under a path.
type streamFile struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Done  int64  `json:"done"`
	URL   string `json:"url"`
}

type streamView struct {
	Files    []streamFile `json:"files"`
	Playlist string       `json:"playlist"` // all of them, as an .m3u
}

// streamFiles lists a running download's video files that can be played,
// with their links.
func (s *server) streamFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	dl, err := s.st.DownloadByID(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, errors.New("no such download"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	t, ok := s.run.Engine().Torrent(dl.InfoHash)
	if !ok {
		writeError(w, http.StatusConflict, errors.New("it is not in the torrent client: it waits in the queue, or is done and no longer seeds"))
		return
	}
	if !engine.HasInfo(t) {
		writeError(w, http.StatusConflict, errors.New("its file list is not known yet; try again once the metadata is in"))
		return
	}
	token, err := s.st.StreamToken(dl.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	v := streamView{Files: []streamFile{}, Playlist: "stream/" + token + "/playlist.m3u"}
	for i, f := range playable(t) {
		if f == nil {
			continue
		}
		v.Files = append(v.Files, streamFile{
			Index: i, Name: fileName(f), Size: f.Length(), Done: f.BytesCompleted(),
			URL: "stream/" + token + "/" + strconv.Itoa(i) + "/" + url.PathEscape(fileName(f)),
		})
	}
	writeJSON(w, v)
}

// playable is a torrent's files by their place in it, nil for those that
// are not to be played: what isn't video, samples, and the files the
// download leaves out, which reading would start downloading.
func playable(t *torrent.Torrent) []*torrent.File {
	files := t.Files()
	out := make([]*torrent.File, len(files))
	for i, f := range files {
		if importer.IsVideo(f.Path()) && engine.Downloads(f) {
			out[i] = f
		}
	}
	return out
}

func fileName(f *torrent.File) string { return path.Base(f.DisplayPath()) }

// streamTorrent finds the torrent a stream link is for. It answers the
// request itself, and returns nil, when there is none.
func (s *server) streamTorrent(w http.ResponseWriter, r *http.Request) *torrent.Torrent {
	dl, err := s.st.DownloadByStreamToken(r.PathValue("token"))
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.run.Warnf("looking up a stream link: %v", err)
		}
		http.NotFound(w, r)
		return nil
	}
	t, ok := s.run.Engine().Torrent(dl.InfoHash)
	if !ok || !engine.HasInfo(t) {
		http.Error(w, "This download is not in the torrent client any more: play the file in the library instead.", http.StatusGone)
		return nil
	}
	return t
}

// stream plays a file of a download, while it downloads: it answers range
// requests, as players make to start and to skip, and a read of what is
// not downloaded yet waits for it, having it downloaded first.
func (s *server) stream(w http.ResponseWriter, r *http.Request) {
	t := s.streamTorrent(w, r)
	if t == nil {
		return
	}
	index, err := strconv.Atoi(r.PathValue("file"))
	files := playable(t)
	if err != nil || index < 0 || index >= len(files) || files[index] == nil {
		http.NotFound(w, r)
		return
	}
	reader, f, err := engine.OpenFile(r.Context(), t, index)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	defer reader.Close()
	w.Header().Set("Content-Type", videoType(f.Path()))
	w.Header().Set("Cache-Control", "no-store")
	// The name in the link is for the player to show; the file is the one
	// at its place in the torrent, whatever the name says.
	http.ServeContent(w, r, fileName(f), time.Time{}, sized{reader, f.Length()})
}

// streamPlaylist lists a download's playable files as an .m3u playlist,
// which players open in one go: the episodes of a season pack in order.
// Its entries are relative, so they work under whatever address and path
// the playlist was fetched from.
func (s *server) streamPlaylist(w http.ResponseWriter, r *http.Request) {
	t := s.streamTorrent(w, r)
	if t == nil {
		return
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for i, f := range playable(t) {
		if f != nil {
			fmt.Fprintf(&b, "#EXTINF:-1,%s\n%d/%s\n", strings.ReplaceAll(fileName(f), "\n", " "), i, url.PathEscape(fileName(f)))
		}
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": t.Name() + ".m3u"}))
	io.WriteString(w, b.String())
}

// videoType is the Content-Type of a video file, by its extension; Go
// knows only some of them.
func videoType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mkv":
		return "video/x-matroska"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".avi":
		return "video/x-msvideo"
	case ".ts", ".m2ts":
		return "video/mp2t"
	case ".webm":
		return "video/webm"
	}
	if t := mime.TypeByExtension(filepath.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}

// sized answers http.ServeContent's seek to the end, which it makes to
// learn the size, without moving the torrent reader there: that would set
// the end of the file to download first for nothing.
type sized struct {
	torrent.Reader
	size int64
}

func (s sized) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekEnd && offset == 0 {
		return s.size, nil
	}
	return s.Reader.Seek(offset, whence)
}

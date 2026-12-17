// Package subtitlestest stands in for the subtitle sites and TMDB, and sets
// up a movie with a video in the library, for tests of what uses
// subtitles.
package subtitlestest

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"unified/internal/store"
	"unified/internal/subtitles"
	"unified/internal/tmdb"
)

// Sites stands in for TMDB (IMDb ids), OpenSubtitles, which
// has Swedish, and Subdl, which has English.
type Sites struct {
	OSQuota atomic.Bool
	OSHits  atomic.Int32
	// Gate, when set before a search starts, holds OpenSubtitles' answers
	// until it is closed, for a search that is seen running.
	Gate chan struct{}
}

func NewSites(t *testing.T) *Sites {
	t.Helper()
	f := &Sites{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/login":
			w.Write([]byte(`{"token":"tok","base_url":"api.opensubtitles.com"}`))
		case "/api/v1/subtitles":
			f.OSHits.Add(1)
			if f.Gate != nil {
				select {
				case <-f.Gate:
				case <-r.Context().Done():
				}
			}
			if r.URL.Query().Get("imdb_id") != "133093" || r.URL.Query().Get("moviehash") == "" {
				t.Errorf("OpenSubtitles query %s", r.URL.RawQuery)
			}
			var data []string
			if strings.Contains(r.URL.Query().Get("languages"), "sv") {
				data = append(data, `{"id":"1","attributes":{"language":"sv","release":"The.Matrix.1999.1080p.BluRay.x264-GRP","moviehash_match":true,"download_count":5,"files":[{"file_id":11}]}}`)
			}
			w.Write([]byte(`{"data":[` + strings.Join(data, ",") + `]}`))
		case "/api/v1/download":
			if f.OSQuota.Load() {
				w.WriteHeader(406)
				w.Write([]byte(`{"remaining":0,"reset_time_utc":"2099-01-01T00:00:00Z"}`))
				return
			}
			w.Write([]byte(`{"link":"https://` + r.Host + `/os/file.srt","file_name":"The.Matrix.sv.srt"}`))
		case "/os/file.srt":
			w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nV\xe4lkommen\n"))
		case "/subdl/api/v1/subtitles":
			langs := r.URL.Query().Get("languages")
			var subs []string
			if strings.Contains(langs, "EN") {
				subs = append(subs, `{"release_name":"The.Matrix.1999.720p","language":"EN","url":"/subtitle/en.zip"}`)
			}
			if strings.Contains(langs, "SV") {
				subs = append(subs, `{"release_name":"The.Matrix.1999.DVDRip","language":"SV","url":"/subtitle/sv.zip"}`)
			}
			w.Write([]byte(`{"status":true,"subtitles":[` + strings.Join(subs, ",") + `]}`))
		case "/subdl/dl/subtitle/en.zip", "/subdl/dl/subtitle/sv.zip":
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			fw, _ := zw.Create("The.Matrix.srt")
			fw.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nWelcome\n"))
			zw.Close()
			w.Write(buf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/3/movie/603/external_ids" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"imdb_id":"tt0133093"}`))
	}))
	t.Cleanup(tmdbSrv.Close)
	old := []string{tmdb.BaseURL, subtitles.OpenSubtitlesBase, subtitles.SubdlBase, subtitles.SubdlDownloads}
	oldClient := subtitles.Client
	tmdb.BaseURL = tmdbSrv.URL + "/3"
	subtitles.OpenSubtitlesBase, subtitles.SubdlBase, subtitles.SubdlDownloads = srv.URL, srv.URL+"/subdl", srv.URL+"/subdl/dl"
	subtitles.Client = srv.Client()
	t.Cleanup(func() {
		tmdb.BaseURL, subtitles.OpenSubtitlesBase, subtitles.SubdlBase, subtitles.SubdlDownloads = old[0], old[1], old[2], old[3]
		subtitles.Client = oldClient
	})
	return f
}

// AddMatrix puts The Matrix in the library, imported as a video under
// moviesDir, and returns its item.
func AddMatrix(t *testing.T, st *store.Store, moviesDir string) store.Item {
	t.Helper()
	id, _ := st.AddMedia(store.Media{Kind: "movie", TMDBID: 603, Title: "The Matrix", Year: 1999})
	st.UpsertItem(id, 0, 0, "The Matrix", "", true)
	items, _ := st.Items(id)
	dl, err := st.CreateDownload("abc", "The.Matrix.1999.1080p.BluRay.x264-GRP", "magnet:", []int64{items[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(moviesDir, "The Matrix (1999)", "The Matrix (1999).mkv")
	os.MkdirAll(filepath.Dir(video), 0o755)
	os.WriteFile(video, make([]byte, 300000), 0o644)
	st.SetImported(items[0].ID, video)
	st.FinishDownload(dl.ID)
	it, _ := st.Item(items[0].ID)
	return it
}

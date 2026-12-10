package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/subtitles"
	"unified/internal/tmdb"
)

// fakeSubtitleSites stands in for TMDB (IMDb ids), OpenSubtitles, which
// has Swedish, and Subdl, which has English.
type fakeSubtitleSites struct {
	osQuota atomic.Bool
	osHits  atomic.Int32
}

func newFakeSubtitleSites(t *testing.T) *fakeSubtitleSites {
	f := &fakeSubtitleSites{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/login":
			w.Write([]byte(`{"token":"tok","base_url":"api.opensubtitles.com"}`))
		case "/api/v1/subtitles":
			f.osHits.Add(1)
			if r.URL.Query().Get("imdb_id") != "133093" || r.URL.Query().Get("moviehash") == "" {
				t.Errorf("OpenSubtitles query %s", r.URL.RawQuery)
			}
			var data []string
			if strings.Contains(r.URL.Query().Get("languages"), "sv") {
				data = append(data, `{"id":"1","attributes":{"language":"sv","release":"The.Matrix.1999.1080p.BluRay.x264-GRP","moviehash_match":true,"download_count":5,"files":[{"file_id":11}]}}`)
			}
			w.Write([]byte(`{"data":[` + strings.Join(data, ",") + `]}`))
		case "/api/v1/download":
			if f.osQuota.Load() {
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

// newSubtitleServer is a server with a movie in the library, and subtitles
// in Swedish and English wanted.
func newSubtitleServer(t *testing.T) (*server, http.Handler, store.Item) {
	s, h := newTestServer(t, "")
	if err := s.conf.Update(func(c *config.Config) error {
		c.TMDBKey = "key"
		c.Subtitles = config.Subtitles{
			Languages: []string{"sv", "en"}, OpenSubtitlesKey: "k", OpenSubtitlesUser: "u", OpenSubtitlesPassword: "p", SubdlKey: "d",
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c := s.conf.Get()
	id, _ := s.st.AddMedia(store.Media{Kind: "movie", TMDBID: 603, Title: "The Matrix", Year: 1999})
	s.st.UpsertItem(id, 0, 0, "The Matrix", "", true)
	items, _ := s.st.Items(id)
	dl, err := s.st.CreateDownload("abc", "The.Matrix.1999.1080p.BluRay.x264-GRP", "magnet:", []int64{items[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(c.MoviesDir, "The Matrix (1999)", "The Matrix (1999).mkv")
	os.MkdirAll(filepath.Dir(video), 0o755)
	os.WriteFile(video, make([]byte, 300000), 0o644)
	s.st.SetImported(items[0].ID, video)
	s.st.FinishDownload(dl.ID)
	it, _ := s.st.Item(items[0].ID)
	return s, h, it
}

func TestFindMissingSubtitles(t *testing.T) {
	f := newFakeSubtitleSites(t)
	s, _, it := newSubtitleServer(t)
	m, _ := s.st.Media(it.MediaID)

	if got := s.subs.Missing(it); !slices.Equal(got, []string{"sv", "en"}) {
		t.Fatalf("missing before: %v", got)
	}
	// Swedish from OpenSubtitles; English only Subdl has.
	found, err := s.subs.FindMissing(context.Background(), m, it, nil)
	if err != nil || !slices.Equal(found, []string{"sv", "en"}) {
		t.Fatalf("found %v, %v", found, err)
	}
	dir := filepath.Dir(it.Path)
	sv, _ := os.ReadFile(filepath.Join(dir, "The Matrix (1999).sv.srt"))
	en, _ := os.ReadFile(filepath.Join(dir, "The Matrix (1999).en.srt"))
	if !strings.Contains(string(sv), "Välkommen") || !strings.Contains(string(en), "Welcome") {
		t.Errorf("saved %q and %q", sv, en)
	}
	if got := s.subs.Missing(it); len(got) != 0 {
		t.Errorf("still missing %v", got)
	}
	evs, _ := s.st.History(store.HistoryQuery{MediaID: m.ID, Limit: 10})
	if len(evs) < 2 || evs[0].Event != store.EventSubtitle {
		t.Errorf("history %+v", evs)
	}

	// Nothing missing: no site is asked.
	before := f.osHits.Load()
	if found, err := s.subs.FindMissing(context.Background(), m, it, nil); err != nil || len(found) != 0 || f.osHits.Load() != before {
		t.Errorf("with nothing missing: %v %v", found, err)
	}
}

func TestSubtitlesFallBackWhenOutOfDownloads(t *testing.T) {
	f := newFakeSubtitleSites(t)
	f.osQuota.Store(true)
	s, _, it := newSubtitleServer(t)
	m, _ := s.st.Media(it.MediaID)

	found, err := s.subs.FindMissing(context.Background(), m, it, nil)
	if err != nil || !slices.Equal(found, []string{"sv", "en"}) {
		t.Fatalf("found %v, %v", found, err)
	}
	// OpenSubtitles is left alone until its quota renews.
	hits := f.osHits.Load()
	os.Remove(filepath.Join(filepath.Dir(it.Path), "The Matrix (1999).sv.srt"))
	s.subs.FindMissing(context.Background(), m, it, nil)
	if f.osHits.Load() != hits {
		t.Error("OpenSubtitles was asked again while out of downloads")
	}
}

func TestSubtitleAPI(t *testing.T) {
	newFakeSubtitleSites(t)
	s, h, it := newSubtitleServer(t)
	base := "/api/items/" + strconv.FormatInt(it.ID, 10) + "/subtitles"

	var info struct {
		Missing   []string
		Providers []string
	}
	json.Unmarshal(do(h, "GET", base, "", "").Body.Bytes(), &info)
	if !slices.Equal(info.Missing, []string{"sv", "en"}) || !slices.Equal(info.Providers, []string{"OpenSubtitles", "Subdl"}) {
		t.Errorf("info %+v", info)
	}

	// Searching by hand lists every site's results, best first.
	var search struct {
		Results []subtitles.Result
		Errors  []string
	}
	w := do(h, "GET", base+"/search?lang=sv", "", "")
	json.Unmarshal(w.Body.Bytes(), &search)
	if w.Code != 200 || len(search.Results) != 2 || search.Results[0].Provider != "OpenSubtitles" || !search.Results[0].HashMatch {
		t.Fatalf("search: %d %s", w.Code, w.Body)
	}
	// Picking Subdl's instead.
	pick, _ := json.Marshal(search.Results[1])
	if w := do(h, "POST", base, string(pick), ""); w.Code != 200 || !strings.Contains(w.Body.String(), "The Matrix (1999).sv.srt") {
		t.Fatalf("download: %d %s", w.Code, w.Body)
	}

	// The movie's page shows its subtitles.
	var media struct {
		Movie struct{ Subtitles subtitleView }
	}
	json.Unmarshal(do(h, "GET", "/api/media/"+strconv.FormatInt(it.MediaID, 10), "", "").Body.Bytes(), &media)
	if st := media.Movie.Subtitles; len(st.Tracks) != 1 || st.Tracks[0].Language != "sv" || !slices.Equal(st.Missing, []string{"en"}) {
		t.Errorf("media subtitles %+v", st)
	}

	// Deleting: only a subtitle of this video, by its name.
	other := filepath.Join(filepath.Dir(it.Path), "notes.txt")
	os.WriteFile(other, nil, 0o644)
	for _, name := range []string{"notes.txt", "..%2F..%2Fconfig.toml", "The Matrix (1999).mkv"} {
		if w := do(h, "DELETE", base+"/"+strings.ReplaceAll(name, " ", "%20"), "", ""); w.Code != 404 {
			t.Errorf("delete %s: %d", name, w.Code)
		}
	}
	if w := do(h, "DELETE", base+"/"+url.PathEscape("The Matrix (1999).sv.srt"), "", ""); w.Code != 204 {
		t.Errorf("delete: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(it.Path); err != nil {
		t.Error("the video went too")
	}

	// Finding what is missing now.
	var find struct{ Found, Missing []string }
	json.Unmarshal(do(h, "POST", base+"/find", "", "").Body.Bytes(), &find)
	if !slices.Equal(find.Found, []string{"sv", "en"}) || len(find.Missing) != 0 {
		t.Errorf("find: %+v", find)
	}

	// Settings: languages are checked.
	var settings map[string]any
	json.Unmarshal(do(h, "GET", "/api/settings", "", "").Body.Bytes(), &settings)
	if sub, _ := settings["subtitles"].(map[string]any); sub["openSubtitlesKey"] != "k" {
		t.Errorf("settings %v", settings["subtitles"])
	}
	bad := `{"quality":{"resolutions":["1080p"]},"subtitles":{"languages":["swedish"]}}`
	if w := do(h, "PUT", "/api/settings", bad, ""); w.Code != 400 {
		t.Errorf("bad language: %d", w.Code)
	}
	good := `{"quality":{"resolutions":["1080p"]},"subtitles":{"languages":[" SV","en","sv"],"subdlKey":"x"}}`
	if w := do(h, "PUT", "/api/settings", good, ""); w.Code != 204 {
		t.Errorf("save: %d %s", w.Code, w.Body)
	}
	if got := s.conf.Get().Subtitles; !slices.Equal(got.Languages, []string{"sv", "en"}) || got.SubdlKey != "x" {
		t.Errorf("saved %+v", got)
	}
}

func TestSubtitlesForAMovedFile(t *testing.T) {
	f := newFakeSubtitleSites(t)
	s, h, it := newSubtitleServer(t)
	m, _ := s.st.Media(it.MediaID)
	os.RemoveAll(filepath.Dir(it.Path))

	// Nothing is searched or downloaded for a file that is gone, and the
	// error says where it was expected.
	if got := s.subs.Missing(it); got != nil {
		t.Errorf("missing for a gone file: %v", got)
	}
	_, err := s.subs.FindMissing(context.Background(), m, it, nil)
	if err == nil || !strings.Contains(err.Error(), it.Path) || f.osHits.Load() != 0 {
		t.Errorf("find: %v, %d searches", err, f.osHits.Load())
	}
	_, err = s.subs.Fetch(context.Background(), m, it, subtitles.Result{Provider: "OpenSubtitles", ID: "11", Language: "sv"})
	if err == nil || !strings.Contains(err.Error(), "no longer at") {
		t.Errorf("fetch: %v", err)
	}
	var info struct{ FileGone string }
	json.Unmarshal(do(h, "GET", "/api/items/"+strconv.FormatInt(it.ID, 10)+"/subtitles", "", "").Body.Bytes(), &info)
	if !strings.Contains(info.FileGone, it.Path) {
		t.Errorf("fileGone %q", info.FileGone)
	}
}

func TestSubtitleJob(t *testing.T) {
	newFakeSubtitleSites(t)
	s, h, it := newSubtitleServer(t)
	path := "/api/media/" + strconv.FormatInt(it.MediaID, 10) + "/subtitles"

	type jobReply struct {
		Job     *subtitleJob
		Message string
	}
	var start jobReply
	w := do(h, "POST", path+"/find", "", "")
	json.Unmarshal(w.Body.Bytes(), &start)
	if w.Code != 202 || start.Job == nil || start.Job.Total != 1 || start.Job.What != "the movie" {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}

	// Followed until done: both languages found.
	var j *subtitleJob
	for deadline := time.Now().Add(5 * time.Second); ; {
		var got jobReply
		json.Unmarshal(do(h, "GET", path+"/job", "", "").Body.Bytes(), &got)
		j = got.Job
		if j != nil && !j.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still running: %+v", j)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if j.Done != 1 || j.Found != 2 || j.Failed != 0 || j.Now != "" || j.Finished.IsZero() {
		t.Errorf("finished job %+v", j)
	}
	// The movie's page carries it too.
	var media struct{ SubtitleJob *subtitleJob }
	json.Unmarshal(do(h, "GET", "/api/media/"+strconv.FormatInt(it.MediaID, 10), "", "").Body.Bytes(), &media)
	if media.SubtitleJob == nil || media.SubtitleJob.Found != 2 {
		t.Errorf("media page job %+v", media.SubtitleJob)
	}

	// Nothing left to find.
	var again jobReply
	json.Unmarshal(do(h, "POST", path+"/find", "", "").Body.Bytes(), &again)
	if again.Job != nil || !strings.Contains(again.Message, "Nothing is missing") {
		t.Errorf("again: %+v", again)
	}

	// While one runs, asking again gives that one.
	m, _ := s.st.Media(it.MediaID)
	s.subs.mu.Lock()
	s.subs.jobs[m.ID] = &subtitleJob{MediaID: m.ID, What: "the movie", Total: 9, Running: true}
	s.subs.mu.Unlock()
	os.Remove(filepath.Join(filepath.Dir(it.Path), "The Matrix (1999).sv.srt"))
	w = do(h, "POST", path+"/find", "", "")
	json.Unmarshal(w.Body.Bytes(), &again)
	if w.Code != 200 || again.Job == nil || again.Job.Total != 9 {
		t.Errorf("while running: %d %s", w.Code, w.Body)
	}
}

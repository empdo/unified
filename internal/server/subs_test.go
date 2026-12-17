package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/subfinder"
	"unified/internal/subtitles"
	"unified/internal/subtitles/subtitlestest"
)

// newSubtitleServer is a server with a movie in the library, and subtitles
// in Swedish and English wanted.
func newSubtitleServer(t *testing.T) (*server, http.Handler, store.Item) {
	s, h := newTestServer(t, "")
	if err := s.conf.Update(func(c *config.Settings) error {
		c.TMDBKey = "key"
		c.Subtitles = config.Subtitles{
			Languages: []string{"sv", "en"}, OpenSubtitlesKey: "k", OpenSubtitlesUser: "u", OpenSubtitlesPassword: "p", SubdlKey: "d",
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s, h, subtitlestest.AddMatrix(t, s.st, s.conf.Get().MoviesDir)
}

func TestSubtitleAPI(t *testing.T) {
	subtitlestest.NewSites(t)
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
	subtitlestest.NewSites(t)
	_, h, it := newSubtitleServer(t)
	os.RemoveAll(filepath.Dir(it.Path))

	// The page says where the file was expected.
	var info struct{ FileGone string }
	json.Unmarshal(do(h, "GET", "/api/items/"+strconv.FormatInt(it.ID, 10)+"/subtitles", "", "").Body.Bytes(), &info)
	if !strings.Contains(info.FileGone, it.Path) {
		t.Errorf("fileGone %q", info.FileGone)
	}
}

func TestSubtitleJob(t *testing.T) {
	sites := subtitlestest.NewSites(t)
	_, h, it := newSubtitleServer(t)
	path := "/api/media/" + strconv.FormatInt(it.MediaID, 10) + "/subtitles"

	type jobReply struct {
		Job     *subfinder.Job
		Message string
	}
	var start jobReply
	w := do(h, "POST", path+"/find", "", "")
	json.Unmarshal(w.Body.Bytes(), &start)
	if w.Code != 202 || start.Job == nil || start.Job.Total != 1 || start.Job.What != "the movie" {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}

	// Followed until done: both languages found.
	var j *subfinder.Job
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
	var media struct{ SubtitleJob *subfinder.Job }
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
	sites.Gate = make(chan struct{})
	os.Remove(filepath.Join(filepath.Dir(it.Path), "The Matrix (1999).sv.srt"))
	var running jobReply
	w = do(h, "POST", path+"/find", "", "")
	json.Unmarshal(w.Body.Bytes(), &running)
	if w.Code != 202 || running.Job == nil || !running.Job.Running {
		t.Fatalf("second search: %d %s", w.Code, w.Body)
	}
	w = do(h, "POST", path+"/find", "", "")
	json.Unmarshal(w.Body.Bytes(), &again)
	if w.Code != 200 || again.Job == nil || !again.Job.Started.Equal(running.Job.Started) {
		t.Errorf("while running: %d %s", w.Code, w.Body)
	}
	close(sites.Gate)
}

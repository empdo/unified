package runner

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"unified/internal/store"
)

func hookFixture() (store.Media, store.Item) {
	m := store.Media{ID: 1, Kind: "show", TMDBID: 209867, Title: "Frieren", Year: 2023, Profile: "anime"}
	it := store.Item{ID: 2, MediaID: 1, Season: 1, Episode: 29, TVDBSeason: 2, TVDBEpisode: 1, Title: "A Title", Path: "/tv/old.mp4"}
	return m, it
}

func TestImportEvent(t *testing.T) {
	m, it := hookFixture()
	e := newImportEvent("Rel.Name-GRP", m, it, "/tv/new.mkv", "ja")
	if e.Event != "upgrade" || e.PreviousPath != "/tv/old.mp4" || e.TVDBSeason != 2 || e.OriginalLanguage != "ja" {
		t.Errorf("%+v", e)
	}
	it.Path = ""
	if e := newImportEvent("", m, it, "/tv/new.mkv", ""); e.Event != "import" || e.PreviousPath != "" {
		t.Errorf("%+v", e)
	}
	movie := store.Media{Kind: "movie", Title: "Film", Year: 2020, TMDBID: 5}
	if e := newImportEvent("", movie, store.Item{}, "/m/f.mkv", ""); e.Season != 0 || e.MediaType != "movie" {
		t.Errorf("%+v", e)
	}
}

func TestHookCommandGetsEnvironment(t *testing.T) {
	r := loopRunner(t)
	out := filepath.Join(t.TempDir(), "env.txt")
	m, it := hookFixture()
	r.runHookCommand(`env > '`+out+`'`, newImportEvent("Rel.Name-GRP", m, it, "/tv/new.mkv", "ja"))
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"UNIFIED_EVENT=upgrade", "UNIFIED_PATH=/tv/new.mkv", "UNIFIED_PREVIOUS_PATH=/tv/old.mp4",
		"UNIFIED_MEDIA_TYPE=show", "UNIFIED_TITLE=Frieren", "UNIFIED_YEAR=2023", "UNIFIED_TMDB_ID=209867",
		"UNIFIED_SEASON=1", "UNIFIED_EPISODE=29", "UNIFIED_TVDB_SEASON=2", "UNIFIED_TVDB_EPISODE=1",
		"UNIFIED_EPISODE_TITLE=A Title", "UNIFIED_RELEASE=Rel.Name-GRP", "UNIFIED_ORIGINAL_LANGUAGE=ja",
		"UNIFIED_PROFILE=anime",
	} {
		if !strings.Contains("\n"+string(b), "\n"+want+"\n") {
			t.Errorf("missing %s in\n%s", want, b)
		}
	}
}

func TestHookCommandFailureIsLogged(t *testing.T) {
	r := loopRunner(t)
	m, it := hookFixture()
	r.runHookCommand("echo one; echo oops >&2; exit 3", newImportEvent("", m, it, "/tv/new.mkv", ""))
	r.mu.Lock()
	log := strings.Join(r.lines, "\n")
	r.mu.Unlock()
	if !strings.Contains(log, "exit status 3") || !strings.Contains(log, "oops") {
		t.Errorf("log: %q", log)
	}
}

func TestHookURLGetsJSON(t *testing.T) {
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		var v map[string]any
		json.Unmarshal(b, &v)
		if req.Method != http.MethodPost {
			v = nil
		}
		got <- v
	}))
	defer srv.Close()
	r := loopRunner(t)
	r.cfg().OnImportURL = srv.URL
	m, it := hookFixture()
	r.runImportHooks("Rel.Name-GRP", m, it, "/tv/new.mkv")
	select {
	case v := <-got:
		if v["event"] != "upgrade" || v["path"] != "/tv/new.mkv" || v["tvdbSeason"] != float64(2) || v["tmdbId"] != float64(209867) {
			t.Errorf("payload %v", v)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the URL was not called")
	}
}

func TestHookURLFailureIsLogged(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	defer srv.Close()
	r := loopRunner(t)
	m, it := hookFixture()
	r.callHookURL(srv.URL, newImportEvent("", m, it, "/tv/new.mkv", ""))
	r.mu.Lock()
	log := strings.Join(r.lines, "\n")
	r.mu.Unlock()
	if !strings.Contains(log, "500") {
		t.Errorf("log: %q", log)
	}
}

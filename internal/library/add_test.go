package library

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/tmdb"
)

// fakeTMDB serves pages by path, and keeps the paths asked.
func fakeTMDB(t *testing.T, pages map[string]string) *[]string {
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		if r.URL.Query().Get("api_key") != "key" {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	old := tmdb.BaseURL
	tmdb.BaseURL = srv.URL
	t.Cleanup(func() { tmdb.BaseURL = old })
	return &asked
}

func openStore(t *testing.T) *store.Store {
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestAddMovie(t *testing.T) {
	fakeTMDB(t, map[string]string{
		"/movie/603":              `{"id":603,"title":"The Matrix","runtime":136}`,
		"/movie/603/external_ids": `{"imdb_id":"tt0133093","tvdb_id":5}`,
	})
	st := openStore(t)
	cfg := &config.Config{Settings: config.Settings{TMDBKey: "key"}}
	pick := tmdb.Result{ID: 603, Title: "The Matrix", Year: 1999, Poster: "/m.jpg", Overview: "o"}
	var asked [][2]int
	id, total, wanted, err := Add(cfg, st, "movie", pick, "", func(s, e int) bool {
		asked = append(asked, [2]int{s, e})
		return true
	})
	if err != nil || total != 1 || wanted != 1 {
		t.Fatalf("Add = %d, %d, %d, %v", id, total, wanted, err)
	}
	if len(asked) != 1 || asked[0] != [2]int{0, 0} {
		t.Errorf("want asked about %v, not season 0, episode 0", asked)
	}
	m, err := st.Media(id)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "The Matrix" || m.Year != 1999 || m.Poster != "/m.jpg" || m.Runtime != 136 || m.IMDBID != "tt0133093" {
		t.Errorf("media %+v", m)
	}
	// A movie has no TheTVDB id, whatever TMDB says.
	if m.TVDBID != 0 {
		t.Errorf("movie has TVDB id %d", m.TVDBID)
	}
	items, _ := st.Items(id)
	if len(items) != 1 || items[0].State != "wanted" || items[0].Season != 0 {
		t.Errorf("items %+v", items)
	}
}

// What TMDB cannot tell does not stop a movie being added.
func TestAddMovieWithoutDetails(t *testing.T) {
	asked := fakeTMDB(t, nil)
	st := openStore(t)
	cfg := &config.Config{Settings: config.Settings{TMDBKey: "key"}}
	id, total, wanted, err := Add(cfg, st, "movie", tmdb.Result{ID: 7, Title: "Obscure", Year: 2001}, "", func(int, int) bool { return false })
	if err != nil || total != 1 || wanted != 0 {
		t.Fatalf("Add = %d, %d, %d, %v", id, total, wanted, err)
	}
	m, _ := st.Media(id)
	if m.Runtime != 0 || m.IMDBID != "" {
		t.Errorf("media %+v", m)
	}
	if len(*asked) == 0 {
		t.Error("TMDB was not asked")
	}
	items, _ := st.Items(id)
	if len(items) != 1 || items[0].State == "wanted" {
		t.Errorf("items %+v", items)
	}
}

func TestAddShow(t *testing.T) {
	fakeTMDB(t, map[string]string{
		"/tv/100":          `{"id":100,"name":"Show","episode_run_time":[40,50],"seasons":[{"season_number":0},{"season_number":1},{"season_number":2}]}`,
		"/tv/100/season/0": `{"episodes":[{"episode_number":1,"name":"Special","runtime":5}]}`,
		"/tv/100/season/1": `{"episodes":[{"episode_number":1,"name":"Pilot","air_date":"2020-01-01","runtime":44},{"episode_number":2,"name":"Two","air_date":"2020-01-08"}]}`,
		"/tv/100/season/2": `{"episodes":[{"episode_number":1,"name":"Back","air_date":"2021-01-01","runtime":90}]}`,
		// Not on TheTVDB: TheXEM is not asked.
		"/tv/100/external_ids": `{"tvdb_id":null,"imdb_id":"tt99"}`,
	})
	st := openStore(t)
	cfg := &config.Config{Settings: config.Settings{TMDBKey: "key"}}
	pick := tmdb.Result{ID: 100, Title: "Show", Year: 2020}
	id, total, wanted, err := Add(cfg, st, "show", pick, "", func(s, e int) bool { return s == 1 })
	if err != nil || total != 3 || wanted != 2 {
		t.Fatalf("Add = %d, %d, %d, %v", id, total, wanted, err)
	}
	items, _ := st.Items(id)
	if len(items) != 3 {
		t.Fatalf("items %+v", items)
	}
	byKey := map[[2]int]store.Item{}
	for _, it := range items {
		byKey[[2]int{it.Season, it.Episode}] = it
	}
	if it := byKey[[2]int{1, 1}]; it.Title != "Pilot" || it.AirDate != "2020-01-01" || it.State != "wanted" || it.Runtime != 44 {
		t.Errorf("S01E01 %+v", it)
	}
	if it := byKey[[2]int{2, 1}]; it.State == "wanted" || it.Runtime != 90 {
		t.Errorf("S02E01 %+v", it)
	}
	if _, ok := byKey[[2]int{0, 1}]; ok {
		t.Error("a special was added")
	}
	m, _ := st.Media(id)
	// The show's general runtime is the average of TMDB's episode runtimes;
	// an episode without its own stays 0 and uses it when read.
	if m.Runtime != 45 || m.IMDBID != "tt99" || m.TVDBID != 0 {
		t.Errorf("media %+v", m)
	}
	if it := byKey[[2]int{1, 2}]; it.Runtime != 0 {
		t.Errorf("S01E02 has runtime %d of its own", it.Runtime)
	}
}

func TestAddShowFailsWhenEpisodesDo(t *testing.T) {
	fakeTMDB(t, nil)
	st := openStore(t)
	cfg := &config.Config{Settings: config.Settings{TMDBKey: "key"}}
	_, _, _, err := Add(cfg, st, "show", tmdb.Result{ID: 5, Title: "Gone"}, "", func(int, int) bool { return true })
	if err == nil {
		t.Error("Add did not fail when TMDB has no such show")
	}
	// The wrong key is a failure too.
	cfg.TMDBKey = "wrong"
	if _, _, _, err := Add(cfg, st, "show", tmdb.Result{ID: 6, Title: "Denied"}, "", func(int, int) bool { return true }); err == nil {
		t.Error("Add did not fail with a key TMDB refuses")
	}
}

func TestRefreshIDsAndRuntimes(t *testing.T) {
	fakeTMDB(t, map[string]string{
		"/tv/100":              `{"id":100,"name":"Show","episode_run_time":[30],"seasons":[{"season_number":1}]}`,
		"/tv/100/season/1":     `{"episodes":[{"episode_number":1,"runtime":22}]}`,
		"/tv/100/external_ids": `{"tvdb_id":424536,"imdb_id":"tt1"}`,
	})
	st := openStore(t)
	cfg := &config.Config{Settings: config.Settings{TMDBKey: "key"}}
	id, _ := st.AddMedia(store.Media{Kind: "show", TMDBID: 100, Title: "Show", Year: 2020})
	st.UpsertItem(id, 1, 1, "One", "", true)
	m, _ := st.Media(id)

	if err := RefreshIDs(cfg, st, m); err != nil {
		t.Fatal(err)
	}
	if err := RefreshRuntimes(cfg, st, m); err != nil {
		t.Fatal(err)
	}
	m, _ = st.Media(id)
	items, _ := st.Items(id)
	if m.TVDBID != 424536 || m.IMDBID != "tt1" || m.Runtime != 30 || len(items) != 1 || items[0].Runtime != 22 {
		t.Errorf("media %+v, items %+v", m, items)
	}

	// TMDB refusing the lookups is an error the caller sees.
	cfg.TMDBKey = "wrong"
	if err := RefreshIDs(cfg, st, m); err == nil {
		t.Error("RefreshIDs hid a refused key")
	}
	if err := RefreshRuntimes(cfg, st, m); err == nil {
		t.Error("RefreshRuntimes hid a refused key")
	}
	// ... and what is known is kept.
	if m2, _ := st.Media(id); m2.TVDBID != 424536 || m2.Runtime != 30 {
		t.Errorf("media after failure %+v", m2)
	}
}

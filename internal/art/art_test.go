package art

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/tmdb"
)

func TestFillAddsMissingPosters(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bare, _ := st.AddMedia(store.Media{Kind: "movie", TMDBID: 603, Title: "The Matrix", Year: 1999})
	has, _ := st.AddMedia(store.Media{Kind: "movie", TMDBID: 604, Title: "Reloaded", Year: 2003, Poster: "/kept.jpg"})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/3/movie/603" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.Write([]byte(`{"id":603,"title":"The Matrix","poster_path":"/matrix.jpg","overview":"A hacker learns."}`))
	}))
	defer srv.Close()
	old := tmdb.BaseURL
	tmdb.BaseURL = srv.URL + "/3"
	defer func() { tmdb.BaseURL = old }()

	warned := false
	Fill(context.Background(), func() *config.Config { return &config.Config{Settings: config.Settings{TMDBKey: "key"}} }, st,
		func(string, ...any) { warned = true })
	if warned {
		t.Error("warned")
	}
	if m, _ := st.Media(bare); m.Poster == "" || m.Overview != "A hacker learns." {
		t.Errorf("filled in %+v", m)
	}
	if m, _ := st.Media(has); m.Poster != "/kept.jpg" {
		t.Errorf("a poster that was there changed: %+v", m)
	}
}

func TestFillNeedsAKey(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, _ := st.AddMedia(store.Media{Kind: "movie", TMDBID: 603, Title: "The Matrix", Year: 1999})
	Fill(context.Background(), func() *config.Config { return &config.Config{} }, st, func(string, ...any) { t.Error("warned") })
	if m, _ := st.Media(id); m.Poster != "" {
		t.Errorf("poster %q without a key", m.Poster)
	}
}

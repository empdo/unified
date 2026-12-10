package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/jellyfin"
	"unified/internal/subtitles"
)

func TestMatchFolder(t *testing.T) {
	libs := []jellyfin.Library{
		{Name: "Movies", CollectionType: "movies", Locations: []string{"/data/movies"}},
		{Name: "Shows", CollectionType: "tvshows", Locations: []string{"/data/tv", "/data/anime"}},
		{Name: "Home videos", CollectionType: "homevideos", Locations: []string{"/data/home"}},
	}
	for _, c := range []struct{ dir, kind, want string }{
		{"/media/movies", "movies", "/data/movies"}, // the only movie folder
		{"/media/tv", "tvshows", "/data/tv"},        // of two, the one named alike
		{"/media/shows", "tvshows", ""},             // of two, none named alike
		{"/data/anime", "tvshows", "/data/anime"},   // the same path
	} {
		if got := matchFolder(c.dir, c.kind, libs); got != c.want {
			t.Errorf("matchFolder(%s, %s) = %q, want %q", c.dir, c.kind, got, c.want)
		}
	}
	// A mixed library counts when no library is of the kind.
	mixed := []jellyfin.Library{{Name: "All", Locations: []string{`D:\Media\`}}}
	if got := matchFolder("/media/movies", "movies", mixed); got != `D:\Media` {
		t.Errorf("mixed: %q", got)
	}

	maps := []pathMap{{"/media/movies", "/data/movies"}, {"/media/tv", `D:\TV`}}
	for in, want := range map[string]string{
		"/media/movies/Film (2020)":        "/data/movies/Film (2020)",
		"/media/tv/Show (2022)/Season 01":  `D:\TV\Show (2022)\Season 01`,
		"/media/tv":                        `D:\TV`,
		"/media/tvshows/Elsewhere":         "",
		"/media/downloads/Film.2020.1080p": "",
	} {
		got, ok := translate(maps, in)
		if got != want || ok != (want != "") {
			t.Errorf("translate(%s) = %q %v, want %q", in, got, ok, want)
		}
	}
}

// fakeJellyfinLibrary has a movie library at /data/movies and records what
// it is told.
type fakeJellyfinLibrary struct {
	mu        sync.Mutex
	updated   []string
	refreshes int
	got       chan struct{}
}

func newFakeJellyfinLibrary(t *testing.T) (*fakeJellyfinLibrary, string) {
	f := &fakeJellyfinLibrary{got: make(chan struct{}, 10)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), `Token="jfkey"`) {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /System/Info":
			w.Write([]byte(`{"ServerName":"home","Version":"10.11.0"}`))
		case "GET /Library/VirtualFolders":
			w.Write([]byte(`[{"Name":"Movies","CollectionType":"movies","Locations":["/data/movies"]}]`))
		case "POST /Library/Media/Updated":
			var body struct {
				Updates []struct{ Path, UpdateType string }
			}
			json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			for _, u := range body.Updates {
				f.updated = append(f.updated, u.Path)
			}
			f.mu.Unlock()
			w.WriteHeader(204)
			f.got <- struct{}{}
		case "POST /Library/Refresh":
			f.mu.Lock()
			f.refreshes++
			f.mu.Unlock()
			w.WriteHeader(204)
			f.got <- struct{}{}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func (f *fakeJellyfinLibrary) wait(t *testing.T) {
	t.Helper()
	select {
	case <-f.got:
	case <-time.After(5 * time.Second):
		t.Fatal("Jellyfin was not told")
	}
}

func TestJellyfinToldOfSubtitles(t *testing.T) {
	newFakeSubtitleSites(t)
	s, h, it := newSubtitleServer(t)
	jf, url := newFakeJellyfinLibrary(t)
	s.conf.Update(func(c *config.Config) error {
		c.JellyfinURL, c.JellyfinAPIKey = url, "jfkey"
		return nil
	})
	m, _ := s.st.Media(it.MediaID)

	// A saved subtitle: Jellyfin scans the movie's folder, as it sees it.
	if _, err := s.subs.Fetch(context.Background(), m, it, subtitles.Result{Provider: "OpenSubtitles", ID: "11", Language: "sv"}); err != nil {
		t.Fatal(err)
	}
	jf.wait(t)
	jf.mu.Lock()
	got := slices.Clone(jf.updated)
	jf.mu.Unlock()
	if !slices.Equal(got, []string{"/data/movies/The Matrix (1999)"}) {
		t.Errorf("updated %v", got)
	}

	// A file somewhere Jellyfin has no library for: it scans everything.
	s.jelly.Changed([]string{"/somewhere/else/x.mkv"})
	jf.wait(t)
	if jf.refreshes != 1 {
		t.Errorf("refreshes %d", jf.refreshes)
	}

	// The settings page's check.
	var check jellyfinCheck
	json.Unmarshal(do(h, "POST", "/api/jellyfin/test", `{"url":"`+url+`","apiKey":"jfkey"}`, "").Body.Bytes(), &check)
	if !check.OK || check.Server != "home" || check.Movies != "/data/movies" || check.TV != "" {
		t.Errorf("check %+v", check)
	}
	json.Unmarshal(do(h, "POST", "/api/jellyfin/test", `{"url":"`+url+`","apiKey":"wrong"}`, "").Body.Bytes(), &check)
	if check.OK || !strings.Contains(check.Error, "API key") {
		t.Errorf("wrong key: %+v", check)
	}

	// Without a key, Jellyfin is left alone.
	s.conf.Update(func(c *config.Config) error { c.JellyfinAPIKey = ""; return nil })
	s.jelly.Changed([]string{it.Path})
	select {
	case <-jf.got:
		t.Error("told Jellyfin without an API key")
	case <-time.After(200 * time.Millisecond):
	}
}

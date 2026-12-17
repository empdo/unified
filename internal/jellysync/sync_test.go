package jellysync

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/jellyfin"
	"unified/internal/jellysync/jellysynctest"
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

func newSync(t *testing.T, url string) (*Sync, *config.Config) {
	t.Helper()
	dir := t.TempDir()
	c := &config.Config{
		Startup:  config.Startup{MoviesDir: filepath.Join(dir, "movies"), TVDir: filepath.Join(dir, "tv")},
		Settings: config.Settings{JellyfinURL: url, JellyfinAPIKey: "jfkey"},
	}
	return New(func() *config.Config { return c }, func(string, ...any) {}), c
}

func TestChanged(t *testing.T) {
	jf, url := jellysynctest.New(t)
	s, c := newSync(t, url)
	c.MoviesDir = "/media/movies"

	// A file in a folder Jellyfin has a library for: it scans that folder, as
	// it sees it.
	s.Changed([]string{"/media/movies/The Matrix (1999)/The Matrix (1999).sv.srt"})
	jf.Wait(t)
	jf.Mu.Lock()
	got := slices.Clone(jf.Updated)
	jf.Mu.Unlock()
	if !slices.Equal(got, []string{"/data/movies/The Matrix (1999)"}) {
		t.Errorf("updated %v", got)
	}

	// A file somewhere Jellyfin has no library for: it scans everything.
	s.Changed([]string{"/somewhere/else/x.mkv"})
	jf.Wait(t)
	jf.Mu.Lock()
	refreshes := jf.Refreshes
	jf.Mu.Unlock()
	if refreshes != 1 {
		t.Errorf("refreshes %d", refreshes)
	}

	// Without a key, Jellyfin is left alone.
	c.JellyfinAPIKey = ""
	s.Changed([]string{"/media/movies/x.mkv"})
	select {
	case <-jf.Got:
		t.Error("told Jellyfin without an API key")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestCheck(t *testing.T) {
	_, url := jellysynctest.New(t)
	c := &config.Config{Startup: config.Startup{MoviesDir: "/media/movies", TVDir: "/media/tv"}}
	if got := Check(c, url, "jfkey"); !got.OK || got.Server != "home" || got.Movies != "/data/movies" || got.TV != "" {
		t.Errorf("check %+v", got)
	}
	if got := Check(c, url, "wrong"); got.OK || !strings.Contains(got.Error, "API key") {
		t.Errorf("wrong key: %+v", got)
	}
}

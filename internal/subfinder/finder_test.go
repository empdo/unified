package subfinder

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/subtitles"
	"unified/internal/subtitles/subtitlestest"
)

// newFinder is a finder with a movie in the library, and subtitles in
// Swedish and English wanted.
func newFinder(t *testing.T) (*Finder, *store.Store, store.Item) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := `data_dir = "` + dir + `/data"
download_dir = "` + dir + `/downloads"
movies_dir = "` + dir + `/movies"
tv_dir = "` + dir + `/tv"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	conf, err := config.Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	if err := conf.Update(func(c *config.Settings) error {
		c.TMDBKey = "key"
		c.Subtitles = config.Subtitles{
			Languages: []string{"sv", "en"}, OpenSubtitlesKey: "k", OpenSubtitlesUser: "u", OpenSubtitlesPassword: "p", SubdlKey: "d",
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	quiet := func(string, ...any) {}
	f := New(conf.Get, st, quiet, quiet)
	return f, st, subtitlestest.AddMatrix(t, st, conf.Get().MoviesDir)
}

func TestFindMissingSubtitles(t *testing.T) {
	sites := subtitlestest.NewSites(t)
	s, st, it := newFinder(t)
	m, _ := st.Media(it.MediaID)

	if got := s.Missing(it); !slices.Equal(got, []string{"sv", "en"}) {
		t.Fatalf("missing before: %v", got)
	}
	// Swedish from OpenSubtitles; English only Subdl has.
	found, err := s.FindMissing(context.Background(), m, it, nil)
	if err != nil || !slices.Equal(found, []string{"sv", "en"}) {
		t.Fatalf("found %v, %v", found, err)
	}
	dir := filepath.Dir(it.Path)
	sv, _ := os.ReadFile(filepath.Join(dir, "The Matrix (1999).sv.srt"))
	en, _ := os.ReadFile(filepath.Join(dir, "The Matrix (1999).en.srt"))
	if !strings.Contains(string(sv), "Välkommen") || !strings.Contains(string(en), "Welcome") {
		t.Errorf("saved %q and %q", sv, en)
	}
	if got := s.Missing(it); len(got) != 0 {
		t.Errorf("still missing %v", got)
	}
	evs, _ := st.History(store.HistoryQuery{MediaID: m.ID, Limit: 10})
	if len(evs) < 2 || evs[0].Event != store.EventSubtitle {
		t.Errorf("history %+v", evs)
	}

	// Nothing missing: no site is asked.
	before := sites.OSHits.Load()
	if found, err := s.FindMissing(context.Background(), m, it, nil); err != nil || len(found) != 0 || sites.OSHits.Load() != before {
		t.Errorf("with nothing missing: %v %v", found, err)
	}
}

func TestSubtitlesFallBackWhenOutOfDownloads(t *testing.T) {
	sites := subtitlestest.NewSites(t)
	sites.OSQuota.Store(true)
	s, st, it := newFinder(t)
	m, _ := st.Media(it.MediaID)

	found, err := s.FindMissing(context.Background(), m, it, nil)
	if err != nil || !slices.Equal(found, []string{"sv", "en"}) {
		t.Fatalf("found %v, %v", found, err)
	}
	// OpenSubtitles is left alone until its quota renews.
	hits := sites.OSHits.Load()
	os.Remove(filepath.Join(filepath.Dir(it.Path), "The Matrix (1999).sv.srt"))
	s.FindMissing(context.Background(), m, it, nil)
	if sites.OSHits.Load() != hits {
		t.Error("OpenSubtitles was asked again while out of downloads")
	}
}

func TestSubtitlesForAMovedFile(t *testing.T) {
	sites := subtitlestest.NewSites(t)
	s, st, it := newFinder(t)
	m, _ := st.Media(it.MediaID)
	os.RemoveAll(filepath.Dir(it.Path))

	// Nothing is searched or downloaded for a file that is gone, and the
	// error says where it was expected.
	if got := s.Missing(it); got != nil {
		t.Errorf("missing for a gone file: %v", got)
	}
	_, err := s.FindMissing(context.Background(), m, it, nil)
	if err == nil || !strings.Contains(err.Error(), it.Path) || sites.OSHits.Load() != 0 {
		t.Errorf("find: %v, %d searches", err, sites.OSHits.Load())
	}
	_, err = s.Fetch(context.Background(), m, it, subtitles.Result{Provider: "OpenSubtitles", ID: "11", Language: "sv"})
	if err == nil || !strings.Contains(err.Error(), "no longer at") {
		t.Errorf("fetch: %v", err)
	}
}

func TestStartJoinsASearchThatRuns(t *testing.T) {
	sites := subtitlestest.NewSites(t)
	sites.Gate = make(chan struct{})
	s, st, it := newFinder(t)
	m, _ := st.Media(it.MediaID)

	first, started := s.Start(m, []store.Item{it}, "the movie")
	if !started || !first.Running || first.Total != 1 {
		t.Fatalf("start: %+v %v", first, started)
	}
	// While one runs, asking again gives that one.
	again, started := s.Start(m, []store.Item{it, it}, "the show")
	if started || again.Total != 1 || !again.Started.Equal(first.Started) {
		t.Errorf("while running: %+v %v", again, started)
	}
	close(sites.Gate)
	var j *Job
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if j = s.Job(m.ID); j != nil && !j.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still running: %+v", j)
		}
	}
	if j.Done != 1 || j.Found != 2 || j.Failed != 0 || j.Now != "" || j.Finished.IsZero() {
		t.Errorf("finished job %+v", j)
	}
}

package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/store"
)

// runLoop starts the loop on a runner made by loopRunner, as serve runs
// it, and stops it when the test ends.
func runLoop(t *testing.T, r *Runner) {
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx = ctx
	r.wake = make(chan struct{}, 1)
	r.wakeAll = make(chan struct{}, 1)
	r.fails = make(chan int64, 16)
	r.grabs = make(chan grabRequest)
	r.removes = make(chan removeRequest)
	r.imports = make(chan importDone)
	r.searchJobs = make(chan searchJob, 1)
	r.searchDone = make(chan searchResult)
	r.feeds = make(chan []feedPart)
	done := make(chan error, 1)
	go func() { done <- r.Run(true) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("loop: %v", err)
		}
	})
}

// A search that takes long, as with an indexer behind FlareSolverr, does
// not hold up the loop: a release grabbed by hand meanwhile starts at once.
func TestSearchDoesNotHoldUpTheLoop(t *testing.T) {
	asked := make(chan struct{}, 1)
	answer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		select {
		case asked <- struct{}{}:
		default:
		}
		select {
		case <-answer:
		case <-req.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(answer) }) // before the server closes
	r := loopRunner(t, config.Indexer{Name: "slow", URL: srv.URL})
	wantedMovie(t, r, "Film", 2020)
	other := wantedMovie(t, r, "Other", 2021)
	// So the round searches for Film alone.
	if err := r.st.SearchMissed([]int64{other.ID}, time.Now()); err != nil {
		t.Fatal(err)
	}
	runLoop(t, r)

	select {
	case <-asked:
	case <-time.After(10 * time.Second):
		t.Fatal("the indexer was never asked")
	}
	if cur := r.Snapshot().Search.Current; cur == nil || cur.Label != "Film (2020)" {
		t.Errorf("searching for %+v, want Film", cur)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.Grab(ctx, []int64{other.ID}, "Other.2021.1080p.WEB-DL.x264-GRP", magnet(9), ""); err != nil {
		t.Fatalf("grab while a search hangs: %v", err)
	}
	if got, _ := r.st.Item(other.ID); got.State != store.Downloading {
		t.Errorf("Other is %s, want downloading", got.State)
	}
}

// A round planned while a season pack is being searched leaves its episodes
// out; when no pack turns up, they are still searched one by one.
func TestEpisodesAfterPackDuringReplan(t *testing.T) {
	r := loopRunner(t, fakeIndexer(t,
		"Show.S01E01.1080p.WEB.h264-EP",
		"Show.S01E02.1080p.WEB.h264-EP",
	))
	items := wantedShow(t, r, "Show", 2)
	if err := r.planSearch(false); err != nil {
		t.Fatal(err)
	}
	job, err := r.nextSearch()
	if err != nil || job == nil || !job.pack {
		t.Fatalf("first search %+v, %v; want the season pack", job, err)
	}
	r.inFlight = job
	r.beginSearch(job)
	// A request wakes the loop meanwhile.
	if err := r.planSearch(false); err != nil {
		t.Fatal(err)
	}
	if len(r.plan) != 0 {
		t.Errorf("the new round plans %d searches for episodes being searched", len(r.plan))
	}
	r.inFlight = nil
	if err := r.finishSearch(r.runSearch(context.Background(), *job)); err != nil {
		t.Fatal(err)
	}
	for {
		job, err := r.nextSearch()
		if err != nil {
			t.Fatal(err)
		}
		if job == nil {
			break
		}
		if err := r.finishSearch(r.runSearch(context.Background(), *job)); err != nil {
			t.Fatal(err)
		}
	}
	for _, it := range items {
		if got, _ := r.st.Item(it.ID); got.State != store.Downloading {
			t.Errorf("episode %d is %s, want downloading", it.Episode, got.State)
		}
	}
}

// A season pack is only taken for the whole season. With an episode no
// longer wanted by the time the search is done, the rest are searched one
// by one.
func TestPackForPartOfASeason(t *testing.T) {
	r := loopRunner(t, fakeIndexer(t,
		"Show.S01.1080p.WEB.h264-PACK",
		"Show.S01E02.1080p.WEB.h264-EP",
	))
	items := wantedShow(t, r, "Show", 2)
	if err := r.planSearch(false); err != nil {
		t.Fatal(err)
	}
	job, err := r.nextSearch()
	if err != nil || job == nil || !job.pack {
		t.Fatalf("first search %+v, %v; want the season pack", job, err)
	}
	res := r.runSearch(context.Background(), *job)
	if err := r.st.SetItemWanted(items[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := r.finishSearch(res); err != nil {
		t.Fatal(err)
	}
	if err := r.grabWanted(); err != nil {
		t.Fatal(err)
	}
	dls, _ := r.st.Downloads(false)
	if len(dls) != 1 || dls[0].Name != "Show.S01E02.1080p.WEB.h264-EP" {
		t.Errorf("downloads %+v, want only the second episode", dls)
	}
}

func TestSearchDue(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		misses int
		ago    time.Duration
		due    bool
	}{
		{0, 0, true},
		{1, 2 * time.Hour, false},
		{1, 3 * time.Hour, true},
		{2, 5 * time.Hour, false},
		{2, 6 * time.Hour, true},
		{3, 11 * time.Hour, false},
		{3, 12 * time.Hour, true},
		{4, 23 * time.Hour, false},
		{4, 24 * time.Hour, true},
		{40, 23 * time.Hour, false},
		{40, 24 * time.Hour, true},
	} {
		it := store.Item{SearchMisses: c.misses, SearchedAt: now.Add(-c.ago)}
		if got := searchDue(it, now); got != c.due {
			t.Errorf("%d misses, last %s ago: due %v, want %v", c.misses, c.ago, got, c.due)
		}
	}
}

// An item searched for in vain is not searched again on the next wake, as
// when someone requests something else, but searching for everything
// does search it.
func TestSearchBacksOff(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("t") != "caps" {
			asked.Add(1)
		}
		w.Write([]byte(`<?xml version="1.0"?><rss><channel></channel></rss>`))
	}))
	t.Cleanup(srv.Close)
	r := loopRunner(t, config.Indexer{Name: "empty", URL: srv.URL})
	film := wantedMovie(t, r, "Film", 2020)

	if err := r.grabWanted(); err != nil {
		t.Fatal(err)
	}
	got, _ := r.st.Item(film.ID)
	if asked.Load() != 1 || got.SearchMisses != 1 || got.SearchedAt.IsZero() {
		t.Fatalf("after one search: asked %d times, %d misses at %v", asked.Load(), got.SearchMisses, got.SearchedAt)
	}
	if err := r.grabWanted(); err != nil {
		t.Fatal(err)
	}
	if asked.Load() != 1 {
		t.Errorf("searched again at once: asked %d times", asked.Load())
	}
	if err := r.planSearch(true); err != nil {
		t.Fatal(err)
	}
	for {
		job, err := r.nextSearch()
		if err != nil {
			t.Fatal(err)
		}
		if job == nil {
			break
		}
		if err := r.finishSearch(r.runSearch(context.Background(), *job)); err != nil {
			t.Fatal(err)
		}
	}
	got, _ = r.st.Item(film.ID)
	if asked.Load() != 2 || got.SearchMisses != 2 {
		t.Errorf("searching for everything: asked %d times, %d misses", asked.Load(), got.SearchMisses)
	}
}

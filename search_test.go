package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/store"
)

// runLoop starts the loop on a runner made by loopRunner, as serve runs
// it, and stops it when the test ends.
func runLoop(t *testing.T, r *runner) {
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx = ctx
	r.wake = make(chan struct{}, 1)
	r.fails = make(chan int64, 16)
	r.grabs = make(chan grabRequest)
	r.removes = make(chan removeRequest)
	r.imports = make(chan importDone)
	r.searchJobs = make(chan searchJob, 1)
	r.searchDone = make(chan searchResult)
	r.feeds = make(chan []feedPart)
	done := make(chan error, 1)
	go func() { done <- r.loop(true) }()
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
	r.exhausted[other.ID] = true // so the round searches for Film alone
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
	if err := r.Grab(ctx, []int64{other.ID}, "Other.2021.1080p.WEB-DL.x264-GRP", magnet(9)); err != nil {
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
	if err := r.planSearch(); err != nil {
		t.Fatal(err)
	}
	job, err := r.nextSearch()
	if err != nil || job == nil || !job.pack {
		t.Fatalf("first search %+v, %v; want the season pack", job, err)
	}
	r.inFlight = job
	r.beginSearch(job)
	// A request wakes the loop meanwhile.
	if err := r.planSearch(); err != nil {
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
	if err := r.planSearch(); err != nil {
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

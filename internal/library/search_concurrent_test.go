package library

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/release"
)

// fakeIndexer is a Torznab server with no ids to search by, that answers a
// search for a title after delay with one release named after the indexer,
// or fails with 500.
type fakeIndexer struct {
	*httptest.Server
	delay time.Duration
	fail  bool

	mu       sync.Mutex
	asked    []string
	inFlight int
	most     int // the most searches at once
}

func newFakeIndexer(t *testing.T, name string, delay time.Duration, fail bool) *fakeIndexer {
	f := &fakeIndexer{delay: delay, fail: fail}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("t") == "caps" {
			w.Write([]byte(`<caps/>`))
			return
		}
		f.mu.Lock()
		f.asked = append(f.asked, q.Get("q"))
		f.inFlight++
		f.most = max(f.most, f.inFlight)
		f.mu.Unlock()
		defer func() { f.mu.Lock(); f.inFlight--; f.mu.Unlock() }()
		select {
		case <-time.After(f.delay):
		case <-r.Context().Done():
			return
		}
		if f.fail {
			http.Error(w, "broken", http.StatusInternalServerError)
			return
		}
		// One release a title, so the order of queries shows too.
		title := strings.NewReplacer(" ", ".").Replace(q.Get("q"))
		w.Write([]byte(`<rss><channel><item><title>` + name + `.` + title + `.1080p.WEB-DL-GRP</title><link>magnet:?xt=urn:btih:` +
			strings.Repeat("a", 40) + `</link></item></channel></rss>`))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeIndexer) indexer(name string) config.Indexer {
	return config.Indexer{Name: name, URL: f.URL}
}

func twoTitles() release.Want {
	return release.Want{Title: "Show", Aliases: []string{"Other"}, Show: true, Season: 1, Episode: 2, Count: 1}
}

// Searching takes as long as the slowest indexer, not all of them together;
// an indexer's own queries still go one at a time; and the releases are in
// the indexers' order, not that they answered in.
func TestSearchAsksIndexersAtTheSameTime(t *testing.T) {
	const delay = 300 * time.Millisecond
	// The first answers last.
	a := newFakeIndexer(t, "A", 2*delay, false)
	b := newFakeIndexer(t, "B", delay/3, false)
	c := newFakeIndexer(t, "C", delay, false)
	cfg := &config.Config{Settings: config.Settings{Indexers: []config.Indexer{a.indexer("a"), b.indexer("b"), c.indexer("c")}}}

	start := time.Now()
	rels, answered := Search(context.Background(), cfg, twoTitles(), t.Errorf, nil)
	took := time.Since(start)

	// A's two queries are one after another: 4 delays, against the sum of
	// everything's 2*2 + 2/3 + 2 = 6.7 delays if nothing were at the same time.
	if took < 4*delay || took > 5*delay+delay/2 {
		t.Errorf("took %v, want about the slowest indexer's two queries, %v", took, 4*delay)
	}
	if !answered {
		t.Error("nothing answered")
	}
	var got []string
	for _, r := range rels {
		got = append(got, r.Title)
	}
	want := "A.Show.S01E02.1080p.WEB-DL-GRP A.Other.S01E02.1080p.WEB-DL-GRP " +
		"B.Show.S01E02.1080p.WEB-DL-GRP B.Other.S01E02.1080p.WEB-DL-GRP " +
		"C.Show.S01E02.1080p.WEB-DL-GRP C.Other.S01E02.1080p.WEB-DL-GRP"
	if strings.Join(got, " ") != want {
		t.Errorf("releases\n got %v\nwant %s", got, want)
	}
	for _, f := range []*fakeIndexer{a, b, c} {
		if f.most != 1 {
			t.Errorf("%d searches at once of one indexer, want its queries one at a time", f.most)
		}
	}
}

// One indexer failing does not stop the others, is recorded as it is for the
// next search, and is told of.
func TestSearchGoesOnPastAFailingIndexer(t *testing.T) {
	a := newFakeIndexer(t, "A", 0, false)
	broken := newFakeIndexer(t, "B", 0, true)
	c := newFakeIndexer(t, "C", 50*time.Millisecond, false)
	cfg := &config.Config{Settings: config.Settings{Indexers: []config.Indexer{a.indexer("a"), broken.indexer("broken"), c.indexer("c")}}}

	var health IndexerHealth
	var warned []string
	rels, answered := Search(context.Background(), cfg, twoTitles(), func(f string, a ...any) { warned = append(warned, f) }, &health)
	if !answered || len(rels) != 4 {
		t.Errorf("answered %v with %d releases, want those of a and c", answered, len(rels))
	}
	if _, down := health.Down("broken"); !down {
		t.Error("the failing indexer was not recorded")
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "indexer error") {
		t.Errorf("warned %q", warned)
	}

	// Now it is skipped: not asked at all.
	before := len(broken.asked)
	Search(context.Background(), cfg, twoTitles(), t.Errorf, &health)
	if len(broken.asked) != before {
		t.Error("a down indexer was asked")
	}
}

// What the indexers' goroutines tell must be safe with -race: done is called
// one at a time.
func TestSearchEachCallsDoneOneAtATime(t *testing.T) {
	var ixs []config.Indexer
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		ixs = append(ixs, newFakeIndexer(t, n, 10*time.Millisecond, n == "c").indexer(n))
	}
	var health IndexerHealth
	var inside atomic.Int32
	var order []int
	SearchEach(context.Background(), ixs, twoTitles(), &health, func(i int, f Found) {
		if inside.Add(1) != 1 {
			t.Error("done called at the same time as itself")
		}
		time.Sleep(5 * time.Millisecond)
		order = append(order, i) // no lock: that is the point
		if f.Indexer.Name != ixs[i].Name || (f.Err != nil) != (ixs[i].Name == "c") || (f.Err != nil && f.Until.IsZero()) {
			t.Errorf("%d: %+v", i, f)
		}
		if f.Took < 10*time.Millisecond {
			t.Errorf("took %v", f.Took)
		}
		inside.Add(-1)
	})
	if len(order) != 5 {
		t.Errorf("done for %v", order)
	}
}

// Giving up on a search (the page was closed) is not the indexers' fault.
func TestSearchCancelledRecordsNothing(t *testing.T) {
	slow := newFakeIndexer(t, "S", 5*time.Second, false)
	var health IndexerHealth
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	start := time.Now()
	Search(ctx, &config.Config{Settings: config.Settings{Indexers: []config.Indexer{slow.indexer("slow")}}}, twoTitles(), func(string, ...any) {}, &health)
	if time.Since(start) > 2*time.Second {
		t.Error("the search went on after it was cancelled")
	}
	if _, down := health.Down("slow"); down {
		t.Error("an indexer was recorded as failing because the search was cancelled")
	}
}

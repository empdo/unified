package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/tsgen"
)

// fakeTorznab is an indexer that answers a text search with one release
// named after it, once gate is closed (when there is one), and counts what it
// is asked.
type fakeTorznab struct {
	*httptest.Server
	gate chan struct{}
	fail bool

	mu    sync.Mutex
	asked int
}

func newFakeTorznab(t *testing.T, name string, gate chan struct{}, fail bool) *fakeTorznab {
	f := &fakeTorznab{gate: gate, fail: fail}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			w.Write([]byte(`<caps/>`))
			return
		}
		f.mu.Lock()
		f.asked++
		f.mu.Unlock()
		if f.gate != nil {
			select {
			case <-f.gate:
			case <-r.Context().Done():
				return
			}
		}
		if f.fail {
			http.Error(w, "broken", http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`<rss><channel><item><title>Film.2020.1080p.WEB-DL.x264-` + name + `</title><link>magnet:?xt=urn:btih:` +
			strings.Repeat("a", 40) + `</link><size>2000000000</size></item></channel></rss>`))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeTorznab) timesAsked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

// stream is an open GET /api/releases, read a line at a time.
type stream struct {
	t    *testing.T
	body *bufio.Scanner
	head http.Header
}

func (s *stream) next() releasesEvent {
	s.t.Helper()
	lines := make(chan []byte, 1)
	go func() {
		if s.body.Scan() {
			lines <- s.body.Bytes()
		} else {
			lines <- nil
		}
	}()
	select {
	case line := <-lines:
		if line == nil {
			s.t.Fatal("the answer ended")
		}
		if err := tsgen.Check(reflect.TypeFor[releasesEvent](), line); err != nil {
			s.t.Errorf("%v\n%s", err, line)
		}
		var ev releasesEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			s.t.Fatal(err)
		}
		return ev
	case <-time.After(3 * time.Second):
		s.t.Fatal("no event within 3 seconds: the answer is not flushed as it goes")
		return releasesEvent{}
	}
}

// open asks for the releases of the movie, and returns once the answer starts.
func openReleases(t *testing.T, h http.Handler, query string) *stream {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/api/releases?media=1&" + query)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != 200 {
		t.Fatalf("status %s", resp.Status)
	}
	return &stream{t, bufio.NewScanner(resp.Body), resp.Header}
}

func releasesServer(t *testing.T, ixs ...config.Indexer) (*server, http.Handler) {
	s, h := newTestServer(t, "")
	if _, err := s.st.AddMedia(store.Media{Kind: "movie", TMDBID: 7, Title: "Film", Year: 2020}); err != nil {
		t.Fatal(err)
	}
	s.conf.Update(func(c *config.Settings) error { c.Indexers = ixs; return nil })
	return s, h
}

// The answer is told as the indexers answer: each event is readable while the
// slow indexer is still being waited for, and the candidates are of what is
// found so far, in the indexers' order.
func TestReleasesStreamsAsIndexersAnswer(t *testing.T) {
	gate := make(chan struct{})
	slow := newFakeTorznab(t, "SLOW", gate, false)
	fast := newFakeTorznab(t, "FAST", nil, false)
	broken := newFakeTorznab(t, "BROKEN", nil, true)
	s, h := releasesServer(t,
		config.Indexer{Name: "slow", URL: slow.URL},
		config.Indexer{Name: "fast", URL: fast.URL},
		config.Indexer{Name: "broken", URL: broken.URL},
	)
	st := openReleases(t, h, "")
	if got := st.head.Get("Content-Type"); got != "application/x-ndjson" {
		t.Errorf("Content-Type = %q", got)
	}
	if st.head.Get("Cache-Control") != "no-store" || st.head.Get("X-Accel-Buffering") != "no" {
		t.Errorf("headers for a proxy: %v", st.head)
	}

	ev := st.next()
	if ev.Event != "start" || ev.Query != "Film 2020" || len(ev.Candidates) != 0 || len(ev.Indexers) != 3 {
		t.Fatalf("start = %+v", ev)
	}
	for i, name := range []string{"slow", "fast", "broken"} {
		if ev.Indexers[i].Name != name || ev.Indexers[i].State != "searching" {
			t.Errorf("indexer %d = %+v", i, ev.Indexers[i])
		}
	}

	// The fast two, before the slow one answers (the gate is still shut).
	got := map[string]releaseIndexer{}
	var last releasesEvent
	for range 2 {
		last = st.next()
		if last.Event != "indexer" || last.Indexer == nil {
			t.Fatalf("event = %+v", last)
		}
		got[last.Indexer.Name] = *last.Indexer
	}
	if f := got["fast"]; f.State != "answered" || f.Count != 1 {
		t.Errorf("fast = %+v", f)
	}
	if b := got["broken"]; b.State != "failed" || b.Until.IsZero() || !strings.Contains(b.Error, "500") || strings.HasPrefix(b.Error, "broken:") {
		t.Errorf("broken = %+v", b)
	}
	if len(last.Candidates) != 1 || last.Candidates[0].Indexer != "fast" {
		t.Errorf("candidates so far = %+v", last.Candidates)
	}
	// A failure here is recorded, as the background search records it.
	if _, down := s.run.IndexerHealth().Down("broken"); !down {
		t.Error("a failure on the releases page is not in the health")
	}
	if _, down := s.run.IndexerHealth().Down("fast"); down {
		t.Error("the fast indexer is down")
	}

	close(gate)
	ev = st.next()
	if ev.Event != "indexer" || ev.Indexer.Name != "slow" || ev.Indexer.State != "answered" || len(ev.Candidates) != 2 {
		t.Fatalf("slow = %+v", ev)
	}
	// In the indexers' order, not the order they answered in: slow is first
	// in the settings, though it answered last.
	if ev.Candidates[0].Indexer != "slow" || ev.Candidates[1].Indexer != "fast" {
		t.Errorf("candidates = %+v", ev.Candidates)
	}
	if end := st.next(); end.Event != "end" || len(end.Candidates) != 2 {
		t.Errorf("end = %+v", end)
	}
}

// An indexer that failed lately is skipped, and says why and until when,
// unless it is asked anyway; when it then answers, it is no longer down.
func TestReleasesSkipsDownIndexersUnlessAskedAnyway(t *testing.T) {
	ok := newFakeTorznab(t, "OK", nil, false)
	lime := newFakeTorznab(t, "LIME", nil, false)
	s, h := releasesServer(t, config.Indexer{Name: "ok", URL: ok.URL}, config.Indexer{Name: "lime", URL: lime.URL})
	until := s.run.IndexerHealth().Fail("lime", errors.New("lime: no answer within 20s"))

	st := openReleases(t, h, "")
	start := st.next()
	if l := start.Indexers[1]; l.State != "skipped" || l.Error != "no answer within 20s" || !l.Until.Equal(until) {
		t.Errorf("lime = %+v, want skipped until %v", l, until)
	}
	if start.Indexers[0].State != "searching" {
		t.Errorf("ok = %+v", start.Indexers[0])
	}
	if ev := st.next(); ev.Indexer.Name != "ok" || len(ev.Candidates) != 1 {
		t.Errorf("event = %+v", ev)
	}
	if end := st.next(); end.Event != "end" {
		t.Errorf("end = %+v", end)
	}
	if n := lime.timesAsked(); n != 0 {
		t.Errorf("a skipped indexer was asked %d times", n)
	}

	st = openReleases(t, h, "anyway=lime")
	start = st.next()
	if start.Indexers[1].State != "searching" {
		t.Errorf("lime = %+v, want it asked", start.Indexers[1])
	}
	for range 2 {
		st.next()
	}
	if end := st.next(); end.Event != "end" || len(end.Candidates) != 2 {
		t.Errorf("end = %+v", end)
	}
	if lime.timesAsked() == 0 {
		t.Error("asked anyway, but not asked")
	}
	if _, down := s.run.IndexerHealth().Down("lime"); down {
		t.Error("it answered, but is still down")
	}
}

func TestReleasesWithNoIndexers(t *testing.T) {
	_, h := releasesServer(t)
	st := openReleases(t, h, "")
	if ev := st.next(); ev.Event != "start" || len(ev.Indexers) != 0 {
		t.Errorf("start = %+v", ev)
	}
	if ev := st.next(); ev.Event != "end" {
		t.Errorf("end = %+v", ev)
	}
}

// Members may not search by hand.
func TestReleasesAreForAdmins(t *testing.T) {
	_, _, _, bob, _ := membersServer(t)
	if w := web(bob, "GET", "/api/releases?media=1", ""); w.Code != http.StatusForbidden {
		t.Errorf("a member got %d", w.Code)
	}
}

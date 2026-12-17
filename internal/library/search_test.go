package library

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"unified/internal/config"
	"unified/internal/release"
)

// An indexer that can be searched by id is, and by title only when that
// finds nothing; one that can't is searched by title.
func TestSearchByIDThenTitle(t *testing.T) {
	// The indexers are asked at the same time, so in no set order.
	var (
		mu    sync.Mutex
		asked []string
	)
	item := func(title string) string {
		return `<item><title>` + title + `</title><link>magnet:?xt=urn:btih:` + strings.Repeat("a", 40) + `</link></item>`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("t") == "caps" && strings.HasPrefix(r.URL.Path, "/ids"):
			w.Write([]byte(`<caps><searching><tv-search available="yes" supportedParams="q,season,ep,tvdbid"/></searching></caps>`))
			return
		case q.Get("t") == "caps":
			w.Write([]byte(`<caps><searching><search available="yes" supportedParams="q"/></searching></caps>`))
			return
		}
		mu.Lock()
		asked = append(asked, r.URL.Path+" "+q.Get("t")+" "+q.Get("q")+q.Get("tvdbid"))
		mu.Unlock()
		body := ""
		if q.Get("tvdbid") == "100" || q.Get("q") != "" {
			body = item("Show.S01E02.1080p.WEB-DL-GRP")
		}
		w.Write([]byte(`<rss><channel>` + body + `</channel></rss>`))
	}))
	defer srv.Close()
	cfg := &config.Config{Settings: config.Settings{Indexers: []config.Indexer{
		{Name: "ids", URL: srv.URL + "/ids"},
		{Name: "text", URL: srv.URL + "/text"},
	}}}

	w := releaseWant(100)
	rels, answered := Search(context.Background(), cfg, w, t.Errorf, nil)
	slices.Sort(asked)
	want := []string{"/ids tvsearch 100", "/text search Show S01E02"}
	if !answered || len(rels) != 2 || strings.Join(asked, "|") != strings.Join(want, "|") {
		t.Errorf("asked %q, found %d", asked, len(rels))
	}

	// Nothing by id: by title.
	asked = nil
	cfg.Indexers = cfg.Indexers[:1]
	rels, _ = Search(context.Background(), cfg, releaseWant(999), t.Errorf, nil)
	want = []string{"/ids tvsearch 999", "/ids search Show S01E02"}
	if len(rels) != 1 || strings.Join(asked, "|") != strings.Join(want, "|") {
		t.Errorf("asked %q, found %d", asked, len(rels))
	}
}

func releaseWant(tvdb int) release.Want {
	return release.Want{Title: "Show", Show: true, Season: 1, Episode: 2, Count: 1, TVDBID: tvdb}
}

// When neither the id nor the season and episode find anything, the
// absolute number is searched for, as fansubs of anime are named.
func TestSearchByAbsoluteNumber(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("t") == "caps" {
			w.Write([]byte(`<caps/>`))
			return
		}
		asked = append(asked, q.Get("q"))
		body := ""
		if q.Get("q") == "Show 28" {
			body = `<item><title>[SubsPlease] Show - 28 (1080p)</title><link>magnet:?xt=urn:btih:` + strings.Repeat("a", 40) + `</link></item>`
		}
		w.Write([]byte(`<rss><channel>` + body + `</channel></rss>`))
	}))
	defer srv.Close()
	cfg := &config.Config{Settings: config.Settings{Indexers: []config.Indexer{{Name: "nyaa", URL: srv.URL}}}}
	w := releaseWant(0)
	w.Absolute = 28
	rels, _ := Search(context.Background(), cfg, w, t.Errorf, nil)
	if len(rels) != 1 || strings.Join(asked, "|") != "Show S01E02|Show 28" {
		t.Errorf("asked %q, found %d", asked, len(rels))
	}
}

package torznab

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"unified/internal/config"
)

func TestTimeoutPerIndexer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond) // as FlareSolverr solving a challenge
		w.Write([]byte(`<rss><channel><item><title>Film.2020.1080p.WEB-DL-GRP</title><link>magnet:?xt=urn:btih:` + strings.Repeat("a", 40) + `</link></item></channel></rss>`))
	}))
	defer srv.Close()

	slow := config.Indexer{Name: "slow", URL: srv.URL, TimeoutSeconds: 1}
	if _, err := Search(context.Background(), slow, "film", Movies); err == nil || !strings.Contains(err.Error(), "no answer within 1s") {
		t.Errorf("past its timeout: %v", err)
	}
	patient := config.Indexer{Name: "patient", URL: srv.URL, TimeoutSeconds: 5}
	if rels, err := Search(context.Background(), patient, "film", Movies); err != nil || len(rels) != 1 {
		t.Errorf("within its timeout: %v %v", rels, err)
	}
	if (config.Indexer{}).Timeout() != config.DefaultIndexerTimeout {
		t.Error("no timeout set is not the default")
	}
}

const capsXML = `<?xml version="1.0"?><caps><searching>
	<search available="yes" supportedParams="q"/>
	<tv-search available="yes" supportedParams="q,season,ep,imdbid,tvdbid"/>
	<movie-search available="yes" supportedParams="q,imdbid,tmdbid"/>
</searching></caps>`

// fakeIndexer answers caps with capsXML and every search with no releases,
// and sends the searches' queries on got.
func fakeIndexer(t *testing.T, caps string) (config.Indexer, chan map[string]string) {
	got := make(chan map[string]string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			w.Write([]byte(caps))
			return
		}
		q := map[string]string{}
		for k := range r.URL.Query() {
			q[k] = r.URL.Query().Get(k)
		}
		got <- q
		w.Write([]byte(`<rss><channel></channel></rss>`))
	}))
	t.Cleanup(srv.Close)
	return config.Indexer{Name: "fake", URL: srv.URL}, got
}

func TestSearchByID(t *testing.T) {
	ix, got := fakeIndexer(t, capsXML)
	ctx := context.Background()

	// TheTVDB's id first, and the season and episode.
	if _, ok, err := SearchByID(ctx, ix, IDs{TMDB: 1, TVDB: 2, IMDB: "tt0000003", Season: 4, Episode: 5}, TV); !ok || err != nil {
		t.Fatalf("tv: %v %v", ok, err)
	}
	q := <-got
	if q["t"] != "tvsearch" || q["tvdbid"] != "2" || q["season"] != "4" || q["ep"] != "5" || q["imdbid"] != "" || q["cat"] != "5000" {
		t.Errorf("tv search %v", q)
	}
	// A season pack: no episode.
	SearchByID(ctx, ix, IDs{TVDB: 2, Season: 4}, TV)
	if q := <-got; q["ep"] != "" || q["season"] != "4" {
		t.Errorf("season search %v", q)
	}
	// Without a TheTVDB id, IMDb's, as a number.
	SearchByID(ctx, ix, IDs{TMDB: 1, IMDB: "tt0000003", Season: 1, Episode: 1}, TV)
	if q := <-got; q["imdbid"] != "0000003" || q["tvdbid"] != "" {
		t.Errorf("tv search by imdb %v", q)
	}
	// TMDB's id, which this indexer can't search shows by: not by id.
	if _, ok, err := SearchByID(ctx, ix, IDs{TMDB: 1, Season: 1, Episode: 1}, TV); ok || err != nil {
		t.Errorf("tv by tmdb id: %v %v", ok, err)
	}
	// Movies.
	SearchByID(ctx, ix, IDs{TMDB: 1, IMDB: "tt0000003"}, Movies)
	if q := <-got; q["t"] != "movie" || q["imdbid"] != "0000003" || q["cat"] != "2000" {
		t.Errorf("movie search %v", q)
	}
	SearchByID(ctx, ix, IDs{TMDB: 7}, Movies)
	if q := <-got; q["tmdbid"] != "7" {
		t.Errorf("movie search by tmdb %v", q)
	}
	select {
	case q := <-got:
		t.Errorf("unexpected search %v", q)
	default:
	}
}

// An indexer without ID searches, or that doesn't list what it can do, is
// searched by text.
func TestSearchByIDWithout(t *testing.T) {
	for _, caps := range []string{
		`<caps><searching><search available="yes" supportedParams="q"/><tv-search available="no" supportedParams="q,season,ep,tvdbid"/></searching></caps>`,
		`<html>Prowlarr</html>`,
	} {
		ix, _ := fakeIndexer(t, caps)
		if _, ok, err := SearchByID(context.Background(), ix, IDs{TVDB: 2, IMDB: "tt1", Season: 1}, TV); ok || err != nil {
			t.Errorf("%s: by id %v, %v", caps, ok, err)
		}
	}
	if err := Test(context.Background(), config.Indexer{Name: "x", URL: "http://127.0.0.1:1"}); err == nil {
		t.Error("an indexer that does not answer passed the test")
	}
}

func TestParseCleansTitles(t *testing.T) {
	body := `<rss><channel>
	<item><title>Show.S01E01.1080p Subs KINGDOM&amp;nbsp;</title><link>magnet:?a</link></item>
	<item><title>  Film   2020 &amp;amp; More&#160;1080p  </title><link>magnet:?b</link></item>
	<item><title>&amp;nbsp;</title><link>magnet:?c</link></item>
	</channel></rss>`
	rels, err := parse(config.Indexer{Name: "ix"}, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Show.S01E01.1080p Subs KINGDOM", "Film 2020 & More 1080p"}
	if len(rels) != len(want) {
		t.Fatalf("got %d releases, want %d (a title of only white space is left out): %v", len(rels), len(want), rels)
	}
	for i, w := range want {
		if rels[i].Title != w {
			t.Errorf("title %d: got %q, want %q", i, rels[i].Title, w)
		}
	}
}

// An indexer that can't be reached gives an error without its API key.
func TestSearchKeepsTheKeyOutOfErrors(t *testing.T) {
	ix := config.Indexer{Name: "Prowlarr", URL: "http://127.0.0.1:1/4/api", APIKey: "70efc2e808c1"}
	_, err := Search(context.Background(), ix, "dune", 2000)
	if err == nil {
		t.Fatal("expected an error")
	}
	if msg := err.Error(); strings.Contains(msg, "70efc2e808c1") || !strings.Contains(msg, "apikey=REDACTED") {
		t.Errorf("error = %q", msg)
	}
}

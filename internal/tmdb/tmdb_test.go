package tmdb

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fake serves bodies by path, and keeps what the last request asked.
type fake struct {
	srv    *httptest.Server
	pages  map[string]string
	status map[string]int
	last   *http.Request
	lastQ  url.Values
}

func newFake(t *testing.T, pages map[string]string) (*fake, *Client) {
	f := &fake{pages: pages, status: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.last, f.lastQ = r, r.URL.Query()
		if code := f.status[r.URL.Path]; code != 0 {
			http.Error(w, "no", code)
			return
		}
		body, ok := f.pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(f.srv.Close)
	c := New("key")
	c.Base = f.srv.URL
	return f, c
}

func TestNewUsesBaseURL(t *testing.T) {
	old := BaseURL
	defer func() { BaseURL = old }()
	BaseURL = "http://example.test/3"
	if c := New("k"); c.Base != BaseURL || c.HTTP.Timeout != 20*time.Second {
		t.Errorf("client %+v, timeout %v", c, c.HTTP.Timeout)
	}
}

func TestAuth(t *testing.T) {
	f, c := newFake(t, map[string]string{"/movie/1": `{"id":1}`})

	// A v3 key goes in the query.
	if _, err := c.Details("movie", 1); err != nil {
		t.Fatal(err)
	}
	if f.lastQ.Get("api_key") != "key" || f.last.Header.Get("Authorization") != "" {
		t.Errorf("v3: query %v, header %q", f.lastQ, f.last.Header.Get("Authorization"))
	}

	// A v4 token, which is long, goes in a header and stays out of the URL.
	token := strings.Repeat("a", 41)
	c.Key = token
	if _, err := c.Details("movie", 1); err != nil {
		t.Fatal(err)
	}
	if f.last.Header.Get("Authorization") != "Bearer "+token || f.lastQ.Has("api_key") {
		t.Errorf("v4: query %v, header %q", f.lastQ, f.last.Header.Get("Authorization"))
	}

	// Without a key nothing is sent.
	f.last = nil
	c.Key = ""
	if _, err := c.Details("movie", 1); err == nil || f.last != nil {
		t.Errorf("no key: err %v, sent %v", err, f.last != nil)
	}
}

func TestErrors(t *testing.T) {
	f, c := newFake(t, map[string]string{"/movie/1": `{"id":1}`, "/movie/2": `not json`, "/movie/3": `{"id":3}`})
	if _, err := c.Details("movie", 9); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if _, err := c.Details("movie", 2); err == nil {
		t.Error("a body that is not JSON was accepted")
	}
	for _, code := range []int{http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusInternalServerError} {
		f.status["/movie/3"] = code
		_, err := c.Details("movie", 3)
		if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "/movie/3") {
			t.Errorf("status %d: %v", code, err)
		}
	}
	// A server that is down is an error, not a panic.
	f.srv.Close()
	if _, err := c.Details("movie", 1); err == nil {
		t.Error("closed server: no error")
	}
}

// Errors reach users, in the web UI and to Seerr's apps, and logs; the key,
// which a v3 client sends in the URL, must not be in them.
func TestErrorsKeepKeySecret(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := New("secretkey")
	c.Base = srv.URL
	srv.Close()
	_, err := c.Search("movie", "x")
	if err == nil {
		t.Fatal("closed server: no error")
	}
	if strings.Contains(err.Error(), "secretkey") {
		t.Errorf("error shows the key: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	c := New("key")
	c.Base = srv.URL
	c.HTTP.Timeout = 50 * time.Millisecond
	if _, err := c.Search("movie", "x"); err == nil {
		t.Error("a server that never answers gave no error")
	}
}

func TestSearchAndDetails(t *testing.T) {
	f, c := newFake(t, map[string]string{
		"/search/movie": `{"results":[{"id":603,"title":"The Matrix","release_date":"1999-03-31","poster_path":"/m.jpg","overview":"o"},{"id":1,"title":"No date","release_date":""}]}`,
		"/search/tv":    `{"results":[{"id":100,"name":"Show","first_air_date":"2020-01-01"}]}`,
		"/movie/603":    `{"id":603,"title":"The Matrix","release_date":"1999-03-31","runtime":136}`,
		"/tv/100":       `{"id":100,"name":"Show","first_air_date":"2020-01-01","episode_run_time":[40,50,0]}`,
	})
	got, err := c.Search("movie", "the matrix & co")
	if err != nil || len(got) != 2 || got[0] != (Result{603, "The Matrix", 1999, "/m.jpg", "o"}) || got[1].Year != 0 {
		t.Errorf("Search movie = %+v, %v", got, err)
	}
	if f.lastQ.Get("query") != "the matrix & co" {
		t.Errorf("query %q", f.lastQ.Get("query"))
	}
	got, err = c.Search("show", "show")
	if err != nil || len(got) != 1 || got[0].Title != "Show" || got[0].Year != 2020 {
		t.Errorf("Search show = %+v, %v", got, err)
	}
	d, err := c.Details("show", 100)
	if err != nil || d.Title != "Show" || d.Year != 2020 {
		t.Errorf("Details = %+v, %v", d, err)
	}
	tt, err := c.Title("movie", 603)
	if err != nil || tt.Runtime != 136 || tt.RuntimeMinutes() != 136 {
		t.Errorf("Title = %+v, %v", tt, err)
	}
	// A show's runtime is the average of its listed lengths, zeros apart.
	tt, err = c.Title("show", 100)
	if err != nil || tt.RuntimeMinutes() != 45 {
		t.Errorf("show runtime = %d, %v", tt.RuntimeMinutes(), err)
	}
	if (Title{}).RuntimeMinutes() != 0 {
		t.Error("runtime of nothing is not 0")
	}
}

func TestSearchAll(t *testing.T) {
	f, c := newFake(t, map[string]string{
		"/search/multi": `{"total_pages":3,"total_results":41,"results":[{"id":603,"media_type":"movie","title":"The Matrix"},{"id":6384,"media_type":"person","name":"Keanu Reeves","profile_path":"/k.jpg"}]}`,
	})
	got, pages, total, err := c.SearchAll("keanu", 0)
	if err != nil || pages != 3 || total != 41 || len(got) != 2 || got[1].MediaType != "person" || got[1].ProfilePath != "/k.jpg" {
		t.Errorf("SearchAll = %+v, %d, %d, %v", got, pages, total, err)
	}
	if f.lastQ.Get("page") != "1" || f.lastQ.Get("query") != "keanu" {
		t.Errorf("query %v: page 0 should ask for page 1", f.lastQ)
	}
}

func TestBrowse(t *testing.T) {
	f, c := newFake(t, map[string]string{
		"/trending/tv/week": `{"total_pages":5,"results":[{"id":1,"name":"A"}]}`,
		"/movie/popular":    `{"total_pages":2,"results":[{"id":2,"title":"B"}]}`,
		"/movie/top_rated":  `{"results":[]}`,
		"/movie/upcoming":   `{"results":[]}`,
		"/tv/on_the_air":    `{"results":[]}`,
	})
	for _, k := range []struct{ kind, list, path string }{
		{"show", Trending, "/trending/tv/week"},
		{"movie", Popular, "/movie/popular"},
		{"movie", TopRated, "/movie/top_rated"},
		{"movie", Upcoming, "/movie/upcoming"},
		{"show", Upcoming, "/tv/on_the_air"},
	} {
		if _, _, err := c.Browse(k.kind, k.list, 3); err != nil || f.last.URL.Path != k.path || f.lastQ.Get("page") != "3" {
			t.Errorf("Browse(%s, %s): path %s, page %q, %v", k.kind, k.list, f.last.URL.Path, f.lastQ.Get("page"), err)
		}
	}
	got, pages, err := c.Browse("show", Trending, -4)
	if err != nil || pages != 5 || len(got) != 1 || got[0].Title != "A" || f.lastQ.Get("page") != "1" {
		t.Errorf("Browse = %+v, %d, %v, page %q", got, pages, err, f.lastQ.Get("page"))
	}
	if _, _, err := c.Browse("movie", "best", 1); err == nil {
		t.Error("an unknown list was accepted")
	}
}

func TestListPages(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath()+"?page="+r.URL.Query().Get("page"))
		if r.URL.Query().Get("page") == "1" {
			w.Write([]byte(`{"name":"Faves","total_pages":2,"items":[{"media_type":"movie","id":1,"title":"M","release_date":"2001-01-01"}]}`))
			return
		}
		w.Write([]byte(`{"name":"Faves","total_pages":2,"items":[{"media_type":"tv","id":2,"name":"S"},{"media_type":"person","id":3}]}`))
	}))
	defer srv.Close()
	c := New("key")
	c.Base = srv.URL
	name, entries, err := c.List("a b")
	if err != nil || name != "Faves" || len(entries) != 2 {
		t.Fatalf("List = %q, %+v, %v", name, entries, err)
	}
	if entries[0].Kind != "movie" || entries[0].Year != 2001 || entries[1].Kind != "show" || entries[1].Title != "S" {
		t.Errorf("entries %+v", entries)
	}
	if got := strings.Join(asked, " "); got != "/list/a%20b?page=1 /list/a%20b?page=2" {
		t.Errorf("asked %s", got)
	}
}

func TestListStopsPaging(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Write([]byte(`{"name":"x","total_pages":100000,"items":[]}`))
	}))
	defer srv.Close()
	c := New("key")
	c.Base = srv.URL
	if _, _, err := c.List("1"); err != nil || n != 100 {
		t.Errorf("asked %d times, %v; want 100", n, err)
	}
}

func TestExternalIDs(t *testing.T) {
	f, c := newFake(t, map[string]string{
		"/tv/100/external_ids":    `{"tvdb_id":424536,"imdb_id":"tt1"}`,
		"/movie/603/external_ids": `{"tvdb_id":77,"imdb_id":"tt0133093"}`,
		"/tv/5/external_ids":      `{"tvdb_id":null,"imdb_id":null}`,
	})
	if ids, err := c.ExternalIDs("show", 100); err != nil || ids != (IDs{424536, "tt1"}) {
		t.Errorf("show ids = %+v, %v", ids, err)
	}
	// Movies have no TheTVDB id, whatever TMDB says.
	if ids, err := c.ExternalIDs("movie", 603); err != nil || ids != (IDs{0, "tt0133093"}) {
		t.Errorf("movie ids = %+v, %v", ids, err)
	}
	if ids, err := c.ExternalIDs("show", 5); err != nil || ids != (IDs{}) {
		t.Errorf("unknown ids = %+v, %v", ids, err)
	}
	if id, err := c.TVDBID(100); err != nil || id != 424536 {
		t.Errorf("TVDBID = %d, %v", id, err)
	}
	if id, err := c.IMDBID("movie", 603); err != nil || id != "tt0133093" {
		t.Errorf("IMDBID = %q, %v", id, err)
	}
	if f.last.URL.Path != "/movie/603/external_ids" {
		t.Errorf("path %s", f.last.URL.Path)
	}
	if _, err := c.ExternalIDs("show", 9); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown show: %v", err)
	}
}

func TestEpisodes(t *testing.T) {
	f, c := newFake(t, map[string]string{
		"/tv/100":          `{"seasons":[{"season_number":0},{"season_number":1},{"season_number":2}]}`,
		"/tv/100/season/0": `{"episodes":[{"episode_number":1,"name":"Special"}]}`,
		"/tv/100/season/1": `{"episodes":[{"episode_number":1,"name":"Pilot","air_date":"2020-01-01","runtime":44},{"episode_number":2,"name":"Two","air_date":"2020-01-08"}]}`,
		"/tv/100/season/2": `{"episodes":[{"episode_number":1,"name":"Back","air_date":"","runtime":90}]}`,
	})
	got, err := c.Episodes(100)
	want := []Episode{
		{1, 1, "Pilot", "2020-01-01", 44},
		{1, 2, "Two", "2020-01-08", 0},
		{2, 1, "Back", "", 90},
	}
	if err != nil || len(got) != len(want) {
		t.Fatalf("Episodes = %+v, %v", got, err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("episode %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if f.lastQ.Get("api_key") != "key" {
		t.Error("season request has no key")
	}
	// A season that fails fails the lot.
	f.status["/tv/100/season/2"] = 500
	if got, err := c.Episodes(100); err == nil || got != nil {
		t.Errorf("failing season: %+v, %v", got, err)
	}
	if _, err := c.Episodes(404); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown show: %v", err)
	}
}

func TestSeason(t *testing.T) {
	_, c := newFake(t, map[string]string{
		"/tv/100/season/2": `{"id":9,"season_number":2,"name":"Season 2","episodes":[{"id":1,"season_number":2,"episode_number":1,"name":"E","still_path":"/e.jpg","vote_average":7.5}]}`,
	})
	s, err := c.Season(100, 2)
	if err != nil || s.Number != 2 || s.Name != "Season 2" || len(s.Episodes) != 1 || s.Episodes[0].StillPath != "/e.jpg" || s.Episodes[0].VoteAverage != 7.5 {
		t.Errorf("Season = %+v, %v", s, err)
	}
}

func TestSeasonsGroup(t *testing.T) {
	group := `{"groups":[{"name":"Season 1","order":1,"episodes":[{"season_number":1,"episode_number":1}]}]}`
	for name, c := range map[string]struct {
		list string
		pick string // the group asked for, "" for none
	}{
		"none":             {`{"results":[]}`, ""},
		"other kinds only": {`{"results":[{"id":"a","name":"Arcs","type":5}]}`, ""},
		"production":       {`{"results":[{"id":"a","name":"Arcs","type":5},{"id":"p","name":"Whatever","type":6}]}`, "p"},
		"named":            {`{"results":[{"id":"n","name":" seasons ","type":1}]}`, "n"},
		"both in one":      {`{"results":[{"id":"p","name":"Prod","type":6},{"id":"b","name":"Seasons","type":6},{"id":"z","name":"x","type":6}]}`, "b"},
		"named is later":   {`{"results":[{"id":"p","name":"Prod","type":6},{"id":"n","name":"Seasons","type":2}]}`, "p"},
	} {
		f, cl := newFake(t, map[string]string{"/tv/1/episode_groups": c.list, "/tv/episode_group/" + c.pick: group})
		got, err := cl.SeasonsGroup(1)
		switch {
		case err != nil:
			t.Errorf("%s: %v", name, err)
		case c.pick == "" && got != nil:
			t.Errorf("%s: got %+v, want nil", name, got)
		case c.pick != "" && (len(got) != 1 || got[0].Name != "Season 1" || len(got[0].Episodes) != 1 || f.last.URL.Path != "/tv/episode_group/"+c.pick):
			t.Errorf("%s: got %+v from %s", name, got, f.last.URL.Path)
		}
	}
	// An episode group TMDB lists but then does not have.
	_, cl := newFake(t, map[string]string{"/tv/1/episode_groups": `{"results":[{"id":"gone","name":"Seasons","type":6}]}`})
	if _, err := cl.SeasonsGroup(1); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing group: %v", err)
	}
}

func TestImageURLAndYear(t *testing.T) {
	if ImageURL("", "w342") != "" || ImageURL("/a.jpg", "w342") != "https://image.tmdb.org/t/p/w342/a.jpg" {
		t.Error("ImageURL")
	}
	for in, want := range map[string]int{"": 0, "19": 0, "1999-03-31": 1999, "abcd": 0} {
		if got := year(in); got != want {
			t.Errorf("year(%q) = %d, want %d", in, got, want)
		}
	}
}

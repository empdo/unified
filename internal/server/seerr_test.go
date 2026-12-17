package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/tmdb"
)

// fakeJF is a Jellyfin server that accepts alice (an admin) by password,
// and bob by an approved Quick Connect code. Carol, hidden from its login
// screen, has no password, as those its SSO plugin signs in. Its API key
// is "jfkey". Tests change what it says of them, or take it down.
type fakeJF struct {
	*httptest.Server

	mu      sync.Mutex
	users   map[string]*fakeJFUser // by name
	down    bool
	lookups int // of users after they signed in
	signIns int
}

type fakeJFUser struct {
	id                       string
	admin, disabled, deleted bool
	token                    string // of the session unified's sign-in opened, or ""
}

func fakeJellyfin(t *testing.T) *fakeJF {
	f := &fakeJF{users: map[string]*fakeJFUser{
		"alice": {id: "aaaa1111", admin: true},
		"bob":   {id: "bbbb2222"},
		"carol": {id: "cccc3333"},
	}}
	dto := func(name string, u *fakeJFUser) map[string]any {
		return map[string]any{"Id": u.id, "Name": name, "Policy": map[string]any{"IsAdministrator": u.admin, "IsDisabled": u.disabled}}
	}
	// signIn opens a session for a user, ending the one before as Jellyfin
	// does for sign-ins from the same device.
	signIn := func(w http.ResponseWriter, name string) {
		u := f.users[name]
		if u.deleted || u.disabled {
			http.Error(w, "", 401)
			return
		}
		f.signIns++
		u.token = "tok-" + name + "-" + strconv.Itoa(f.signIns)
		json.NewEncoder(w).Encode(map[string]any{"User": dto(name, u), "AccessToken": u.token})
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "MediaBrowser ") {
			http.Error(w, "no client header", 400)
			return
		}
		token := ""
		if _, t, ok := strings.Cut(auth, `Token="`); ok {
			token, _, _ = strings.Cut(t, `"`)
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			if strings.HasPrefix(r.URL.Path, "/Users/") {
				f.lookups++
			}
			http.Error(w, "", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/Users/AuthenticateByName":
			if body["Username"] != "alice" || body["Pw"] != "pw" {
				http.Error(w, "", 401)
				return
			}
			signIn(w, "alice")
		case "/QuickConnect/Initiate":
			json.NewEncoder(w).Encode(map[string]string{"Code": "123456", "Secret": "s3cret"})
		case "/QuickConnect/Connect":
			// Bob approved the code s3cret; "gone" ran out; others wait.
			secret := r.URL.Query().Get("Secret")
			if secret == "gone" {
				http.Error(w, "", 404)
				return
			}
			json.NewEncoder(w).Encode(map[string]bool{"Authenticated": secret == "s3cret"})
		case "/Users/AuthenticateWithQuickConnect":
			if body["Secret"] != "s3cret" {
				http.Error(w, "", 401)
				return
			}
			signIn(w, "bob")
		case "/Sessions/Logout":
			for _, u := range f.users {
				if token != "" && u.token == token {
					u.token = ""
				}
			}
			w.WriteHeader(204)
		case "/Users/Public":
			// Bob has no picture; carol is hidden from the login screen.
			json.NewEncoder(w).Encode([]map[string]string{
				{"Id": "aaaa1111", "Name": "alice", "PrimaryImageTag": "t1"},
				{"Id": "bbbb2222", "Name": "bob"},
			})
		case "/Users/aaaa1111/Images/Primary", "/Users/cccc3333/Images/Primary":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("\x89PNG picture"))
		case "/System/Info":
			if token != "jfkey" {
				http.Error(w, "", 401)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"ServerName": "fake", "Version": "10.10.0"})
		case "/Users":
			if token != "jfkey" {
				http.Error(w, "", 401)
				return
			}
			list := []map[string]any{}
			for name, u := range f.users {
				if !u.deleted {
					list = append(list, dto(name, u))
				}
			}
			json.NewEncoder(w).Encode(list)
		case "/Users/Me":
			f.lookups++
			for name, u := range f.users {
				if token == "" || u.token != token {
					continue
				}
				switch {
				case u.deleted:
					http.Error(w, "", 401)
				case u.disabled:
					http.Error(w, "", 403)
				default:
					json.NewEncoder(w).Encode(dto(name, u))
				}
				return
			}
			http.Error(w, "", 401)
		default:
			id, ok := strings.CutPrefix(r.URL.Path, "/Users/")
			if !ok {
				http.NotFound(w, r)
				return
			}
			f.lookups++
			if token != "jfkey" {
				http.Error(w, "", 401)
				return
			}
			for name, u := range f.users {
				if u.id == id && !u.deleted {
					json.NewEncoder(w).Encode(dto(name, u))
					return
				}
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// set changes what Jellyfin says of a user.
func (f *fakeJF) set(name string, change func(u *fakeJFUser)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.users[name])
}

func (f *fakeJF) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

// lookedUp is how many times users were looked up after signing in.
func (f *fakeJF) lookedUp() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lookups
}

// fakeTMDB knows one movie (603) and one show (100) with two seasons of two
// episodes, the second still to air.
func fakeTMDB(t *testing.T) {
	later := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	pages := map[string]any{
		"/movie/603": map[string]any{"id": 603, "title": "The Matrix", "release_date": "1999-03-31", "poster_path": "/m.jpg", "runtime": 136},
		"/tv/100": map[string]any{
			"id": 100, "name": "Show", "first_air_date": "2020-01-01",
			"seasons": []any{
				map[string]any{"season_number": 0, "name": "Specials", "episode_count": 1},
				map[string]any{"season_number": 1, "name": "Season 1", "episode_count": 2, "air_date": "2020-01-01"},
				map[string]any{"season_number": 2, "name": "Season 2", "episode_count": 2, "air_date": "2021-01-01"},
			},
			"next_episode_to_air": map[string]any{"season_number": 2, "episode_number": 2, "air_date": later},
		},
		"/tv/100/season/1": map[string]any{"season_number": 1, "episodes": []any{
			map[string]any{"season_number": 1, "episode_number": 1, "air_date": "2020-01-01", "still_path": "/e1.jpg"},
			map[string]any{"season_number": 1, "episode_number": 2, "air_date": "2020-01-08"},
		}},
		"/tv/100/season/2": map[string]any{"season_number": 2, "episodes": []any{
			map[string]any{"season_number": 2, "episode_number": 1, "air_date": "2021-01-01"},
			map[string]any{"season_number": 2, "episode_number": 2, "air_date": later},
		}},
		"/tv/100/external_ids":   map[string]any{"tvdb_id": 0},
		"/tv/100/episode_groups": map[string]any{"results": []any{}},
		// Show 200 is one TMDB season of five episodes, which an episode
		// group splits into two seasons; the fifth is newer than the group.
		"/tv/200": map[string]any{
			"id": 200, "name": "Long Anime", "first_air_date": "2023-09-29",
			"seasons": []any{
				map[string]any{"season_number": 1, "name": "Season 1", "episode_count": 5, "air_date": "2023-09-29", "poster_path": "/s1.jpg"},
			},
			"last_episode_to_air": map[string]any{"season_number": 1, "episode_number": 4, "air_date": "2026-01-23"},
		},
		"/tv/200/season/1": map[string]any{"season_number": 1, "poster_path": "/s1.jpg", "episodes": []any{
			map[string]any{"season_number": 1, "episode_number": 1, "air_date": "2023-09-29"},
			map[string]any{"season_number": 1, "episode_number": 2, "air_date": "2023-10-06"},
			map[string]any{"season_number": 1, "episode_number": 3, "air_date": "2026-01-16"},
			map[string]any{"season_number": 1, "episode_number": 4, "air_date": "2026-01-23"},
			map[string]any{"season_number": 1, "episode_number": 5, "air_date": later},
		}},
		"/tv/200/external_ids": map[string]any{"tvdb_id": 0},
		"/tv/200/episode_groups": map[string]any{"results": []any{
			map[string]any{"id": "arcs", "name": "Story Arcs", "type": 5},
			map[string]any{"id": "seasons", "name": "Seasons", "type": 6},
		}},
		"/tv/episode_group/seasons": map[string]any{"groups": []any{
			map[string]any{"name": "Season 2", "order": 2, "episodes": []any{
				map[string]any{"season_number": 1, "episode_number": 3, "air_date": "2026-01-16"},
				map[string]any{"season_number": 1, "episode_number": 4, "air_date": "2026-01-23"},
			}},
			map[string]any{"name": "Season 1", "order": 1, "episodes": []any{
				map[string]any{"season_number": 1, "episode_number": 1, "air_date": "2023-09-29"},
				map[string]any{"season_number": 1, "episode_number": 2, "air_date": "2023-10-06"},
			}},
		}},
		"/search/multi": map[string]any{"page": 1, "total_pages": 1, "total_results": 3, "results": []any{
			map[string]any{"id": 603, "media_type": "movie", "title": "The Matrix", "release_date": "1999-03-31"},
			map[string]any{"id": 100, "media_type": "tv", "name": "Show", "first_air_date": "2020-01-01"},
			map[string]any{"id": 6384, "media_type": "person", "name": "Keanu Reeves"},
		}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(page)
	}))
	t.Cleanup(srv.Close)
	old := tmdb.BaseURL
	tmdb.BaseURL = srv.URL
	t.Cleanup(func() { tmdb.BaseURL = old })
}

// newSeerrServer is a test server with requests on, whose runner handles
// removals as the real loop does.
func newSeerrServer(t *testing.T) (*server, http.Handler) {
	s, h, _ := newSeerrServerJF(t, "")
	return s, h
}

// newSeerrServerJF is newSeerrServer with its Jellyfin, and a
// jellyfin_api_key.
func newSeerrServerJF(t *testing.T, apiKey string) (*server, http.Handler, *fakeJF) {
	s, h := newTestServer(t, "hunter2")
	jf := fakeJellyfin(t)
	fakeTMDB(t)
	if err := s.conf.Update(func(c *config.Settings) error {
		c.JellyfinURL, c.JellyfinAPIKey, c.TMDBKey = jf.URL, apiKey, "key"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The loop runs, as in serve, for requests and withdrawals.
	startLoop(t, s)
	return s, h, jf
}

type client struct {
	t      *testing.T
	h      http.Handler
	cookie string
}

func (c *client) do(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if c.cookie != "" {
		r.AddCookie(&http.Cookie{Name: seerrCookie, Value: c.cookie})
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.Name == seerrCookie {
			c.cookie = ck.Value
		}
	}
	return w
}

func (c *client) json(method, path, body string, want int, out any) {
	c.t.Helper()
	w := c.do(method, path, body)
	if w.Code != want {
		c.t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			c.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

func TestSeerrOffWithoutJellyfin(t *testing.T) {
	s, h := newTestServer(t, "")
	// A config without jellyfin_url gets Jellyfin's usual address.
	if got := do(h, "GET", "/api/v1/status", "", "").Code; got != 200 {
		t.Errorf("status with the default jellyfin_url: %d, want 200", got)
	}
	// Emptied, the API is off.
	s.conf.Update(func(c *config.Settings) error { c.JellyfinURL = ""; return nil })
	if got := do(h, "GET", "/api/v1/status", "", "").Code; got != 404 {
		t.Errorf("status without jellyfin_url: %d, want 404", got)
	}
}

func TestSeerrCORS(t *testing.T) {
	s, h := newSeerrServer(t)
	// Written as a person might; browsers send it without the slash.
	if err := s.conf.Update(func(c *config.Settings) error {
		c.SeerrOrigins = []string{"https://Mako.example/"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	send := func(method, path, origin, body string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://unified.example"+path, strings.NewReader(body))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const signIn = `{"username":"alice","password":"pw"}`

	// A listed origin's preflight is answered, with credentials.
	w := send("OPTIONS", "/api/v1/request", "https://mako.example", "", "Access-Control-Request-Method", "POST")
	if w.Code != 204 || w.Header().Get("Access-Control-Allow-Origin") != "https://mako.example" ||
		w.Header().Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "Content-Type") {
		t.Errorf("preflight from a listed origin: %d %v", w.Code, w.Header())
	}

	// Its sign-in over HTTPS gives a cookie its pages may send.
	w = send("POST", "/api/v1/auth/jellyfin", "https://mako.example", signIn,
		"X-Forwarded-Proto", "https", "Sec-Fetch-Site", "cross-site")
	cookies := w.Result().Cookies()
	if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "https://mako.example" ||
		len(cookies) != 1 || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteNoneMode {
		t.Errorf("sign-in from a listed origin: %d %v", w.Code, w.Header())
	}
	cookie := cookies[0].Value
	r := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
	r.Header.Set("Origin", "https://mako.example")
	r.AddCookie(&http.Cookie{Name: seerrCookie, Value: cookie})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "https://mako.example" {
		t.Errorf("signed-in call from a listed origin: %d %v", w.Code, w.Header())
	}

	// Any other origin gets no CORS headers, so its pages can't read the
	// answers; its preflight is refused, and so are its writes.
	for _, evil := range []string{"https://evil.example", "https://mako.example.evil.example", "http://mako.example", "null"} {
		w = send("OPTIONS", "/api/v1/request", evil, "", "Access-Control-Request-Method", "POST")
		if w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("preflight from %s: %d %v", evil, w.Code, w.Header())
		}
		w = send("GET", "/api/v1/status", evil, "")
		if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("GET from %s: %v", evil, w.Header())
		}
		w = send("POST", "/api/v1/auth/logout", evil, "", "Sec-Fetch-Site", "cross-site")
		if w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("form post from %s: %d %v", evil, w.Code, w.Header())
		}
	}

	// Signed in without a listed origin, over HTTPS, the cookie stays on
	// unified's own site.
	w = send("POST", "/api/v1/auth/jellyfin", "", signIn, "X-Forwarded-Proto", "https")
	if cookies := w.Result().Cookies(); w.Code != 200 || len(cookies) != 1 || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Errorf("sign-in without an origin: %d %v", w.Code, cookies)
	}

	// Apps on phones send no Origin, and work as before.
	w = send("POST", "/api/v1/auth/jellyfin", "", signIn)
	if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("sign-in without an origin: %d %v", w.Code, w.Header())
	}
	c := &client{t: t, h: h, cookie: cookie}
	c.json("GET", "/api/v1/auth/me", "", 200, nil)
	c.json("DELETE", "/api/v1/request/1", "", 404, nil)

	// Nor is unified's own site refused.
	w = send("POST", "/api/v1/auth/logout", "http://unified.example", "", "Sec-Fetch-Site", "same-origin")
	if w.Code != 200 {
		t.Errorf("same-origin sign-out: %d %s", w.Code, w.Body)
	}
}

func TestSeerrSignIn(t *testing.T) {
	_, h := newSeerrServer(t)
	c := &client{t: t, h: h}

	// The probe apps use to find Seerr needs no sign-in, and the web UI's
	// password does not apply to this API, nor the other way around.
	var status struct{ Version string }
	c.json("GET", "/api/v1/status", "", 200, &status)
	if status.Version == "" {
		t.Error("no version")
	}
	if got := do(h, "GET", "/api/library", "", "").Code; got != 401 {
		t.Errorf("web API without password: %d, want 401", got)
	}
	c.json("GET", "/api/v1/auth/me", "", 401, nil)

	// mako's Quick Connect sign-in.
	var qc struct{ Code, Secret string }
	c.json("POST", "/api/v1/auth/jellyfin/quickconnect/initiate", "", 200, &qc)
	if qc.Code != "123456" {
		t.Errorf("code %q", qc.Code)
	}
	c.json("POST", "/api/v1/auth/jellyfin/quickconnect/authenticate", `{"secret":"waiting"}`, 403, nil)
	c.json("POST", "/api/v1/auth/jellyfin/quickconnect/authenticate", `{"secret":"gone"}`, 404, nil)
	c.json("POST", "/api/v1/auth/jellyfin/quickconnect/authenticate", `{"secret":"`+qc.Secret+`"}`, 200, nil)
	var me seerrUser
	c.json("GET", "/api/v1/auth/me", "", 200, &me)
	if me.JellyfinUserID != "bbbb2222" || me.DisplayName != "bob" || me.Permissions&permAdmin != 0 {
		t.Errorf("me: %+v", me)
	}

	// Password sign-in, as Streamyfin does; Jellyfin admins are admins.
	a := &client{t: t, h: h}
	a.json("POST", "/api/v1/auth/jellyfin", `{"username":"alice","password":"nope"}`, 403, nil)
	a.json("POST", "/api/v1/auth/jellyfin", `{"username":"alice","password":"pw"}`, 200, nil)
	a.json("GET", "/api/v1/auth/me", "", 200, &me)
	if me.DisplayName != "alice" || me.Permissions&permAdmin == 0 {
		t.Errorf("alice: %+v", me)
	}

	a.json("POST", "/api/v1/auth/logout", "", 200, nil)
	a.json("GET", "/api/v1/auth/me", "", 401, nil)
}

func signIn(t *testing.T, h http.Handler, admin bool) *client {
	c := &client{t: t, h: h}
	if admin {
		c.json("POST", "/api/v1/auth/jellyfin", `{"username":"alice","password":"pw"}`, 200, nil)
	} else {
		c.json("POST", "/api/v1/auth/jellyfin/quickconnect/authenticate", `{"secret":"s3cret"}`, 200, nil)
	}
	return c
}

type seerrTitle struct {
	ID        int             `json:"id"`
	MediaType string          `json:"mediaType"`
	MediaInfo *seerrMediaInfo `json:"mediaInfo"`
	Seasons   []struct {
		SeasonNumber int `json:"seasonNumber"`
	} `json:"seasons"`
	NextEpisodeToAir *struct {
		EpisodeNumber int `json:"episodeNumber"`
	} `json:"nextEpisodeToAir"`
}

func TestSeerrRequestMovie(t *testing.T) {
	s, h := newSeerrServer(t)
	bob := signIn(t, h, false)

	var search struct{ Results []seerrTitle }
	bob.json("GET", "/api/v1/search?query=matrix&page=1", "", 200, &search)
	if len(search.Results) != 3 || search.Results[0].MediaInfo != nil {
		t.Fatalf("search: %+v", search.Results)
	}

	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &req)
	if req.Status != requestApproved || req.Media == nil || req.Media.Status != statusProcessing {
		t.Errorf("request: %+v", req)
	}
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 409, nil)
	// Woken, the loop searches for the movie at once, which without
	// indexers it notes; otherwise it would wait a quarter of an hour.
	items, _ := s.st.Items(req.Media.ID)
	searched := false
	for deadline := time.Now().Add(5 * time.Second); !searched && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		searched = s.run.Searches()[items[0].ID].Note == "No indexers are set up"
	}
	if !searched {
		t.Error("the runner was not woken to search")
	}

	var movie seerrTitle
	bob.json("GET", "/api/v1/movie/603", "", 200, &movie)
	if movie.MediaInfo == nil || movie.MediaInfo.Status != statusProcessing || len(movie.MediaInfo.Requests) != 1 {
		t.Fatalf("movie: %+v", movie.MediaInfo)
	}
	bob.json("GET", "/api/v1/movie/1", "", 404, nil)

	var page struct {
		PageInfo struct{ Results int }
		Results  []seerrRequestOut
	}
	bob.json("GET", "/api/v1/request?take=40&skip=0&filter=unavailable&sort=added", "", 200, &page)
	if page.PageInfo.Results != 1 || page.Results[0].Media.TMDBID != 603 || page.Results[0].Media.MediaType != "movie" {
		t.Errorf("requests: %+v", page)
	}

	// Once in the library it is available, and no longer unavailable.
	items, _ = s.st.Items(movie.MediaInfo.ID)
	s.st.SetImported(items[0].ID, "/movies/m.mkv")
	bob.json("GET", "/api/v1/movie/603", "", 200, &movie)
	if movie.MediaInfo.Status != statusAvailable {
		t.Errorf("imported movie: status %d", movie.MediaInfo.Status)
	}
	bob.json("GET", "/api/v1/request?filter=unavailable", "", 200, &page)
	if page.PageInfo.Results != 0 {
		t.Errorf("unavailable after import: %+v", page)
	}
}

func TestSeerrRequestShow(t *testing.T) {
	s, h := newSeerrServer(t)
	bob := signIn(t, h, false)

	var show seerrTitle
	bob.json("GET", "/api/v1/tv/100", "", 200, &show)
	if len(show.Seasons) != 3 || show.NextEpisodeToAir == nil || show.MediaInfo != nil {
		t.Fatalf("show: %+v", show)
	}
	var season struct {
		Episodes []struct {
			EpisodeNumber int    `json:"episodeNumber"`
			StillPath     string `json:"stillPath"`
		}
	}
	bob.json("GET", "/api/v1/tv/100/season/1", "", 200, &season)
	if len(season.Episodes) != 2 || season.Episodes[0].StillPath != "https://image.tmdb.org/t/p/original/e1.jpg" {
		t.Errorf("season: %+v", season)
	}

	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[0]}`, 400, nil)
	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[2]}`, 201, &req)
	if len(req.Seasons) != 1 || req.Seasons[0].SeasonNumber != 2 {
		t.Errorf("request seasons: %+v", req.Seasons)
	}
	bob.json("GET", "/api/v1/tv/100", "", 200, &show)
	statuses := map[int]int{}
	for _, sn := range show.MediaInfo.Seasons {
		statuses[sn.SeasonNumber] = sn.Status
	}
	if statuses[1] != statusUnknown || statuses[2] != statusProcessing || show.MediaInfo.Status != statusProcessing {
		t.Errorf("after asking for season 2: %v, show %d", statuses, show.MediaInfo.Status)
	}

	// "all" adds the seasons not asked for yet; asking again adds nothing.
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":"all"}`, 201, nil)
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 409, nil)

	// With every aired episode in the library the show is available, though
	// an episode is still to come.
	items, _ := s.st.Items(show.MediaInfo.ID)
	for _, it := range items {
		if it.AirDate <= time.Now().Format("2006-01-02") {
			s.st.SetImported(it.ID, "/tv/x.mkv")
		}
	}
	bob.json("GET", "/api/v1/tv/100", "", 200, &show)
	if show.MediaInfo.Status != statusAvailable {
		t.Errorf("all aired imported: status %d, seasons %+v", show.MediaInfo.Status, show.MediaInfo.Seasons)
	}
}

func TestSeerrWithdraw(t *testing.T) {
	s, h := newSeerrServer(t)
	bob, alice := signIn(t, h, false), signIn(t, h, true)

	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &req)
	bob.json("DELETE", "/api/v1/request/"+strconv.FormatInt(req.ID, 10), "", 403, nil)
	bob.json("DELETE", "/api/v1/media/"+strconv.FormatInt(req.ID, 10)+"/file", "", 403, nil)

	alice.json("DELETE", "/api/v1/media/"+strconv.FormatInt(req.ID, 10)+"/file", "", 204, nil)
	alice.json("DELETE", "/api/v1/request/"+strconv.FormatInt(req.ID, 10), "", 204, nil)
	if _, err := s.st.Media(req.ID); err == nil {
		t.Error("a withdrawn movie with nothing in the library is still in it")
	}

	// A show with episodes in the library stays, no longer wanting the rest.
	alice.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":"all"}`, 201, &req)
	items, _ := s.st.Items(req.ID)
	s.st.SetImported(items[0].ID, "/tv/x.mkv")
	alice.json("DELETE", "/api/v1/request/"+strconv.FormatInt(req.ID, 10), "", 204, nil)
	items, _ = s.st.Items(req.ID)
	for _, it := range items {
		if it.State == store.Wanted {
			t.Errorf("still wanted after withdrawing: %+v", it)
		}
	}
	if items[0].State != store.Imported {
		t.Errorf("imported episode: %s", items[0].State)
	}
}

// staleCheck makes Jellyfin's word on whom c is signed in as older than
// userCheckLife, as though they signed in hours ago.
func staleCheck(t *testing.T, s *server, c *client) {
	t.Helper()
	u := sessionUser(t, s, c)
	u.CheckedAt = time.Now().Add(-2 * userCheckLife)
	if _, err := s.st.SaveUser(u); err != nil {
		t.Fatal(err)
	}
}

// sessionUser is whom c is signed in as.
func sessionUser(t *testing.T, s *server, c *client) store.User {
	t.Helper()
	u, err := s.st.SessionUser(c.cookie)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func isAdmin(c *client) bool {
	var me seerrUser
	c.json("GET", "/api/v1/auth/me", "", 200, &me)
	return me.Permissions&permAdmin != 0
}

// Users are checked with Jellyfin both ways: with the API key, and without
// one with the token kept from their sign-in.
var jellyfinKeys = map[string]string{"with the API key": "jfkey", "with the user's token": ""}

func TestSeerrRecheckSkippedWhileRecent(t *testing.T) {
	for name, key := range jellyfinKeys {
		t.Run(name, func(t *testing.T) {
			s, h, jf := newSeerrServerJF(t, key)
			alice := signIn(t, h, true)
			jf.set("alice", func(u *fakeJFUser) { u.admin = false })

			// Signing in was a check, so Jellyfin is not asked for an hour.
			if !isAdmin(alice) || jf.lookedUp() != 0 {
				t.Errorf("right after signing in: admin %v, %d lookups, want true and none", isAdmin(alice), jf.lookedUp())
			}
			staleCheck(t, s, alice)
			if isAdmin(alice) || jf.lookedUp() != 1 {
				t.Errorf("an hour on: admin %v, %d lookups, want false and 1", isAdmin(alice), jf.lookedUp())
			}
			isAdmin(alice)
			if jf.lookedUp() != 1 {
				t.Errorf("checked again at once: %d lookups", jf.lookedUp())
			}
		})
	}
}

func TestSeerrRecheckDemotedAdmin(t *testing.T) {
	for name, key := range jellyfinKeys {
		t.Run(name, func(t *testing.T) {
			s, h, jf := newSeerrServerJF(t, key)
			alice, bob := signIn(t, h, true), signIn(t, h, false)
			var req seerrRequestOut
			bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &req)
			id := strconv.FormatInt(req.ID, 10)

			jf.set("alice", func(u *fakeJFUser) { u.admin = false })
			staleCheck(t, s, alice)
			if isAdmin(alice) {
				t.Error("still an admin after Jellyfin took it away")
			}
			alice.json("DELETE", "/api/v1/request/"+id, "", 403, nil)
			alice.json("GET", "/api/v1/user/"+strconv.FormatInt(sessionUser(t, s, bob).ID, 10)+"/quota", "", 403, nil)
			if users, _ := s.st.Users(); users[0].Name != "alice" || users[0].Admin {
				t.Errorf("users: %+v", users)
			}
		})
	}
}

// Deleting files always asks Jellyfin first, however recently it was asked.
func TestSeerrRecheckBeforeDeletingFiles(t *testing.T) {
	for name, key := range jellyfinKeys {
		t.Run(name, func(t *testing.T) {
			s, h, jf := newSeerrServerJF(t, key)
			alice := signIn(t, h, true)
			var req seerrRequestOut
			alice.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &req)
			id := strconv.FormatInt(req.ID, 10)

			jf.set("alice", func(u *fakeJFUser) { u.admin = false })
			alice.json("DELETE", "/api/v1/media/"+id+"/file", "", 403, nil)
			if _, err := s.st.Media(req.ID); err != nil {
				t.Errorf("deleted by a demoted admin: %v", err)
			}
			if isAdmin(alice) {
				t.Error("the check before deleting did not take admin rights away")
			}

			jf.set("alice", func(u *fakeJFUser) { u.admin = true })
			alice.json("DELETE", "/api/v1/media/"+id+"/file", "", 403, nil) // as last known
			staleCheck(t, s, alice)
			alice.json("DELETE", "/api/v1/media/"+id+"/file", "", 204, nil)
		})
	}
}

func TestSeerrRecheckGone(t *testing.T) {
	for name, key := range jellyfinKeys {
		t.Run(name, func(t *testing.T) {
			s, h, jf := newSeerrServerJF(t, key)
			alice, bob := signIn(t, h, true), signIn(t, h, false)

			jf.set("bob", func(u *fakeJFUser) { u.deleted = true })
			jf.set("alice", func(u *fakeJFUser) { u.disabled = true })
			staleCheck(t, s, alice)
			staleCheck(t, s, bob)
			bob.json("GET", "/api/v1/auth/me", "", 401, nil)
			alice.json("GET", "/api/v1/auth/me", "", 401, nil)
			// Signed out for good, not just turned away while Jellyfin says so.
			for _, c := range []*client{alice, bob} {
				if _, err := s.st.SessionUser(c.cookie); !errors.Is(err, store.ErrNoSession) {
					t.Errorf("session left: %v", err)
				}
			}
		})
	}

	// A user's session in Jellyfin, which unified asks with when there is no
	// API key, may also be signed out there, from its list of devices.
	s, h, jf := newSeerrServerJF(t, "")
	bob := signIn(t, h, false)
	jf.set("bob", func(u *fakeJFUser) { u.token = "" })
	staleCheck(t, s, bob)
	bob.json("GET", "/api/v1/auth/me", "", 401, nil)
}

// While Jellyfin is down, people go on as they were, but nobody deletes
// files.
func TestSeerrRecheckJellyfinDown(t *testing.T) {
	for name, key := range jellyfinKeys {
		t.Run(name, func(t *testing.T) {
			s, h, jf := newSeerrServerJF(t, key)
			alice := signIn(t, h, true)
			var req seerrRequestOut
			alice.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &req)
			id := strconv.FormatInt(req.ID, 10)

			jf.setDown(true)
			staleCheck(t, s, alice)
			if !isAdmin(alice) {
				t.Error("lost admin rights while Jellyfin was down")
			}
			alice.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 201, nil)
			if n := jf.lookedUp(); n != 1 {
				t.Errorf("Jellyfin asked %d times while down, want once a minute", n)
			}
			alice.json("DELETE", "/api/v1/media/"+id+"/file", "", 503, nil)
			if _, err := s.st.Media(req.ID); err != nil {
				t.Errorf("deleted while Jellyfin was down: %v", err)
			}

			// Even right after a check, deleting needs Jellyfin's answer.
			jf.setDown(false)
			staleCheck(t, s, alice)
			s.checks = userChecks{}
			isAdmin(alice)
			jf.setDown(true)
			alice.json("DELETE", "/api/v1/media/"+id+"/file", "", 503, nil)
			jf.setDown(false)
			alice.json("DELETE", "/api/v1/media/"+id+"/file", "", 204, nil)
		})
	}
}

// The token kept from a sign-in is only kept while needed: not with an API
// key, and not once its user signed out everywhere.
func TestSeerrJellyfinToken(t *testing.T) {
	token := func(s *server, jf *fakeJF, c *client) (kept, open string) {
		u := sessionUser(t, s, c)
		kept, _ = s.st.JellyfinToken(u.ID)
		jf.mu.Lock()
		defer jf.mu.Unlock()
		return kept, jf.users[u.Name].token
	}

	s, h, jf := newSeerrServerJF(t, "jfkey")
	alice := signIn(t, h, true)
	if kept, open := token(s, jf, alice); kept != "" || open != "" {
		t.Errorf("with an API key: kept %q, open in Jellyfin %q", kept, open)
	}

	s, h, jf = newSeerrServerJF(t, "")
	phone := signIn(t, h, true)
	tv := signIn(t, h, true)
	// The second sign-in ended the first's session in Jellyfin, and its
	// token is the one kept.
	kept, open := token(s, jf, tv)
	if kept == "" || kept != open {
		t.Errorf("kept %q, open in Jellyfin %q", kept, open)
	}
	staleCheck(t, s, phone)
	if !isAdmin(phone) {
		t.Error("the first sign-in's session did not go on with the second's token")
	}
	phone.json("POST", "/api/v1/auth/logout", "", 200, nil)
	if k, _ := token(s, jf, tv); k != kept {
		t.Errorf("signing one session out dropped the token the other needs: %q", k)
	}
	u := sessionUser(t, s, tv)
	tv.json("POST", "/api/v1/auth/logout", "", 200, nil)
	if k, _ := s.st.JellyfinToken(u.ID); k != "" {
		t.Errorf("token kept after signing out everywhere: %q", k)
	}
	jf.mu.Lock()
	defer jf.mu.Unlock()
	if jf.users["alice"].token != "" {
		t.Error("the session in Jellyfin is still open after signing out everywhere")
	}
}

func TestSeerrProfiles(t *testing.T) {
	s, h := newSeerrServer(t)
	bob := signIn(t, h, false)

	// Seerr's apps list the profiles to pick from.
	var service struct {
		Profiles []struct {
			ID   int
			Name string
		}
	}
	bob.json("GET", "/api/v1/service/radarr/0", "", 200, &service)
	if len(service.Profiles) != 2 || service.Profiles[1].ID != 2 || service.Profiles[1].Name != "4K HDR" {
		t.Errorf("profiles %+v", service.Profiles)
	}
	var servers []map[string]any
	bob.json("GET", "/api/v1/service/sonarr", "", 200, &servers)
	if len(servers) != 1 {
		t.Errorf("servers %v", servers)
	}
	bob.json("GET", "/api/v1/service/lidarr", "", 404, nil)

	// is4k picks the 4K profile; profileId picks one itself.
	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603,"is4k":true}`, 201, &req)
	m, _ := s.st.Media(req.ID)
	if m.Profile != "4k" || req.ProfileID != 2 {
		t.Errorf("4K request: profile %q, profileId %d", m.Profile, req.ProfileID)
	}
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1],"profileId":9}`, 400, nil)
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1],"profileId":1}`, 201, &req)
	if m, _ := s.st.Media(req.ID); m.Profile != "1080p" || req.ProfileID != 1 {
		t.Errorf("profileId 1: %q %d", m.Profile, req.ProfileID)
	}
	// Without either, the default.
	s.conf.Update(func(c *config.Settings) error {
		c.Profiles = c.Profiles[:1]
		return nil
	})
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[2],"is4k":true}`, 400, nil)
}

func TestSeerr4KForExistingTitle(t *testing.T) {
	s, h := newSeerrServer(t)
	bob := signIn(t, h, false)

	var public struct{ Movie4kEnabled, Series4kEnabled bool }
	bob.json("GET", "/api/v1/settings/public", "", 200, &public)
	if !public.Movie4kEnabled || !public.Series4kEnabled {
		t.Errorf("4K off with a 4K profile: %+v", public)
	}

	// In the library in 1080p.
	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &req)
	items, _ := s.st.Items(req.ID)
	file := filepath.Join(s.conf.Get().MoviesDir, "The Matrix (1999)", "The Matrix (1999).mkv")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("x"), 0o644)
	s.st.SetImported(items[0].ID, file)

	// Asked for in 4K: the 4K profile, and the file wanted in its quality.
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603,"is4k":true}`, 201, &req)
	m, _ := s.st.Media(req.ID)
	it, _ := s.st.Item(items[0].ID)
	if m.Profile != "4k" || it.State != store.Wanted || !it.Upgrade || it.Path != file {
		t.Errorf("after a 4K request: profile %q, item %+v", m.Profile, it)
	}
	if !req.Is4k {
		t.Error("the request is not marked 4K")
	}
	var movie seerrTitle
	bob.json("GET", "/api/v1/movie/603", "", 200, &movie)
	if movie.MediaInfo == nil || movie.MediaInfo.Status4k != movie.MediaInfo.Status {
		t.Errorf("4K status %+v", movie.MediaInfo)
	}
	// Asked again: nothing new.
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603,"is4k":true}`, 409, nil)
}

func TestSeerrSplitSeasons(t *testing.T) {
	s, h := newSeerrServer(t)
	bob := signIn(t, h, false)

	var show struct {
		Seasons []struct {
			SeasonNumber int    `json:"seasonNumber"`
			EpisodeCount int    `json:"episodeCount"`
			Name         string `json:"name"`
			PosterPath   string `json:"posterPath"`
		}
		NumberOfSeasons  int `json:"numberOfSeasons"`
		LastEpisodeToAir struct {
			SeasonNumber  int `json:"seasonNumber"`
			EpisodeNumber int `json:"episodeNumber"`
		}
		MediaInfo *seerrMediaInfo
	}
	bob.json("GET", "/api/v1/tv/200", "", 200, &show)
	if show.NumberOfSeasons != 2 || len(show.Seasons) != 2 ||
		show.Seasons[0].EpisodeCount != 2 || show.Seasons[1].EpisodeCount != 3 ||
		show.Seasons[1].Name != "Season 2" || show.Seasons[1].PosterPath != "/s1.jpg" {
		t.Fatalf("seasons: %+v", show)
	}
	if l := show.LastEpisodeToAir; l.SeasonNumber != 2 || l.EpisodeNumber != 2 {
		t.Errorf("last episode: %+v", l)
	}

	var season struct {
		SeasonNumber int `json:"seasonNumber"`
		Episodes     []struct {
			SeasonNumber  int `json:"seasonNumber"`
			EpisodeNumber int `json:"episodeNumber"`
		}
	}
	bob.json("GET", "/api/v1/tv/200/season/2", "", 200, &season)
	if season.SeasonNumber != 2 || len(season.Episodes) != 3 ||
		season.Episodes[0].EpisodeNumber != 1 || season.Episodes[2].EpisodeNumber != 3 || season.Episodes[2].SeasonNumber != 2 {
		t.Errorf("season 2: %+v", season)
	}
	bob.json("GET", "/api/v1/tv/200/season/3", "", 404, nil)

	// Asking for season 2 wants TMDB's S01E03 to S01E05, not S01E01.
	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":200,"seasons":[2]}`, 201, &req)
	if len(req.Seasons) != 1 || req.Seasons[0].SeasonNumber != 2 {
		t.Errorf("request seasons: %+v", req.Seasons)
	}
	items, _ := s.st.Items(req.Media.ID)
	for _, it := range items {
		if wanted := it.State == store.Wanted; wanted != (it.Episode >= 3) {
			t.Errorf("S%02dE%02d: %s", it.Season, it.Episode, it.State)
		}
	}
	bob.json("GET", "/api/v1/tv/200", "", 200, &show)
	statuses := map[int]int{}
	for _, sn := range show.MediaInfo.Seasons {
		statuses[sn.SeasonNumber] = sn.Status
	}
	if statuses[1] != statusUnknown || statuses[2] != statusProcessing || len(statuses) != 2 {
		t.Errorf("statuses: %v", statuses)
	}
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":200,"seasons":[1]}`, 201, nil)
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":200,"seasons":[1]}`, 409, nil)
}

// Jellyfin or TMDB failing is told apart from a refused sign-in or an
// unknown title, and does not sign anyone in.
func TestSeerrUpstreamFailures(t *testing.T) {
	s, h := newSeerrServer(t)
	bob := signIn(t, h, false)

	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "oops", http.StatusInternalServerError)
	}))
	defer broken.Close()
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>not jellyfin</html>"))
	}))
	defer html.Close()

	for name, url := range map[string]string{"500": broken.URL, "not JSON": html.URL} {
		s.conf.Update(func(c *config.Settings) error { c.JellyfinURL = url; return nil })
		c := &client{t: t, h: h}
		c.json("POST", "/api/v1/auth/jellyfin", `{"username":"alice","password":"pw"}`, 502, nil)
		c.json("POST", "/api/v1/auth/jellyfin/quickconnect/initiate", "", 502, nil)
		c.json("POST", "/api/v1/auth/jellyfin/quickconnect/authenticate", `{"secret":"s3cret"}`, 502, nil)
		if c.cookie != "" {
			t.Errorf("%s: a session was started", name)
		}
	}

	old := tmdb.BaseURL
	defer func() { tmdb.BaseURL = old }()
	tmdb.BaseURL = broken.URL
	bob.json("GET", "/api/v1/search?query=matrix", "", 500, nil)
	bob.json("GET", "/api/v1/movie/603", "", 500, nil)
}

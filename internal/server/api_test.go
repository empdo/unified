package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"unified/internal/config"
	"unified/internal/runner"
	"unified/internal/store"
)

// newTestServer returns a server with a fresh config file and database, and
// the web UI's password, if any, set as the setup page sets it. The runner
// has no torrent engine; the handlers under test don't need one.
func newTestServer(t *testing.T, password string) (*server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := `data_dir = "` + dir + `/data"
download_dir = "` + dir + `/downloads"
movies_dir = "` + dir + `/movies"
tv_dir = "` + dir + `/tv"
listen_port = 0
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
	// A real runner, whose loop runs only where a test starts it (see
	// newSeerrServer); its context ends before the cleanups close it.
	r, err := runner.New(t.Context(), conf.Get, st)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	s := &server{conf: conf, st: st, run: r, ui: testUI}
	s.wireServices()
	s.wireServices()
	r.SetHold(s.space.Hold)
	if password != "" {
		// Without the length rule, as for a password someone already had.
		if err := s.storePassword(password); err != nil {
			t.Fatal(err)
		}
	}
	return s, s.routes()
}

// restart reads the test server's config file again, after edit changed
// it, as serve reads it when it starts, with the settings in the database.
// The services wired to the old config keep it; the handlers get the new.
func restart(t *testing.T, s *server, edit func(file string) string) {
	t.Helper()
	path := s.conf.Path()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(edit(string(data))), 0o600); err != nil {
		t.Fatal(err)
	}
	conf, err := config.Load(path, s.st)
	if err != nil {
		t.Fatal(err)
	}
	s.conf = conf
	if err := s.adoptConfigPassword(); err != nil {
		t.Fatal(err)
	}
}

// testUI stands in for the built web UI, which main embeds.
var testUI = fstest.MapFS{
	"index.html":        {Data: []byte(`<!doctype html><title>unified</title><div id="root"></div>`)},
	"signin/index.html": {Data: []byte(`<!doctype html><title>Sign in</title><div id="root"></div>`)},
	"assets/app.js":     {Data: []byte(`console.log("unified")`)},
}

// do sends a request as the web UI does, opened at localhost: without a
// password, unified answers at no other name.
func do(h http.Handler, method, path, body, password string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:8080"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if password != "" {
		r.SetBasicAuth("anyone", password)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLoginAndHealth(t *testing.T) {
	_, h := newTestServer(t, "hunter2")
	for _, c := range []struct {
		path, password string
		want           int
	}{
		{"/api/library", "", 401},
		{"/api/library", "wrong", 401},
		{"/api/library", "hunter2", 200},
		{"/", "hunter2", 200},
		{"/health", "", 200},
	} {
		if got := do(h, "GET", c.path, "", c.password).Code; got != c.want {
			t.Errorf("GET %s with %q: %d, want %d", c.path, c.password, got, c.want)
		}
	}
	if code, msg := healthOf(runner.Status{VPNErr: `VPN interface "wg0" not found`}); code != 503 || msg != `VPN interface "wg0" not found` {
		t.Errorf("health with VPN down: %d %q, want 503", code, msg)
	}
	if code, msg := healthOf(runner.Status{DBErr: "open /config/data/unified.db: database or disk is full"}); code != 503 ||
		msg != "database: open unified.db: database or disk is full" {
		t.Errorf("health with the database failing: %d %q, want 503 without the path", code, msg)
	}
}

func TestServesApp(t *testing.T) {
	_, h := newTestServer(t, "")
	w := do(h, "GET", "/", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `<div id="root">`) {
		t.Fatalf("GET /: %d\n%s", w.Code, w.Body.String())
	}
	if w := do(h, "GET", "/api/nope", "", ""); w.Code != 404 || !strings.Contains(w.Body.String(), "error") {
		t.Errorf("unknown endpoint: %d %s", w.Code, w.Body.String())
	}
}

func TestLibraryAndWanting(t *testing.T) {
	s, h := newTestServer(t, "")
	id, err := s.st.AddMedia(store.Media{Kind: "show", TMDBID: 95396, Title: "Severance", Year: 2022, Poster: "/p.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	for ep := 1; ep <= 3; ep++ {
		s.st.UpsertItem(id, 1, ep, "", "2022-02-18", false)
	}

	var lib []mediaView
	json.Unmarshal(do(h, "GET", "/api/library", "", "").Body.Bytes(), &lib)
	if len(lib) != 1 || lib[0].Poster != "https://image.tmdb.org/t/p/w342/p.jpg" || lib[0].Counts["ignored"] != 3 {
		t.Fatalf("library = %+v", lib)
	}

	if w := do(h, "POST", "/api/media/1/seasons/1", `{"want":true}`, ""); w.Code != 204 {
		t.Fatalf("want season: %d %s", w.Code, w.Body.String())
	}
	var detail struct {
		Seasons []seasonView `json:"seasons"`
	}
	json.Unmarshal(do(h, "GET", "/api/media/1", "", "").Body.Bytes(), &detail)
	if len(detail.Seasons) != 1 || detail.Seasons[0].Episodes[2].State != store.Wanted {
		t.Fatalf("after wanting the season: %+v", detail)
	}

	first := detail.Seasons[0].Episodes[0].ID
	do(h, "POST", "/api/items/"+itoa(first), `{"want":false}`, "")
	json.Unmarshal(do(h, "GET", "/api/media/1", "", "").Body.Bytes(), &detail)
	if detail.Seasons[0].Episodes[0].State != store.Ignored {
		t.Errorf("episode not unwanted: %+v", detail.Seasons[0].Episodes[0])
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	s, h := newTestServer(t, "")
	file, err := os.ReadFile(s.conf.Path())
	if err != nil {
		t.Fatal(err)
	}
	body := `{"tmdbKey":"k","indexers":[{"name":"p","url":"http://x/1/api","apiKey":"a"}],
		"quality":{"resolutions":["2160p","1080p"],"preferCodecs":["x265"],"maxMovieGB":20,"maxEpisodeGB":5,"minSeeders":3},
		"password":"secret-pw"}`
	if w := do(h, "PUT", "/api/settings", body, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if got := s.conf.Get(); got.TMDBKey != "k" || got.Quality.Resolutions[0] != "2160p" || got.Password != "" {
		t.Fatalf("live config not updated, or holds the password: %+v", got)
	}
	if login, _ := s.st.WebLogin(); login.Mode != store.LoginPassword || !strings.HasPrefix(login.Hash, "$argon2id$") {
		t.Fatalf("password not kept as a hash: %+v", login)
	}
	// Saved in the database: the config file is never written.
	if data, _ := os.ReadFile(s.conf.Path()); string(data) != string(file) {
		t.Errorf("saving the settings changed the config file:\n%s", data)
	}
	if again, err := config.Load(s.conf.Path(), s.st); err != nil || again.Get().TMDBKey != "k" || len(again.Get().Indexers) != 1 {
		t.Errorf("after a restart: %v %+v", err, again)
	}
	// The password applies at once.
	if w := do(h, "GET", "/api/settings", "", ""); w.Code != 401 {
		t.Errorf("without the new password: %d, want 401", w.Code)
	}
	var got struct {
		Indexers []indexerView `json:"indexers"`
		Quality  qualityView   `json:"quality"`
	}
	json.Unmarshal(do(h, "GET", "/api/settings", "", "secret-pw").Body.Bytes(), &got)
	if len(got.Indexers) != 1 || got.Quality.MinSeeders != 3 {
		t.Errorf("settings read back: %+v", got)
	}
	// Leaving the password out keeps it.
	body = strings.Replace(body, `,
		"password":"secret-pw"`, "", 1)
	do(h, "PUT", "/api/settings", body, "secret-pw")
	if w := do(h, "GET", "/api/settings", "", "secret-pw"); w.Code != 200 {
		t.Errorf("password lost by a save that did not mention it: %d", w.Code)
	}
	// Too short is refused, and so changes nothing.
	if w := do(h, "PUT", "/api/settings", strings.Replace(body, `"tmdbKey":"k"`, `"tmdbKey":"other","password":"short"`, 1), "secret-pw"); w.Code != 400 {
		t.Errorf("a short password: %d, want 400", w.Code)
	}
	if s.conf.Get().TMDBKey != "k" || do(h, "GET", "/api/settings", "", "secret-pw").Code != 200 {
		t.Error("a refused password changed something")
	}
	// Bad input is refused and changes nothing.
	if w := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":[]}}`, "secret-pw"); w.Code != 400 {
		t.Errorf("empty resolutions: %d, want 400", w.Code)
	}
	if s.conf.Get().TMDBKey != "k" {
		t.Error("a refused save changed the config")
	}
	if data, _ := os.ReadFile(s.conf.Path()); string(data) != string(file) {
		t.Errorf("the settings page changed the config file:\n%s", data)
	}
}

// A password in the config file, as earlier versions kept it, is the web
// UI's at each start, kept as a hash; since unified never changes the file,
// the web UI doesn't change the password while it is there.
func TestPasswordInConfigFile(t *testing.T) {
	s, h := newTestServer(t, "")
	restart(t, s, func(f string) string { return f + "password = \"from the file\"\n" })
	if w := do(h, "GET", "/api/settings", "", ""); w.Code != 401 {
		t.Errorf("without the file's password: %d, want 401", w.Code)
	}
	// The handler reads the config anew: routes made before see it too.
	var got settingsResponse
	if err := json.Unmarshal(do(h, "GET", "/api/settings", "", "from the file").Body.Bytes(), &got); err != nil || got.PasswordFrom != "the config file" {
		t.Errorf("settings: %v %+v", err, got.PasswordFrom)
	}
	body := `{"quality":{"resolutions":["1080p"]},"password":"another password"}`
	if w := do(h, "PUT", "/api/settings", body, "from the file"); w.Code != 400 || !strings.Contains(w.Body.String(), "config file") {
		t.Errorf("changing it: %d %s", w.Code, w.Body)
	}
	if login, _ := s.st.WebLogin(); !s.checkPassword(login.Hash, "from the file") {
		t.Error("the file's password is not the web UI's")
	}
	// Deleted from the file, the hash stays, and the web UI changes it.
	restart(t, s, func(f string) string { return strings.Replace(f, "password = \"from the file\"\n", "", 1) })
	if w := do(h, "PUT", "/api/settings", body, "from the file"); w.Code != 204 {
		t.Errorf("changing it once out of the file: %d %s", w.Code, w.Body)
	}
}

func TestSeerrOriginsSetting(t *testing.T) {
	s, h := newTestServer(t, "")
	if err := s.conf.Update(func(c *config.Settings) error {
		c.SeerrOrigins = []string{"https://mako.example.com"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The settings page doesn't have the field yet; its saves keep it.
	if w := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p"]}}`, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var got struct{ SeerrOrigins []string }
	json.Unmarshal(do(h, "GET", "/api/settings", "", "").Body.Bytes(), &got)
	if strings.Join(got.SeerrOrigins, " ") != "https://mako.example.com" {
		t.Errorf("after a save without it: %v", got.SeerrOrigins)
	}
	body := `{"quality":{"resolutions":["1080p"]},"seerrOrigins":["HTTPS://Web.Example/", " "]}`
	if w := do(h, "PUT", "/api/settings", body, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if got := s.conf.Get().SeerrOrigins; strings.Join(got, " ") != "https://web.example" {
		t.Errorf("saved %v", got)
	}
	if w := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p"]},"seerrOrigins":["web.example/app"]}`, ""); w.Code != 400 {
		t.Errorf("not an origin: %d", w.Code)
	}
}

// startLoop runs the server's runner loop, as serve does, until the test's
// context ends, which is before the cleanups close the runner.
func startLoop(t *testing.T, s *server) {
	done := make(chan error, 1)
	go func() { done <- s.run.Run(true) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Errorf("loop: %v", err)
		}
	})
}

func TestGrabRelease(t *testing.T) {
	s, h := newTestServer(t, "")
	startLoop(t, s)

	id, _ := s.st.AddMedia(store.Media{Kind: "show", TMDBID: 95396, Title: "Severance", Year: 2022})
	s.st.UpsertItem(id, 1, 1, "", "2022-02-18", false)
	s.st.UpsertItem(id, 1, 2, "", "2022-02-25", true)
	s.st.UpsertItem(id, 1, 3, "", "2999-01-01", true) // not aired
	s.st.UpsertItem(id, 2, 1, "", "2025-01-17", true)
	hash := 0
	grab := func(season, episode int) *httptest.ResponseRecorder {
		hash++
		link := fmt.Sprintf("magnet:?xt=urn:btih:%040x", hash)
		body, _ := json.Marshal(map[string]any{"media": id, "season": season, "episode": episode, "title": "Severance.S01.1080p-GRP", "link": link})
		return do(h, "POST", "/api/releases/grab", string(body), "")
	}
	// The episodes a grab covered are downloading, from the same download.
	covered := func() map[[2]int]int64 {
		out := map[[2]int]int64{}
		items, _ := s.st.Items(id)
		for _, it := range items {
			if it.State == store.Downloading {
				out[[2]int{it.Season, it.Episode}] = it.Download.Int64
			}
		}
		return out
	}
	if w := grab(1, 0); w.Code != 204 {
		t.Fatalf("season grab: %d %s", w.Code, w.Body.String())
	}
	if g := covered(); len(g) != 2 || g[[2]int{1, 1}] == 0 || g[[2]int{1, 1}] != g[[2]int{1, 2}] {
		t.Errorf("season grab covered %v, want the two aired episodes of season 1", g)
	}
	if w := grab(2, 1); w.Code != 204 {
		t.Fatalf("episode grab: %d %s", w.Code, w.Body.String())
	}
	if g := covered(); len(g) != 3 || g[[2]int{2, 1}] == 0 || g[[2]int{2, 1}] == g[[2]int{1, 1}] {
		t.Errorf("episode grab covered %v, want S02E01 as well", g)
	}

	// An episode that is already downloading is left out.
	if w := grab(2, 1); w.Code != 409 {
		t.Errorf("grab of a downloading episode: %d, want 409", w.Code)
	}
}

func TestSeedRatioSetting(t *testing.T) {
	s, h := newTestServer(t, "")
	body := `{"quality":{"resolutions":["1080p"]},"seedRatio":1.5}`
	if w := do(h, "PUT", "/api/settings", body, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if got := s.conf.Get().SeedRatio; got != 1.5 {
		t.Errorf("seed ratio = %v, want 1.5", got)
	}
	// Leaving it out keeps it; a negative ratio is refused.
	do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p"]}}`, "")
	if w := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p"]},"seedRatio":-1}`, ""); w.Code != 400 {
		t.Errorf("negative ratio: %d, want 400", w.Code)
	}
	if got := s.conf.Get().SeedRatio; got != 1.5 {
		t.Errorf("seed ratio = %v after saves that should not change it, want 1.5", got)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestHistoryAndLists(t *testing.T) {
	s, h := newTestServer(t, "")
	s.st.AddEvent(store.EventAdded, 0, "Film (2020)", "")
	s.st.AddEvent(store.EventGrabbed, 0, "Film (2020)", "Film.2020.1080p")
	w := do(h, "GET", "/api/history?limit=1", "", "")
	var hist struct {
		Events []store.Event `json:"events"`
		More   bool          `json:"more"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &hist); err != nil || w.Code != 200 {
		t.Fatalf("history: %d %s", w.Code, w.Body)
	}
	if len(hist.Events) != 1 || hist.Events[0].Event != store.EventGrabbed || !hist.More {
		t.Errorf("history: %+v", hist)
	}

	for _, body := range []string{
		`{"kind": "imdb", "source": "x", "want": "all"}`,
		`{"kind": "tmdb-list", "source": "not a list", "want": "all"}`,
		`{"kind": "tmdb-list", "source": "8123", "want": "some"}`,
	} {
		if w := do(h, "POST", "/api/lists", body, ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := do(h, "GET", "/api/lists", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"lists":[]`) {
		t.Errorf("lists: %d %s", w.Code, w.Body)
	}
}

func TestFrontPage(t *testing.T) {
	s, h := newTestServer(t, "")
	show, _ := s.st.AddMedia(store.Media{Kind: "show", TMDBID: 1, Title: "Show", Year: 2020})
	film, _ := s.st.AddMedia(store.Media{Kind: "movie", TMDBID: 2, Title: "Film", Year: 2021})
	s.st.AddEvent(store.EventImported, show, "Show S01E01", "")
	s.st.AddEvent(store.EventImported, film, "Film (2021)", "")
	s.st.AddEvent(store.EventImported, show, "Show S01E02", "")
	s.st.AddEvent(store.EventImported, 99, "Gone (2000)", "") // removed since

	w := do(h, "GET", "/api/frontpage", "", "")
	var stories []struct {
		ID      int64    `json:"id"`
		Arrived []string `json:"arrived"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &stories); err != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(stories) != 2 || stories[0].ID != show || stories[1].ID != film {
		t.Fatalf("stories: %+v", stories)
	}
	if a := stories[0].Arrived; len(a) != 2 || a[0] != "Show S01E02" || a[1] != "Show S01E01" {
		t.Errorf("arrived: %v", a)
	}
	if n := s.st.CountEvents(store.EventImported, midnight(time.Now())); n != 4 {
		t.Errorf("arrived today: %d", n)
	}
}

func TestProfilesAPI(t *testing.T) {
	s, h := newTestServer(t, "")
	id, _ := s.st.AddMedia(store.Media{Kind: "movie", TMDBID: 1, Title: "Film", Year: 2020})

	var profiles []profileView
	json.Unmarshal(do(h, "GET", "/api/profiles", "", "").Body.Bytes(), &profiles)
	if len(profiles) != 2 || profiles[1].ID != "4k" {
		t.Fatalf("profiles %+v", profiles)
	}
	path := "/api/media/" + itoa(id) + "/profile"
	if got := do(h, "PUT", path, `{"profile":"8k"}`, "").Code; got != 400 {
		t.Errorf("unknown profile: %d", got)
	}
	if got := do(h, "PUT", path, `{"profile":"4k"}`, "").Code; got != 204 {
		t.Errorf("set profile: %d", got)
	}
	var media struct{ Profile string }
	json.Unmarshal(do(h, "GET", "/api/media/"+itoa(id), "", "").Body.Bytes(), &media)
	if media.Profile != "4k" {
		t.Errorf("media profile %q", media.Profile)
	}

	// Saving profiles; the default one's resolutions are also the quality's.
	body := `{"quality":{"resolutions":["1080p"],"preferCodecs":["x265"],"minSeeders":1},"profiles":[
		{"id":"4k","name":"4K","resolutions":["2160p"],"maxMovieGB":70,"maxEpisodeGB":0},
		{"id":"","name":"Phone","resolutions":["720p"],"maxMovieGB":3,"maxEpisodeGB":1,"maxMovieMBPerMinute":40,"maxEpisodeMBPerMinute":55.5}]}`
	if w := do(h, "PUT", "/api/settings", body, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	c := s.conf.Get()
	if len(c.Profiles) != 2 || c.Profiles[1].ID != "phone" || c.Quality.Resolutions[0] != "2160p" || c.QualityFor("").MaxMovieGB != 70 {
		t.Errorf("saved %+v / %+v", c.Profiles, c.Quality)
	}
	if p := c.Profiles[1]; p.MaxMovieMBPerMinute != 40 || p.MaxEpisodeMBPerMinute != 55.5 || c.QualityFor("phone").MaxEpisodeMBPerMinute != 55.5 {
		t.Errorf("sizes per minute not saved: %+v", p)
	}
	if got := do(h, "PUT", "/api/settings", `{"quality":{},"profiles":[{"name":"X","resolutions":["720p"],"maxMovieMBPerMinute":-1}]}`, "").Code; got != 400 {
		t.Errorf("negative size per minute: %d", got)
	}
	if got := do(h, "PUT", "/api/settings", `{"quality":{},"profiles":[]}`, "").Code; got != 400 {
		t.Errorf("no profiles: %d", got)
	}
	// An older UI's save sets the default profile's resolutions.
	if got := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p","720p"],"maxMovieGB":9}}`, "").Code; got != 204 {
		t.Errorf("quality-only save: %d", got)
	}
	if p := s.conf.Get().Profiles[0]; strings.Join(p.Resolutions, ",") != "1080p,720p" || p.MaxMovieGB != 9 || len(s.conf.Get().Profiles) != 2 {
		t.Errorf("after quality-only save %+v", s.conf.Get().Profiles)
	}
}

func TestUpgradeAPI(t *testing.T) {
	s, h := newTestServer(t, "")
	c := s.conf.Get()
	id, _ := s.st.AddMedia(store.Media{Kind: "movie", TMDBID: 1, Title: "Film", Year: 2020, Profile: "4k"})
	s.st.UpsertItem(id, 0, 0, "Film", "", true)
	items, _ := s.st.Items(id)
	dl, _ := s.st.CreateDownload("hash", "Film.2020.1080p.WEB-DL.x264-GRP", "magnet:", []int64{items[0].ID})
	file := filepath.Join(c.MoviesDir, "Film (2020)", "Film (2020).mkv")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("x"), 0o644)
	s.st.SetImported(items[0].ID, file)
	s.st.FinishDownload(dl.ID)

	var media struct {
		Upgradable     map[string]int
		BestResolution string
		Movie          struct{ State, Path string }
	}
	get := func() {
		media.Upgradable = nil
		json.Unmarshal(do(h, "GET", "/api/media/"+itoa(id), "", "").Body.Bytes(), &media)
	}
	get()
	if media.Upgradable["0"] != 1 || media.BestResolution != "2160p" {
		t.Fatalf("upgradable %v, best %q", media.Upgradable, media.BestResolution)
	}
	var out struct{ Items int }
	json.Unmarshal(do(h, "POST", "/api/media/"+itoa(id)+"/upgrade", "", "").Body.Bytes(), &out)
	get()
	if out.Items != 1 || media.Movie.State != "wanted" || media.Movie.Path != file {
		t.Errorf("after upgrade: %d, %+v", out.Items, media.Movie)
	}
	// Under a 1080p profile, the 1080p file is as wanted.
	s.st.SetItemWanted(items[0].ID, false)
	s.st.SetProfile(id, "1080p")
	get()
	if media.Upgradable["0"] != 0 || media.Movie.State != "imported" {
		t.Errorf("1080p profile: %v %+v", media.Upgradable, media.Movie)
	}
}

func TestDebugMemory(t *testing.T) {
	_, h := newTestServer(t, "")
	var out map[string]any
	w := do(h, "GET", "/api/debug/memory", "", "")
	json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || out["goroutines"] == nil || out["goHeapInUseMB"] == nil {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestDownloadFolderSettings(t *testing.T) {
	s, h := newTestServer(t, "")
	body := `{"quality":{"resolutions":["1080p"]},"downloadFolder":{"maxGB":400,"wait":true}}`
	if w := do(h, "PUT", "/api/settings", body, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if c := s.conf.Get(); c.MaxDownloadGB != 400 || !c.WaitWhenDownloadsFull {
		t.Errorf("saved %v %v", c.MaxDownloadGB, c.WaitWhenDownloadsFull)
	}
	if w := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p"]},"downloadFolder":{"maxGB":-1}}`, ""); w.Code != 400 {
		t.Errorf("negative limit: %d", w.Code)
	}
}

// Frieren: one season of 38 episodes on TMDB, two of 28 and 10 on TVDB.
func TestSeasonsAsTVDB(t *testing.T) {
	s, h := newTestServer(t, "")
	id, _ := s.st.AddMedia(store.Media{Kind: "show", TMDBID: 209867, Title: "Frieren", Year: 2023})
	tvdb := map[[2]int][2]int{}
	for e := 1; e <= 38; e++ {
		s.st.UpsertItem(id, 1, e, "", "2023-09-29", false)
		if e > 28 {
			tvdb[[2]int{1, e}] = [2]int{2, e - 28}
		}
	}
	s.st.SetScene(id, nil, nil, tvdb, nil)

	var media struct {
		Seasons []struct {
			Number   int
			Episodes []struct {
				Season, Episode int
				TMDB            string
			}
		}
	}
	json.Unmarshal(do(h, "GET", "/api/media/"+itoa(id), "", "").Body.Bytes(), &media)
	if len(media.Seasons) != 2 || len(media.Seasons[0].Episodes) != 28 || len(media.Seasons[1].Episodes) != 10 {
		t.Fatalf("seasons %+v", media.Seasons)
	}
	if e := media.Seasons[1].Episodes[0]; e.Season != 2 || e.Episode != 1 || e.TMDB != "S01E29" {
		t.Errorf("first of season 2: %+v", e)
	}
	if e := media.Seasons[0].Episodes[0]; e.TMDB != "" {
		t.Errorf("an episode numbered alike shows a TMDB number: %+v", e)
	}

	// Wanting season 2 wants what the page shows as season 2.
	if w := do(h, "POST", "/api/media/"+itoa(id)+"/seasons/2", `{"want":true}`, ""); w.Code != 204 {
		t.Fatalf("want season: %d %s", w.Code, w.Body)
	}
	items, _ := s.st.Items(id)
	for _, it := range items {
		if (it.State == store.Wanted) != (it.Episode > 28) {
			t.Errorf("TMDB episode %d: %s", it.Episode, it.State)
		}
	}

	// The setting for file names.
	body := `{"quality":{"resolutions":["1080p"]},"episodeNumbering":"tvdb"}`
	if w := do(h, "PUT", "/api/settings", body, ""); w.Code != 204 || s.conf.Get().EpisodeNumbering != "tvdb" {
		t.Errorf("save tvdb: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p"]},"episodeNumbering":"anidb"}`, ""); w.Code != 400 {
		t.Errorf("unknown numbering: %d", w.Code)
	}
}

// send is do with headers of its own, as browsers add them.
func send(h http.Handler, method, url, body, password string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if password != "" {
		r.SetBasicAuth("anyone", password)
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestCrossSiteRequestsRefused(t *testing.T) {
	_, h := newTestServer(t, "hunter2")
	const url = "http://unified.lan:8080/api/media/1/seasons/1"
	body := `{"want":true}`
	// A page on another site, which the browser sends the password from.
	if w := send(h, "POST", url, body, "hunter2", "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example"); w.Code != 403 {
		t.Errorf("cross-site POST: %d %s", w.Code, w.Body)
	}
	// An older browser, without Sec-Fetch-Site.
	if w := send(h, "DELETE", "http://unified.lan:8080/api/lists/1", "", "hunter2", "Origin", "https://evil.example"); w.Code != 403 {
		t.Errorf("cross-origin DELETE by Origin: %d %s", w.Code, w.Body)
	}
	// Nor can a page elsewhere sign people out.
	if w := send(h, "POST", "http://unified.lan:8080/auth/logout", "", "", "Sec-Fetch-Site", "cross-site"); w.Code != 403 {
		t.Errorf("cross-site sign-out: %d", w.Code)
	}
	// The web UI itself, by Sec-Fetch-Site or by Origin.
	if w := send(h, "POST", url, body, "hunter2", "Sec-Fetch-Site", "same-origin", "Origin", "http://unified.lan:8080"); w.Code != 204 {
		t.Errorf("same-origin POST: %d %s", w.Code, w.Body)
	}
	if w := send(h, "PUT", "http://unified.lan:8080/api/settings", `{"quality":{"resolutions":["1080p"]}}`, "hunter2", "Origin", "http://unified.lan:8080"); w.Code != 204 {
		t.Errorf("same-origin PUT by Origin: %d %s", w.Code, w.Body)
	}
	// curl and scripts send neither header.
	if w := send(h, "POST", url, body, "hunter2"); w.Code != 204 {
		t.Errorf("POST without either header: %d %s", w.Code, w.Body)
	}
	if w := send(h, "POST", "http://unified.lan:8080/auth/logout", "", ""); w.Code != 204 {
		t.Errorf("sign-out without either header: %d", w.Code)
	}
	// Reading stays as it was; the browser keeps the answer from other sites.
	if w := send(h, "GET", "http://unified.lan:8080/api/library", "", "hunter2", "Sec-Fetch-Site", "cross-site"); w.Code != 200 {
		t.Errorf("cross-site GET: %d", w.Code)
	}

	// Bodies must say they are JSON, which forms on other sites can't send.
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x", ""} {
		r := httptest.NewRequest("POST", url, strings.NewReader(body))
		r.SetBasicAuth("", "hunter2")
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnsupportedMediaType {
			t.Errorf("body as %q: %d %s", ct, w.Code, w.Body)
		}
	}
	if w := send(h, "POST", url, body, "hunter2", "Content-Type", "application/json; charset=utf-8"); w.Code != 204 {
		t.Errorf("JSON with a charset: %d %s", w.Code, w.Body)
	}
}

func TestNamingSettings(t *testing.T) {
	s, h := newTestServer(t, "")
	var got struct{ Naming namingView }
	json.Unmarshal(do(h, "GET", "/api/settings", "", "").Body.Bytes(), &got)
	if got.Naming.SeasonFolder != "Season {Season:00}" {
		t.Errorf("default naming %+v", got.Naming)
	}
	body := `{"quality":{"resolutions":["1080p"]},"naming":{"episodeFile":"{Title} {Season}x{Episode:00}","seasonFolder":"."}}`
	if w := do(h, "PUT", "/api/settings", body, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if n := s.conf.Get().Naming; n.EpisodeFile != "{Title} {Season}x{Episode:00}" || n.SeasonFolder != "." {
		t.Errorf("saved %+v", n)
	}
	bad := `{"quality":{"resolutions":["1080p"]},"naming":{"showFolder":"../{Title}"}}`
	if w := do(h, "PUT", "/api/settings", bad, ""); w.Code != 400 {
		t.Errorf("a pattern leaving the library: %d", w.Code)
	}
}

func TestBlocklistAPI(t *testing.T) {
	s, h := newTestServer(t, "pw")
	id, _ := s.st.AddMedia(store.Media{Kind: "movie", TMDBID: 1, Title: "Film"})
	s.st.UpsertItem(id, 0, 0, "", "", true)
	items, _ := s.st.Items(id)
	dl, _ := s.st.CreateDownload("hash", "Film.2020.1080p-FAKE", "magnet:", []int64{items[0].ID})
	s.st.FailDownload(dl.ID, "not downloaded: a program", time.Time{})

	w := do(h, "GET", "/api/blocklist", "", "pw")
	var list []blockView
	json.Unmarshal(w.Body.Bytes(), &list)
	if w.Code != 200 || len(list) != 1 || list[0].Name != "Film.2020.1080p-FAKE" || list[0].Reason != "not downloaded: a program" ||
		strings.Contains(w.Body.String(), `"until"`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	w = do(h, "POST", "/api/blocklist/remove", `{"names":["Film.2020.1080p-FAKE"]}`, "pw")
	if w.Code != 204 || s.st.Blocked("Film.2020.1080p-FAKE") {
		t.Errorf("remove: %d %s", w.Code, w.Body)
	}
}

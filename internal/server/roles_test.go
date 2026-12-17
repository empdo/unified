package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"unified/internal/store"
)

// memberEndpoints is every endpoint of the web UI's API members may use.
// Changing who may use one means changing it here too, on purpose.
var memberEndpoints = []string{
	"GET /api/me",
	"GET /api/status",
	"GET /api/library",
	"POST /api/media",
	"GET /api/media/{id}",
	"DELETE /api/media/{id}",
	"POST /api/media/{id}/seasons/{season}",
	"DELETE /api/media/{id}/seasons/{season}",
	"DELETE /api/media/{id}/request",
	"DELETE /api/media/{id}/seasons/{season}/request",
	"GET /api/profiles",
	"POST /api/media/{id}/seasons/{season}/cancel",
	"GET /api/items/{id}/subtitles",
	"GET /api/items/{id}/subtitles/search",
	"POST /api/items/{id}/subtitles",
	"POST /api/items/{id}/subtitles/find",
	"POST /api/media/{id}/subtitles/find",
	"GET /api/media/{id}/subtitles/job",
	"GET /api/find",
	"GET /api/frontpage",
	"GET /api/calendar",
	"GET /api/discover",
	"GET /api/history",
	"GET /api/downloads/{id}/stream",
	"/api/",
	"/",
}

// membersServer is a test server where people sign in with Jellyfin, with
// bob, a member, and alice, an admin, signed in.
func membersServer(t *testing.T) (s *server, h http.Handler, jf *fakeJF, bob, alice *client) {
	t.Helper()
	s, h, jf = newSeerrServerJF(t, "jfkey")
	setJellyfinSignIn(t, s, true)
	return s, h, jf, signIn(t, h, false), signIn(t, h, true)
}

// web sends a request to the web UI's API as its app does, with a JSON body.
func web(c *client, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != "" {
		r.AddCookie(&http.Cookie{Name: seerrCookie, Value: c.cookie})
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	return w
}

// webJSON is web, wanting a status, reading the answer into out.
func webJSON(t *testing.T, c *client, method, path, body string, want int, out any) {
	t.Helper()
	w := web(c, method, path, body)
	if w.Code != want {
		t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

// Every endpoint says who may use it, members only those meant for them,
// and the server holds them to it.
func TestRouteRights(t *testing.T) {
	s, _, _, bob, alice := membersServer(t)
	routes := s.apiRoutes()
	var members []string
	seen := map[string]bool{}
	for _, rt := range routes {
		if seen[rt.pattern] {
			t.Errorf("%s twice", rt.pattern)
		}
		seen[rt.pattern] = true
		switch rt.access {
		case forMembers:
			members = append(members, rt.pattern)
		case forAdmins:
		default:
			t.Errorf("%s says nothing of who may use it", rt.pattern)
		}
	}
	slices.Sort(members)
	want := slices.Clone(memberEndpoints)
	slices.Sort(want)
	if !slices.Equal(members, want) {
		t.Errorf("members may use\n%v\nwant\n%v", members, want)
	}

	refused := `{"error":"` + errAdminsOnly.Error() + `"}`
	for _, rt := range routes {
		method, path, ok := strings.Cut(rt.pattern, " ")
		if !ok {
			method, path = "GET", rt.pattern
		}
		path = strings.NewReplacer("{id}", "999", "{season}", "1", "{file}", "x.srt").Replace(path)
		w := web(bob, method, path, "")
		gotRefused := w.Code == 403 && strings.TrimSpace(w.Body.String()) == refused
		if rt.access == forAdmins && !gotRefused {
			t.Errorf("member %s: %d %s", rt.pattern, w.Code, w.Body)
		}
		if rt.access == forMembers && gotRefused {
			t.Errorf("member refused %s", rt.pattern)
		}
		// Admins are refused nothing. Only what changes nothing is tried.
		if method == "GET" && !strings.HasPrefix(path, "/api/debug/") {
			if w := web(alice, method, path, ""); w.Code == 403 {
				t.Errorf("admin %s: %d %s", rt.pattern, w.Code, w.Body)
			}
		}
	}
	// A method an endpoint lacks is no way round it.
	if w := web(bob, "PATCH", "/api/settings", ""); w.Code != 403 && w.Code != 404 {
		t.Errorf("PATCH settings: %d", w.Code)
	}
}

func TestMe(t *testing.T) {
	s, h, _, bob, alice := membersServer(t)
	var me meView
	webJSON(t, bob, "GET", "/api/me", "", 200, &me)
	if me.ID != sessionUser(t, s, bob).ID || me.Name != "bob" || me.Admin || me.Via != "jellyfin" || me.Space == nil {
		t.Errorf("bob: %+v", me)
	}
	webJSON(t, alice, "GET", "/api/me", "", 200, &me)
	if me.ID != sessionUser(t, s, alice).ID || me.Name != "alice" || !me.Admin || me.Space == nil || me.Space.Limit != 0 {
		t.Errorf("alice: %+v", me)
	}
	me = meView{}
	json.Unmarshal(do(h, "GET", "/api/me", "", "hunter2").Body.Bytes(), &me)
	if me.ID != store.Owner || !me.Admin || me.Via != "password" || me.Space != nil {
		t.Errorf("password: %+v", me)
	}
}

// sparseFile makes a file that says it takes size bytes.
func sparseFile(t *testing.T, path string, size int64) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(size)
	f.Close()
}

func TestMemberAsksInWebUI(t *testing.T) {
	s, h, _, bob, _ := membersServer(t)
	bobID := sessionUser(t, s, bob).ID

	// The movie, in the default profile whatever he says, as his own.
	var added struct{ ID int64 }
	webJSON(t, bob, "POST", "/api/media", `{"kind":"movie","tmdbId":603,"wantAll":true,"profile":"4k"}`, 200, &added)
	m, _ := s.st.Media(added.ID)
	if m.Profile != "" && m.Profile != s.conf.Get().Profiles[0].ID {
		t.Errorf("profile %q", m.Profile)
	}
	reqs, _ := s.st.Requesters()
	if who := reqs.Of(m.ID, 0); !slices.Equal(who, []int64{bobID}) {
		t.Errorf("movie asked for by %v", who)
	}
	if last, _ := s.st.LastRequests(bobID); last[m.ID].IsZero() {
		t.Error("the request is not logged")
	}
	if w := web(bob, "POST", "/api/media", `{"kind":"movie","tmdbId":603,"wantAll":true}`); w.Code != 409 {
		t.Errorf("again: %d %s", w.Code, w.Body)
	}

	// A show's seasons, as listed; without any, he is asked to choose.
	if w := web(bob, "POST", "/api/media", `{"kind":"show","tmdbId":100}`); w.Code != 400 {
		t.Errorf("no seasons: %d %s", w.Code, w.Body)
	}
	webJSON(t, bob, "POST", "/api/media", `{"kind":"show","tmdbId":100,"seasons":[1]}`, 200, &added)
	show := added.ID
	items, _ := s.st.Items(show)
	for _, it := range items {
		if want := it.Season == 1; (it.State == store.Wanted) != want {
			t.Errorf("after asking for season 1: %+v", it)
		}
	}

	// At his limit, he can ask for nothing more, by either way in.
	sparseFile(t, filepath.Join(s.conf.Get().MoviesDir, "m.mkv"), 2<<30)
	movieItems, _ := s.st.Items(m.ID)
	s.st.SetImported(movieItems[0].ID, filepath.Join(s.conf.Get().MoviesDir, "m.mkv"))
	if w := do(h, "PUT", "/api/users/"+strconv.FormatInt(bobID, 10), `{"spaceGB":1}`, "hunter2"); w.Code != 204 {
		t.Fatalf("setting the limit: %d %s", w.Code, w.Body)
	}
	path := "/api/media/" + strconv.FormatInt(show, 10) + "/seasons/2"
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/media", `{"kind":"show","tmdbId":200,"wantAll":true}`},
		{"POST", path, `{"want":true}`},
	} {
		w := web(bob, c.method, c.path, c.body)
		if w.Code != 403 || !strings.Contains(w.Body.String(), spaceFull) {
			t.Errorf("%s %s when full: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	var me meView
	webJSON(t, bob, "GET", "/api/me", "", 200, &me)
	if me.Space.Used != 2<<30 || me.Space.Limit != 1<<30 {
		t.Errorf("space: %+v", me.Space)
	}

	// With room, a season of the show is his too.
	do(h, "PUT", "/api/users/"+strconv.FormatInt(bobID, 10), `{"spaceGB":null}`, "hunter2")
	webJSON(t, bob, "POST", path, `{"want":true}`, 204, nil)
	reqs, _ = s.st.Requesters()
	if who := reqs.Of(show, 2); !slices.Equal(who, []int64{bobID}) {
		t.Errorf("season 2 asked for by %v", who)
	}
	if w := web(bob, "POST", path, `{"want":true}`); w.Code != 409 {
		t.Errorf("season 2 again: %d %s", w.Code, w.Body)
	}
	// Single episodes, other profiles and upgrades are for admins.
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/items/" + strconv.FormatInt(items[0].ID, 10), `{"want":true}`},
		{"PUT", "/api/media/" + strconv.FormatInt(show, 10) + "/profile", `{"profile":"4k"}`},
		{"POST", "/api/media/" + strconv.FormatInt(show, 10) + "/upgrade", ""},
	} {
		if w := web(bob, c.method, c.path, c.body); w.Code != 403 {
			t.Errorf("%s %s: %d", c.method, c.path, w.Code)
		}
	}
}

func TestMemberRemovesInWebUI(t *testing.T) {
	s, h, jf, bob, alice := membersServer(t)
	var added struct{ ID int64 }

	// What only he asked for he may remove, files and all.
	webJSON(t, bob, "POST", "/api/media", `{"kind":"movie","tmdbId":603,"wantAll":true}`, 200, &added)
	file := filepath.Join(s.conf.Get().MoviesDir, "m.mkv")
	sparseFile(t, file, 1000)
	items, _ := s.st.Items(added.ID)
	s.st.SetImported(items[0].ID, file)
	webJSON(t, bob, "DELETE", "/api/media/"+strconv.FormatInt(added.ID, 10), "", 204, nil)
	if _, err := s.st.Media(added.ID); err == nil {
		t.Error("still in the library")
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("its file is still there")
	}

	// Of a show alice wants more of, his season but not hers, nor the show.
	webJSON(t, bob, "POST", "/api/media", `{"kind":"show","tmdbId":100,"seasons":[1]}`, 200, &added)
	show := "/api/media/" + strconv.FormatInt(added.ID, 10)
	webJSON(t, alice, "POST", show+"/seasons/2", `{"want":true}`, 204, nil)
	for _, c := range []struct{ method, path, body string }{
		{"DELETE", show, ""},
		{"DELETE", show + "/seasons/2", ""},
		{"POST", show + "/seasons/2/cancel", ""},
		{"POST", show + "/seasons/2", `{"want":false}`},
	} {
		if w := web(bob, c.method, c.path, c.body); w.Code != 403 || strings.Contains(w.Body.String(), errAdminsOnly.Error()) {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	// Deleting files is for admins, also his own.
	for _, p := range []string{show + "/files", show + "/seasons/1/files"} {
		if w := web(bob, "DELETE", p, ""); w.Code != 403 {
			t.Errorf("DELETE %s: %d", p, w.Code)
		}
	}
	// Removing asks Jellyfin first.
	jf.setDown(true)
	if w := web(bob, "DELETE", show+"/seasons/1", ""); w.Code != 503 {
		t.Errorf("with Jellyfin down: %d %s", w.Code, w.Body)
	}
	jf.setDown(false)
	// His season he may stop, and ask for again, and remove.
	webJSON(t, bob, "POST", show+"/seasons/1/cancel", "", 204, nil)
	items, _ = s.st.Items(added.ID)
	for _, it := range items {
		if it.Season == 1 && it.State != store.Ignored {
			t.Errorf("after cancelling season 1: %+v", it)
		}
	}
	webJSON(t, bob, "POST", show+"/seasons/1", `{"want":true}`, 204, nil)
	webJSON(t, bob, "DELETE", show+"/seasons/1", "", 204, nil)
	reqs, _ := s.st.Requesters()
	if reqs.Asked(added.ID, sessionUser(t, s, bob).ID) {
		t.Error("bob still asked for the show")
	}
	// Admins remove anything, also with the password.
	webJSON(t, alice, "DELETE", show+"/seasons/2", "", 204, nil)
	if _, err := s.st.Media(added.ID); err == nil {
		t.Error("a show with nothing left is still in the library")
	}
	if w := do(h, "POST", "/api/media", `{"kind":"show","tmdbId":100,"wantAll":true}`, "hunter2"); w.Code != 200 {
		t.Fatalf("owner adds: %d %s", w.Code, w.Body)
	}
	id := s.st.MediaByTMDB("show", 100)
	if w := do(h, "DELETE", "/api/media/"+strconv.FormatInt(id, 10)+"/seasons/1", "", "hunter2"); w.Code != 204 {
		items, _ := s.st.Items(id)
		t.Errorf("owner removes a season: %d %s %+v", w.Code, w.Body, items)
	}
}

// libraryEntry is a title as GET /api/library lists it.
type libraryEntry struct {
	ID int64
	yoursView
}

func libraryOf(t *testing.T, c *client) map[int64]libraryEntry {
	t.Helper()
	var l []libraryEntry
	webJSON(t, c, "GET", "/api/library", "", 200, &l)
	out := map[int64]libraryEntry{}
	for _, e := range l {
		out[e.ID] = e
	}
	return out
}

// Admins signed in with Jellyfin ask as themselves; the password, as the
// owner. The library says whose each title is.
func TestYoursInLibrary(t *testing.T) {
	s, h, _, bob, alice := membersServer(t)
	aliceID, bobID := sessionUser(t, s, alice).ID, sessionUser(t, s, bob).ID

	var added struct{ ID int64 }
	webJSON(t, alice, "POST", "/api/media", `{"kind":"movie","tmdbId":603,"wantAll":true}`, 200, &added)
	movie := added.ID
	reqs, _ := s.st.Requesters()
	if who := reqs.Of(movie, 0); !slices.Equal(who, []int64{aliceID}) {
		t.Errorf("alice's movie asked for by %v", who)
	}
	if last, _ := s.st.LastRequests(aliceID); last[movie].IsZero() {
		t.Error("alice's request is not logged")
	}
	if w := do(h, "POST", "/api/media", `{"kind":"show","tmdbId":100,"wantAll":false}`, "hunter2"); w.Code != 200 {
		t.Fatalf("owner adds: %d %s", w.Code, w.Body)
	}
	show := s.st.MediaByTMDB("show", 100)
	webJSON(t, bob, "POST", "/api/media/"+strconv.FormatInt(show, 10)+"/seasons/1", `{"want":true}`, 204, nil)
	webJSON(t, alice, "POST", "/api/media/"+strconv.FormatInt(show, 10)+"/seasons/2", `{"want":true}`, 204, nil)
	reqs, _ = s.st.Requesters()
	if who := reqs.Of(show, 2); !slices.Contains(who, aliceID) {
		t.Errorf("season 2 asked for by %v", who)
	}

	// Alice: the movie, and season 2 of the show; she may remove anything,
	// and sees who asked.
	l := libraryOf(t, alice)
	if e := l[movie]; !e.Mine || !e.CanRemove || len(e.RequestedBy) != 1 || e.RequestedBy[0] != (requesterView{aliceID, "alice"}) {
		t.Errorf("alice's movie: %+v", e)
	}
	if e := l[show]; !e.Mine || !slices.Equal(e.MySeasons, []int{2}) || !slices.Equal(e.RemovableSeasons, []int{1, 2}) || len(e.RequestedBy) != 3 {
		t.Errorf("show for alice: %+v", e)
	}
	// The password: what the owner added.
	var owner []libraryEntry
	json.Unmarshal(do(h, "GET", "/api/library", "", "hunter2").Body.Bytes(), &owner)
	for _, e := range owner {
		if e.Mine != (e.ID == show) {
			t.Errorf("owner's: %+v", e)
		}
	}
	// Bob: his season of the owner's show, which, the owner wanting all of
	// it, he may not remove; and not who else asked.
	l = libraryOf(t, bob)
	if e := l[movie]; e.Mine || e.CanRemove || len(e.MySeasons) != 0 || e.RequestedBy != nil {
		t.Errorf("alice's movie for bob: %+v", e)
	}
	if e := l[show]; !e.Mine || e.CanRemove || !slices.Equal(e.MySeasons, []int{1}) || len(e.RemovableSeasons) != 0 || e.RequestedBy != nil {
		t.Errorf("show for bob: %+v", e)
	}
	// What he alone asked for he may remove, by the season too.
	webJSON(t, bob, "POST", "/api/media", `{"kind":"show","tmdbId":200,"seasons":[1]}`, 200, &added)
	l = libraryOf(t, bob)
	if e := l[added.ID]; !e.Mine || !e.CanRemove || !slices.Equal(e.MySeasons, []int{1}) || !slices.Equal(e.RemovableSeasons, []int{1}) {
		t.Errorf("bob's own show: %+v", e)
	}
	var detail struct{ yoursView }
	webJSON(t, bob, "GET", "/api/media/"+strconv.FormatInt(added.ID, 10), "", 200, &detail)
	if !detail.Mine || !detail.CanRemove || !slices.Equal(detail.RemovableSeasons, []int{1}) || detail.RequestedBy != nil {
		t.Errorf("his show's page for bob: %+v", detail)
	}
	if e := libraryOf(t, alice)[added.ID]; e.Mine || !e.CanRemove || len(e.RequestedBy) != 1 || e.RequestedBy[0] != (requesterView{bobID, "bob"}) {
		t.Errorf("bob's show for alice: %+v", e)
	}

	// Admins have no space limit, whatever is set.
	sparseFile(t, filepath.Join(s.conf.Get().MoviesDir, "m.mkv"), 2<<30)
	items, _ := s.st.Items(movie)
	s.st.SetImported(items[0].ID, filepath.Join(s.conf.Get().MoviesDir, "m.mkv"))
	do(h, "PUT", "/api/users/"+strconv.FormatInt(aliceID, 10), `{"spaceGB":1}`, "hunter2")
	webJSON(t, alice, "POST", "/api/media", `{"kind":"show","tmdbId":200,"wantAll":true}`, 200, &added)
	var me meView
	webJSON(t, alice, "GET", "/api/me", "", 200, &me)
	if me.Space.Used != 2<<30 || me.Space.Limit != 0 {
		t.Errorf("alice's space: %+v", me.Space)
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"":                                       "",
		"No acceptable release":                  "No acceptable release",
		"Get http://prowlarr:9696/api?apikey=s3": "Get (address)",
		"rel: open /media/movies/X (1999)/x.mkv: permission denied": "rel: open X (1999)/x.mkv: permission denied",
		"/downloads/rel.mkv":             "rel.mkv",
		"copying to /tv/Show/S01E01.mkv": "copying to S01E01.mkv",
	} {
		if got := redact(in); got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
}

// Members see neither the log, nor where files are, nor addresses with
// their keys, nor who asked for what.
func TestMemberRedaction(t *testing.T) {
	s, _, _, bob, alice := membersServer(t)
	var added struct{ ID int64 }
	webJSON(t, alice, "POST", "/api/media", `{"kind":"movie","tmdbId":603,"wantAll":true}`, 200, &added)
	file := filepath.Join(s.conf.Get().MoviesDir, "The Matrix (1999)", "The Matrix (1999).mkv")
	sparseFile(t, file, 1000)
	items, _ := s.st.Items(added.ID)
	s.st.SetImported(items[0].ID, file)
	s.record(store.EventImported, added.ID, "The Matrix", file)
	s.record(store.EventFailed, added.ID, "The Matrix", "rel: Get https://indexer.example/api?apikey=SECRET: refused")
	s.run.Logf("a line of the log, at %s", file)

	var st struct {
		Status struct {
			Log []string
			VPN string
		}
	}
	webJSON(t, bob, "GET", "/api/status", "", 200, &st)
	if len(st.Status.Log) != 0 {
		t.Errorf("bob's status has the log: %v", st.Status.Log)
	}
	webJSON(t, alice, "GET", "/api/status", "", 200, &st)
	if len(st.Status.Log) == 0 {
		t.Error("alice's status has no log")
	}

	var detail struct{ Movie itemView }
	webJSON(t, bob, "GET", "/api/media/"+strconv.FormatInt(added.ID, 10), "", 200, &detail)
	if detail.Movie.Path != "The Matrix (1999).mkv" {
		t.Errorf("bob sees the path %q", detail.Movie.Path)
	}
	webJSON(t, alice, "GET", "/api/media/"+strconv.FormatInt(added.ID, 10), "", 200, &detail)
	if detail.Movie.Path != file {
		t.Errorf("alice sees the path %q", detail.Movie.Path)
	}

	var history struct{ Events []store.Event }
	webJSON(t, bob, "GET", "/api/history", "", 200, &history)
	body, _ := json.Marshal(history)
	for _, secret := range []string{"SECRET", s.conf.Get().MoviesDir, "alice"} {
		if strings.Contains(string(body), secret) {
			t.Errorf("bob's history has %q: %s", secret, body)
		}
	}
	for _, e := range history.Events {
		if e.Event == store.EventImported && e.Detail != "The Matrix (1999).mkv" {
			t.Errorf("imported: %+v", e)
		}
	}
	webJSON(t, alice, "GET", "/api/history", "", 200, &history)
	body, _ = json.Marshal(history)
	if !strings.Contains(string(body), "SECRET") || !strings.Contains(string(body), "added by alice") {
		t.Errorf("alice's history: %s", body)
	}
}

// A member may withdraw from what others want too: their request goes, at
// once from their space, and the files and wanting stay for the others.
// What only they asked for they remove instead, and withdrawing refuses it.
func TestMemberWithdraws(t *testing.T) {
	s, h, _, bob, alice := membersServer(t)
	aliceID, bobID := sessionUser(t, s, alice).ID, sessionUser(t, s, bob).ID

	// Bob asks for seasons 1 and 2; alice wants season 2 too.
	var added struct{ ID int64 }
	webJSON(t, bob, "POST", "/api/media", `{"kind":"show","tmdbId":100,"seasons":[1,2]}`, 200, &added)
	id := added.ID
	show := "/api/media/" + strconv.FormatInt(id, 10)
	webJSON(t, alice, "POST", show+"/seasons/2", `{"want":true}`, 204, nil)
	e := libraryOf(t, bob)[id]
	if e.CanRemove || e.CanWithdraw || !slices.Equal(e.RemovableSeasons, []int{1}) || !slices.Equal(e.WithdrawableSeasons, []int{2}) {
		t.Errorf("show for bob: %+v", e)
	}

	// A file of season 2 in the library counts towards his space.
	items, _ := s.st.Items(id)
	var s2 store.Item
	for _, it := range items {
		if it.Season == 2 && it.Episode == 1 {
			s2 = it
		}
	}
	file := filepath.Join(s.conf.Get().TVDir, "Show", "S02E01.mkv")
	sparseFile(t, file, 3000)
	s.st.SetImported(s2.ID, file)
	s.space.Changed()
	var me meView
	webJSON(t, bob, "GET", "/api/me", "", 200, &me)
	if me.Space.Used != 3000 {
		t.Fatalf("bob's space before: %+v", me.Space)
	}

	// Not what is his alone, by the season or the whole show.
	for _, p := range []string{show + "/seasons/1/request", show + "/request"} {
		if w := web(bob, "DELETE", p, ""); w.Code != 409 {
			t.Errorf("DELETE %s: %d %s", p, w.Code, w.Body)
		}
	}
	// Season 2 he may: nothing is deleted, nothing stops being wanted, and
	// his space is reckoned again at once.
	var done withdrawnView
	webJSON(t, bob, "DELETE", show+"/seasons/2/request", "", 200, &done)
	if done.Done != "withdrawn" {
		t.Errorf("answer: %+v", done)
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the file went: %v", err)
	}
	items, _ = s.st.Items(id)
	for _, it := range items {
		if it.Season == 2 && it.State == store.Ignored {
			t.Errorf("season 2 no longer wanted: %+v", it)
		}
	}
	reqs, _ := s.st.Requesters()
	if who := reqs.Of(id, 2); !slices.Equal(who, []int64{aliceID}) {
		t.Errorf("season 2 asked for by %v", who)
	}
	webJSON(t, bob, "GET", "/api/me", "", 200, &me)
	if me.Space.Used != 0 {
		t.Errorf("bob's space after: %+v", me.Space)
	}
	if e := libraryOf(t, bob)[id]; !slices.Equal(e.MySeasons, []int{1}) || len(e.WithdrawableSeasons) != 0 || e.CanRemove || e.CanWithdraw {
		t.Errorf("show for bob after: %+v", e)
	}
	// Again, there is nothing of his to withdraw.
	if w := web(bob, "DELETE", show+"/seasons/2/request", ""); w.Code != 409 {
		t.Errorf("again: %d %s", w.Code, w.Body)
	}
	// The history says so, without saying who to members.
	var history struct{ Events []store.Event }
	webJSON(t, alice, "GET", "/api/history?events=withdrawn", "", 200, &history)
	if len(history.Events) != 1 || history.Events[0].Title != "Show season 2" || !strings.Contains(history.Events[0].Detail, "bob") {
		t.Errorf("alice's history: %+v", history.Events)
	}
	history.Events = nil
	webJSON(t, bob, "GET", "/api/history?events=withdrawn", "", 200, &history)
	if len(history.Events) != 1 || history.Events[0].Detail != "" {
		t.Errorf("bob's history: %+v", history.Events)
	}

	// Of the owner's show, which asks for all of it, his seasons go and
	// the owner's request stays.
	if w := do(h, "POST", "/api/media", `{"kind":"show","tmdbId":200,"wantAll":true}`, "hunter2"); w.Code != 200 {
		t.Fatalf("owner adds: %d %s", w.Code, w.Body)
	}
	anime := s.st.MediaByTMDB("show", 200)
	s.st.AddSeasonRequests(anime, bobID, []int{1, 2})
	webJSON(t, bob, "DELETE", "/api/media/"+strconv.FormatInt(anime, 10)+"/request", "", 200, nil)
	reqs, _ = s.st.Requesters()
	if reqs.Asked(anime, bobID) || !slices.Equal(reqs.Of(anime, 1), []int64{store.Owner}) {
		t.Errorf("after withdrawing from all of it: %v", reqs[anime])
	}

	// A request for a whole title is split: the season goes, the others
	// stay his.
	s.st.AddSeasonRequests(id, bobID, []int{store.WholeTitle})
	s.st.AddSeasonRequests(id, aliceID, []int{1})
	webJSON(t, bob, "DELETE", show+"/seasons/1/request", "", 200, nil)
	reqs, _ = s.st.Requesters()
	if !slices.Equal(reqs.Of(id, 1), []int64{aliceID}) || !slices.Contains(reqs.Of(id, 2), bobID) {
		t.Errorf("after withdrawing season 1 of a whole request: %v", reqs[id])
	}

	// A movie he asked for that alice wants too, by the Seerr API as well.
	webJSON(t, bob, "POST", "/api/media", `{"kind":"movie","tmdbId":603,"wantAll":true}`, 200, &added)
	movie := strconv.FormatInt(added.ID, 10)
	bob.json("DELETE", "/api/v1/request/"+movie, "", 403, nil)
	webJSON(t, alice, "POST", "/api/media", `{"kind":"movie","tmdbId":603,"wantAll":true}`, 200, nil)
	if e := libraryOf(t, bob)[added.ID]; e.CanRemove || !e.CanWithdraw {
		t.Errorf("shared movie for bob: %+v", e)
	}
	bob.json("DELETE", "/api/v1/request/"+movie, "", 204, nil)
	reqs, _ = s.st.Requesters()
	if reqs.Asked(added.ID, bobID) || !reqs.Asked(added.ID, aliceID) {
		t.Errorf("movie after bob withdrew: %v", reqs[added.ID])
	}
	if _, err := s.st.Media(added.ID); err != nil {
		t.Error("the movie went from the library")
	}
}

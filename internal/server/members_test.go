package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/jellyfin"
	"unified/internal/space"
	"unified/internal/store"
)

// The sign-in page and the files it loads open without the web UI's
// password; the app and its API do not. Links to the requests page, which
// the app took over, go to the sign-in page.
func TestSignInPageOpen(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	for path, want := range map[string]int{
		"/signin/":              200,
		"/signin":               301,
		"/requests":             301,
		"/requests/":            301,
		"/requests/index.html":  301,
		"/requests/assets/a.js": 301,
		"/assets/app.js":        200,
		"/assets/":              404,
		"/":                     302,
		"/api/library":          401,
	} {
		if got := do(h, "GET", path, "", "").Code; got != want {
			t.Errorf("GET %s: %d, want %d", path, got, want)
		}
	}
	if body := do(h, "GET", "/signin/", "", "").Body.String(); !strings.Contains(body, "<title>Sign in</title>") {
		t.Errorf("sign-in page: %s", body)
	}
	for path, want := range map[string]string{
		"/requests":             "signin/",
		"/requests/":            "../signin/",
		"/requests/index.html":  "../signin/",
		"/requests/assets/a.js": "../../signin/",
	} {
		if got := do(h, "GET", path, "", "").Header().Get("Location"); got != want {
			t.Errorf("GET %s goes to %q, want %q", path, got, want)
		}
	}
	// The password page points there only while requests are on.
	s.conf.Update(func(c *config.Settings) error { c.JellyfinURL = ""; return nil })
	if body := do(h, "GET", "/auth/password", "", "").Body.String(); strings.Contains(body, "signin/") {
		t.Errorf("password page links to the sign-in page without Jellyfin: %s", body)
	}
	_, h = newSeerrServer(t)
	if body := do(h, "GET", "/auth/password", "", "").Body.String(); !strings.Contains(body, `href="../signin/"`) {
		t.Errorf("password page doesn't link to the sign-in page: %s", body)
	}
}

// With the password as the way in, people who sign in with Jellyfin on the
// sign-in page use the web UI as members, admins in Jellyfin too; the
// password still signs in as the owner.
func TestMembersBesidePassword(t *testing.T) {
	s, h, _ := newSeerrServerJF(t, "jfkey")
	bob, alice := signIn(t, h, false), signIn(t, h, true)
	anon := &client{t: t, h: h}
	var o struct{ Front, OIDC, Password, OwnerSSO bool }
	anon.json("GET", "/api/v1/unified/signin", "", 200, &o)
	if o.Front || o.OIDC || !o.Password || o.OwnerSSO {
		t.Errorf("sign-in options: %+v", o)
	}

	for _, c := range []*client{bob, alice} {
		var me meView
		webJSON(t, c, "GET", "/api/me", "", 200, &me)
		if me.Admin || me.Via != viaJellyfin || me.ID != sessionUser(t, s, c).ID {
			t.Errorf("me: %+v", me)
		}
		if w := web(c, "GET", "/api/library", ""); w.Code != 200 {
			t.Errorf("library: %d", w.Code)
		}
		if w := web(c, "GET", "/api/settings", ""); w.Code != 403 {
			t.Errorf("settings: %d", w.Code)
		}
		if w := c.do("GET", "/", ""); w.Code != 200 {
			t.Errorf("app: %d %q", w.Code, w.Header().Get("Location"))
		}
	}
	var me meView
	json.Unmarshal(do(h, "GET", "/api/me", "", "hunter2").Body.Bytes(), &me)
	if !me.Admin || me.ID != store.Owner {
		t.Errorf("password: %+v", me)
	}
	// Without a sign-in, the owner's.
	if w := anon.do("GET", "/", ""); w.Code != 302 || w.Header().Get("Location") != "auth/password" {
		t.Errorf("app before signing in: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := anon.do("GET", "/api/library", ""); w.Code != 401 || w.Header().Get("X-Unified-Login") != "password" {
		t.Errorf("API before signing in: %d %q", w.Code, w.Header().Get("X-Unified-Login"))
	}
	// Without Jellyfin there are no members.
	s.conf.Update(func(c *config.Settings) error { c.JellyfinURL = ""; return nil })
	if w := web(bob, "GET", "/api/library", ""); w.Code != 401 {
		t.Errorf("without Jellyfin: %d", w.Code)
	}
}

func TestMemberRemove(t *testing.T) {
	s, h, jf, bob, alice := membersServer(t)
	remove := func(c *client, id int64, want int) {
		t.Helper()
		webJSON(t, c, "DELETE", "/api/media/"+strconv.FormatInt(id, 10), "", want, nil)
	}
	canRemove := func(c *client, id int64) bool { return libraryOf(t, c)[id].CanRemove }

	// What bob's request brought in, bob may remove, files and all.
	var movie seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &movie)
	items, _ := s.st.Items(movie.ID)
	file := filepath.Join(s.conf.Get().MoviesDir, "m.mkv")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("x"), 0o644)
	s.st.SetImported(items[0].ID, file)
	if !canRemove(bob, movie.ID) {
		t.Error("bob may not remove his own request")
	}
	remove(bob, movie.ID, 204)
	if _, err := s.st.Media(movie.ID); err == nil {
		t.Error("still in the library")
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("its file is still there")
	}
	remove(bob, movie.ID, 404)

	// Once someone else asks for some of it too, it is no longer his alone.
	var show seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 201, &show)
	alice.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[2]}`, 201, nil)
	if canRemove(bob, show.ID) {
		t.Error("bob may remove a show alice asked for too")
	}
	remove(bob, show.ID, 403)
	// Jellyfin admins may remove anything.
	if !canRemove(alice, show.ID) {
		t.Error("alice may not remove as an admin")
	}
	remove(alice, show.ID, 204)

	// What the owner added, or wanted more of, is not his.
	if w := do(h, "POST", "/api/media", `{"kind":"movie","tmdbId":603}`, "hunter2"); w.Code != 200 {
		t.Fatalf("owner adds: %d %s", w.Code, w.Body)
	}
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &movie)
	remove(bob, movie.ID, 403)
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 201, &show)
	if !canRemove(bob, show.ID) {
		t.Fatal("bob may not remove the show he asked for again")
	}
	if w := do(h, "POST", "/api/media/"+strconv.FormatInt(show.ID, 10)+"/seasons/2", `{"want":true}`, "hunter2"); w.Code != 204 {
		t.Fatalf("owner wants season 2: %d %s", w.Code, w.Body)
	}
	remove(bob, show.ID, 403)

	// A removal asks Jellyfin first, however recently it did; without its
	// answer nothing goes.
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":200,"seasons":"all"}`, 201, &show)
	jf.setDown(true)
	remove(bob, show.ID, 503)
	jf.setDown(false)
	jf.set("bob", func(u *fakeJFUser) { u.disabled = true })
	remove(bob, show.ID, 401)
	if _, err := s.st.Media(show.ID); err != nil {
		t.Error("removed though Jellyfin said no")
	}
}

func TestMemberSeasons(t *testing.T) {
	s, h, _, bob, _ := membersServer(t)
	var show seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 201, &show)
	path := "/api/media/" + strconv.FormatInt(show.ID, 10) + "/seasons/"

	// The owner wants season 2 as well: bob's season 1 stays his to remove,
	// season 2 and the whole show are not.
	if w := do(h, "POST", path+"2", `{"want":true}`, "hunter2"); w.Code != 204 {
		t.Fatalf("owner wants season 2: %d %s", w.Code, w.Body)
	}
	e := libraryOf(t, bob)[show.ID]
	if e.CanRemove || !slices.Equal(e.MySeasons, []int{1}) || !slices.Equal(e.RemovableSeasons, []int{1}) {
		t.Errorf("bob's seasons: %+v", e)
	}
	webJSON(t, bob, "DELETE", path+"2", "", 403, nil)

	// Removing season 1 deletes its files and stops wanting it.
	items, _ := s.st.Items(show.ID)
	file := filepath.Join(s.conf.Get().TVDir, "s1e1.mkv")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("x"), 0o644)
	for _, it := range items {
		if it.Season == 1 && it.Episode == 1 {
			s.st.SetImported(it.ID, file)
		}
	}
	webJSON(t, bob, "DELETE", path+"1", "", 204, nil)
	if _, err := os.Stat(file); err == nil {
		t.Error("the season's file is still there")
	}
	items, _ = s.st.Items(show.ID)
	for _, it := range items {
		if it.Season == 1 && (it.State != store.Ignored || it.Path != "") {
			t.Errorf("season 1 after removing it: %+v", it)
		}
	}
	if e := libraryOf(t, bob)[show.ID]; e.Mine || len(e.RemovableSeasons) != 0 {
		t.Errorf("after removing season 1: %+v", e)
	}
	webJSON(t, bob, "DELETE", path+"1", "", 404, nil)

	// He can ask for it again, once.
	webJSON(t, bob, "POST", path+"1", `{"want":true}`, 204, nil)
	webJSON(t, bob, "POST", path+"1", `{"want":true}`, 409, nil)
	webJSON(t, bob, "POST", path+"9", `{"want":true}`, 404, nil)
	if e := libraryOf(t, bob)[show.ID]; !e.Mine || !slices.Equal(e.MySeasons, []int{1}) || !slices.Equal(e.RemovableSeasons, []int{1}) {
		t.Errorf("season 1 asked for again: %+v", e)
	}
	// Season 2, which the owner wants, he can't get more of, nor remove.
	webJSON(t, bob, "POST", path+"2", `{"want":true}`, 409, nil)

	// A show of his alone goes from the library with its last season.
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":200,"seasons":"all"}`, 201, &show)
	webJSON(t, bob, "DELETE", "/api/media/"+strconv.FormatInt(show.ID, 10)+"/seasons/1", "", 204, nil)
	if _, err := s.st.Media(show.ID); err == nil {
		t.Error("a show with nothing left is still in the library")
	}
}

func TestMemberSpace(t *testing.T) {
	s, h, _, bob, alice := membersServer(t)
	bobID := sessionUser(t, s, bob).ID
	spaceNow := func() space.Use {
		t.Helper()
		var me meView
		webJSON(t, bob, "GET", "/api/me", "", 200, &me)
		return *me.Space
	}
	if got := spaceNow(); got != (space.Use{}) {
		t.Errorf("nothing asked for: %+v", got)
	}

	// Bob's movie arrives, 2 GB of it; a limit of 1 GB leaves him out of space.
	var movie seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &movie)
	file := filepath.Join(s.conf.Get().MoviesDir, "m.mkv")
	sparseFile(t, file, 2<<30)
	items, _ := s.st.Items(movie.ID)
	s.st.SetImported(items[0].ID, file)
	if w := do(h, "PUT", "/api/users/"+strconv.FormatInt(bobID, 10), `{"spaceGB":1}`, "hunter2"); w.Code != 204 {
		t.Fatalf("setting the limit: %d %s", w.Code, w.Body)
	}
	if got := spaceNow(); got.Used != 2<<30 || got.Limit != 1<<30 {
		t.Errorf("space: %+v", got)
	}

	// He can't ask for more, and what only he wants of it waits.
	var show seerrRequestOut
	alice.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 201, &show)
	w := bob.do("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[2]}`)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "out of space") {
		t.Errorf("request when full: %d %s", w.Code, w.Body)
	}
	w = web(bob, "POST", "/api/media/"+strconv.FormatInt(show.ID, 10)+"/seasons/2", `{"want":true}`)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "out of space") {
		t.Errorf("season when full: %d %s", w.Code, w.Body)
	}
	// With room again (no limit) he asks for all of alice's show. Season 1,
	// which alice wanted first, is his too: its files count for him. Full
	// again, his season 2 waits, but season 1 doesn't, as alice wants it.
	do(h, "PUT", "/api/users/"+strconv.FormatInt(bobID, 10), `{"spaceGB":null}`, "hunter2")
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":"all"}`, 201, nil)
	do(h, "PUT", "/api/users/"+strconv.FormatInt(bobID, 10), `{"spaceGB":1}`, "hunter2")
	items, _ = s.st.Items(show.ID)
	episode := filepath.Join(s.conf.Get().TVDir, "s1e1.mkv")
	os.MkdirAll(filepath.Dir(episode), 0o755)
	os.WriteFile(episode, make([]byte, 1000), 0o644)
	for _, it := range items {
		if it.Season == 1 && it.Episode == 1 {
			s.st.SetImported(it.ID, episode)
		}
	}
	if got := spaceNow(); got.Used != 2<<30+1000 {
		t.Errorf("with alice's season 1: %+v", got)
	}
	items, _ = s.st.Items(show.ID)
	for _, it := range items {
		why := s.space.Hold(it)
		switch {
		case it.Season == 2 && it.State == store.Wanted && why == "":
			t.Errorf("bob's season 2 doesn't wait: %+v", it)
		case it.Season == 1 && why != "":
			t.Errorf("alice's season 1 waits: %s", why)
		}
	}
	// The loop leaves its aired episode alone, and says why.
	var waiting store.Item
	for _, it := range items {
		if it.Season == 2 && it.Episode == 1 {
			waiting = it
		}
	}
	s.space.Changed()
	s.run.Wake()
	note := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if note = s.run.Searches()[waiting.ID].Note; strings.HasPrefix(note, "Waits until") {
			break
		}
	}
	if !strings.HasPrefix(note, "Waits until") {
		t.Errorf("the loop's note on a waiting episode: %q", note)
	}

	// Withdrawing from season 1, which alice wants, makes room for its
	// file; removing his movie for the rest, and season 2 goes ahead.
	webJSON(t, bob, "DELETE", "/api/media/"+strconv.FormatInt(show.ID, 10)+"/seasons/1/request", "", 200, nil)
	if got := spaceNow(); got.Used != 2<<30 {
		t.Errorf("after withdrawing: %+v", got)
	}
	webJSON(t, bob, "DELETE", "/api/media/"+strconv.FormatInt(movie.ID, 10), "", 204, nil)
	if got := spaceNow(); got.Used != 0 {
		t.Errorf("after removing: %+v", got)
	}
	for _, it := range items {
		if why := s.space.Hold(it); why != "" {
			t.Errorf("still waits after making room: %+v", it)
		}
	}

	// The owner sees what each person uses.
	var users []userView
	if err := json.Unmarshal(do(h, "GET", "/api/users", "", "hunter2").Body.Bytes(), &users); err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.ID == bobID && (u.SpaceGB == nil || *u.SpaceGB != 1 || u.SpaceUsed != 0) {
			t.Errorf("bob in the owner's list: %+v", u)
		}
	}
}

// The sign-in page signs in by picking someone, as Jellyfin's login screen
// does: who it shows, with their pictures, needs no sign-in.
func TestMemberPublicUsers(t *testing.T) {
	_, h := newSeerrServer(t)
	c := &client{t: t, h: h}
	var users []jellyfin.PublicUser
	c.json("GET", "/api/v1/unified/users", "", 200, &users)
	if len(users) != 2 || users[0].Name != "alice" || !users[0].HasImage || users[1].HasImage {
		t.Errorf("users: %+v", users)
	}
	w := c.do("GET", "/api/v1/unified/users/aaaa1111/image", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Body.String(), "picture") {
		t.Errorf("alice's picture: %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	// Not someone without one, nor someone hidden from the login screen.
	for _, id := range []string{"bbbb2222", "cccc3333", "..%2F..%2FSystem%2FInfo"} {
		if w := c.do("GET", "/api/v1/unified/users/"+id+"/image", ""); w.Code != 404 {
			t.Errorf("picture of %s: %d", id, w.Code)
		}
	}
}

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/jellyfin"
	"unified/internal/store"
)

type memberList struct {
	Mine, Others []memberTitle
}

// The requests page and the files it loads open without the web UI's
// password; the app and its API do not.
func TestRequestsPageOpen(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	for path, want := range map[string]int{
		"/requests/":     200,
		"/requests":      301,
		"/assets/app.js": 200,
		"/assets/":       404,
		"/":              302,
		"/api/library":   401,
	} {
		if got := do(h, "GET", path, "", "").Code; got != want {
			t.Errorf("GET %s: %d, want %d", path, got, want)
		}
	}
	if body := do(h, "GET", "/requests/", "", "").Body.String(); !strings.Contains(body, "<title>Requests</title>") {
		t.Errorf("requests page: %s", body)
	}
	// The password page points there only while requests are on.
	s.conf.Update(func(c *config.Config) error { c.JellyfinURL = ""; return nil })
	if body := do(h, "GET", "/auth/password", "", "").Body.String(); strings.Contains(body, "requests/") {
		t.Errorf("password page links to requests without Jellyfin: %s", body)
	}
	_, h = newSeerrServer(t)
	if body := do(h, "GET", "/auth/password", "", "").Body.String(); !strings.Contains(body, `href="../requests/"`) {
		t.Errorf("password page doesn't link to requests: %s", body)
	}
}

func TestMemberLibrary(t *testing.T) {
	s, h := newSeerrServer(t)
	bob := signIn(t, h, false)
	var l memberList
	bob.json("GET", "/api/v1/unified/library", "", 200, &l)
	if len(l.Mine)+len(l.Others) != 0 {
		t.Fatalf("empty library: %+v", l)
	}

	// The owner adds the movie; bob asks for the show.
	if w := do(h, "POST", "/api/media", `{"kind":"movie","tmdbId":603,"wantAll":true}`, "hunter2"); w.Code != 200 {
		t.Fatalf("owner adds: %d %s", w.Code, w.Body)
	}
	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 201, &req)
	bob.json("GET", "/api/v1/unified/library", "", 200, &l)
	if len(l.Mine) != 1 || l.Mine[0].TMDBID != 100 || l.Mine[0].State != "looking" || !l.Mine[0].CanRemove || l.Mine[0].Total != 2 {
		t.Errorf("mine: %+v", l.Mine)
	}
	if len(l.Others) != 1 || l.Others[0].TMDBID != 603 || l.Others[0].CanRemove {
		t.Errorf("others: %+v", l.Others)
	}

	// An episode in: partly there; both: ready.
	items, _ := s.st.Items(req.ID)
	var wanted []store.Item
	for _, it := range items {
		if it.State == store.Wanted {
			wanted = append(wanted, it)
		}
	}
	s.st.SetImported(wanted[0].ID, "/tv/1.mkv")
	bob.json("GET", "/api/v1/unified/library", "", 200, &l)
	if l.Mine[0].State != "partly" || l.Mine[0].Have != 1 {
		t.Errorf("one of two in: %+v", l.Mine[0])
	}
	s.st.SetImported(wanted[1].ID, "/tv/2.mkv")
	bob.json("GET", "/api/v1/unified/library", "", 200, &l)
	if l.Mine[0].State != "ready" || l.Mine[0].Have != 2 {
		t.Errorf("both in: %+v", l.Mine[0])
	}
}

func TestMemberRemove(t *testing.T) {
	s, h, jf := newSeerrServerJF(t, "jfkey")
	bob, alice := signIn(t, h, false), signIn(t, h, true)
	remove := func(c *client, id int64, want int) {
		t.Helper()
		c.json("DELETE", "/api/v1/unified/media/"+strconv.FormatInt(id, 10), "", want, nil)
	}
	canRemove := func(c *client, id int64) bool {
		var l memberList
		c.json("GET", "/api/v1/unified/library", "", 200, &l)
		for _, t := range append(l.Mine, l.Others...) {
			if t.ID == id {
				return t.CanRemove
			}
		}
		return false
	}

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

	// What the owner added, or wanted more of in the web UI, is not his.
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

// seasonOf finds a season of a title in what the requests page lists.
func seasonOf(t *testing.T, c *client, id int64, n int) (memberTitle, *memberSeason) {
	t.Helper()
	var l memberList
	c.json("GET", "/api/v1/unified/library", "", 200, &l)
	for _, m := range append(l.Mine, l.Others...) {
		if m.ID != id {
			continue
		}
		for i := range m.Seasons {
			if m.Seasons[i].Number == n {
				return m, &m.Seasons[i]
			}
		}
		return m, nil
	}
	t.Fatalf("title %d not listed", id)
	return memberTitle{}, nil
}

func TestMemberSeasons(t *testing.T) {
	s, h, _ := newSeerrServerJF(t, "jfkey")
	bob := signIn(t, h, false)
	var show seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 201, &show)
	path := "/api/v1/unified/media/" + strconv.FormatInt(show.ID, 10) + "/seasons/"

	// The owner wants season 2 as well: bob's season 1 stays his to remove,
	// season 2 and the whole show are not.
	if w := do(h, "POST", "/api/media/"+strconv.FormatInt(show.ID, 10)+"/seasons/2", `{"want":true}`, "hunter2"); w.Code != 204 {
		t.Fatalf("owner wants season 2: %d %s", w.Code, w.Body)
	}
	title, one := seasonOf(t, bob, show.ID, 1)
	_, two := seasonOf(t, bob, show.ID, 2)
	if one == nil || !one.Asked || !one.CanRemove || one.State != "looking" || one.Total != 2 {
		t.Errorf("season 1: %+v", one)
	}
	if two == nil || two.Asked || two.CanRemove {
		t.Errorf("season 2: %+v", two)
	}
	if title.CanRemove {
		t.Error("bob may remove the whole show")
	}
	bob.json("DELETE", path+"2", "", 403, nil)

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
	bob.json("DELETE", path+"1", "", 204, nil)
	if _, err := os.Stat(file); err == nil {
		t.Error("the season's file is still there")
	}
	items, _ = s.st.Items(show.ID)
	for _, it := range items {
		if it.Season == 1 && (it.State != store.Ignored || it.Path != "") {
			t.Errorf("season 1 after removing it: %+v", it)
		}
	}
	if _, s1 := seasonOf(t, bob, show.ID, 1); s1 == nil || s1.State != "" || s1.Asked || s1.CanRemove || s1.NotWanted != 2 {
		t.Errorf("season 1 after removing it: %+v", s1)
	}
	bob.json("DELETE", path+"1", "", 404, nil)

	// He can ask for it again from the show's seasons, once.
	bob.json("POST", path+"1", "", 204, nil)
	bob.json("POST", path+"1", "", 409, nil)
	bob.json("POST", path+"9", "", 404, nil)
	if _, s1 := seasonOf(t, bob, show.ID, 1); s1 == nil || s1.State != "looking" || !s1.Asked || !s1.CanRemove || s1.NotWanted != 0 {
		t.Errorf("season 1 asked for again: %+v", s1)
	}
	// Season 2, which the owner wants, he can't get more of, nor remove.
	bob.json("POST", path+"2", "", 409, nil)

	// A show of his alone goes from the library with its last season.
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":200,"seasons":"all"}`, 201, &show)
	path = "/api/v1/unified/media/" + strconv.FormatInt(show.ID, 10) + "/seasons/1"
	bob.json("DELETE", path, "", 204, nil)
	if _, err := s.st.Media(show.ID); err == nil {
		t.Error("a show with nothing left is still in the library")
	}
}

func TestMemberSpace(t *testing.T) {
	s, h := newSeerrServer(t)
	bob, alice := signIn(t, h, false), signIn(t, h, true)
	bobID := sessionUser(t, s, bob).ID
	space := func() spaceUse {
		var l struct{ Space spaceUse }
		bob.json("GET", "/api/v1/unified/library", "", 200, &l)
		return l.Space
	}
	if got := space(); got != (spaceUse{}) {
		t.Errorf("nothing asked for: %+v", got)
	}

	// Bob's movie arrives, 2 GB of it; a limit of 1 GB leaves him out of space.
	var movie seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &movie)
	file := filepath.Join(s.conf.Get().MoviesDir, "m.mkv")
	os.MkdirAll(filepath.Dir(file), 0o755)
	if f, err := os.Create(file); err == nil {
		f.Truncate(2 << 30) // sparse
		f.Close()
	}
	items, _ := s.st.Items(movie.ID)
	s.st.SetImported(items[0].ID, file)
	if w := do(h, "PUT", "/api/users/"+strconv.FormatInt(bobID, 10), `{"spaceGB":1}`, "hunter2"); w.Code != 204 {
		t.Fatalf("setting the limit: %d %s", w.Code, w.Body)
	}
	if got := space(); got.Used != 2<<30 || got.Limit != 1<<30 {
		t.Errorf("space: %+v", got)
	}

	// He can't ask for more, and what only he wants of it waits.
	var show seerrRequestOut
	alice.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 201, &show)
	w := bob.do("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[2]}`)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "out of space") {
		t.Errorf("request when full: %d %s", w.Code, w.Body)
	}
	w = bob.do("POST", "/api/v1/unified/media/"+strconv.FormatInt(show.ID, 10)+"/seasons/2", "")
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
	if got := space(); got.Used != 2<<30+1000 {
		t.Errorf("with alice's season 1: %+v", got)
	}
	items, _ = s.st.Items(show.ID)
	for _, it := range items {
		why := s.holdBack(it)
		switch {
		case it.Season == 2 && it.State == store.Wanted && why == "":
			t.Errorf("bob's season 2 doesn't wait: %+v", it)
		case it.Season == 1 && why != "":
			t.Errorf("alice's season 1 waits: %s", why)
		}
	}
	_, two := seasonOf(t, bob, show.ID, 2)
	if two == nil || !two.Paused {
		t.Errorf("season 2 not shown paused: %+v", two)
	}
	// The loop leaves its aired episode alone, and says why.
	var waiting store.Item
	for _, it := range items {
		if it.Season == 2 && it.Episode == 1 {
			waiting = it
		}
	}
	s.spaceChanged()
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

	// Removing his movie makes room, and season 2 goes ahead.
	bob.json("DELETE", "/api/v1/unified/media/"+strconv.FormatInt(movie.ID, 10), "", 204, nil)
	if got := space(); got.Used != 1000 {
		t.Errorf("after removing: %+v", got)
	}
	for _, it := range items {
		if why := s.holdBack(it); why != "" {
			t.Errorf("still waits after making room: %+v", it)
		}
	}

	// The owner sees what each person uses.
	var users []userView
	if err := json.Unmarshal(do(h, "GET", "/api/users", "", "hunter2").Body.Bytes(), &users); err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.ID == bobID && (u.SpaceGB == nil || *u.SpaceGB != 1 || u.SpaceUsed != 1000) {
			t.Errorf("bob in the owner's list: %+v", u)
		}
	}
}

// The requests page signs in by picking someone, as Jellyfin's login screen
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

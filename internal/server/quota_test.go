package server

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
	"unified/internal/store"

	"unified/internal/config"
)

type quotaOut struct {
	Days       int  `json:"days"`
	Limit      int  `json:"limit"`
	Used       int  `json:"used"`
	Remaining  *int `json:"remaining"`
	Restricted bool `json:"restricted"`
}

type quotasOut struct{ Movie, TV quotaOut }

// setDefaults gives everyone without limits of their own these.
func setDefaults(t *testing.T, s *server, r config.Requests) {
	t.Helper()
	if err := s.conf.Update(func(c *config.Config) error {
		c.Requests = r
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func userID(t *testing.T, c *client) int64 {
	t.Helper()
	var me struct{ ID int64 }
	c.json("GET", "/api/v1/auth/me", "", 200, &me)
	return me.ID
}

func TestQuotaMovieLimitAndWindow(t *testing.T) {
	s, h := newSeerrServer(t)
	setDefaults(t, s, config.Requests{MovieLimit: 1, MovieDays: 7, SeasonDays: 7})
	bob := signIn(t, h, false)
	id := userID(t, bob)

	// Used up by a movie requested within the window.
	if err := s.st.LogRequest(id, 1, "movie", 1, time.Now().Add(-6*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var msg struct{ Message string }
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 403, &msg)
	if msg.Message != "Movie Quota exceeded." {
		t.Errorf("message %q", msg.Message)
	}
	if s.st.MediaByTMDB("movie", 603) != 0 {
		t.Error("a refused request changed the library")
	}

	var q quotasOut
	bob.json("GET", "/api/v1/user/"+strconv.FormatInt(id, 10)+"/quota", "", 200, &q)
	if q.Movie.Limit != 1 || q.Movie.Used != 1 || q.Movie.Days != 7 || q.Movie.Remaining == nil || *q.Movie.Remaining != 0 || !q.Movie.Restricted {
		t.Errorf("movie quota: %+v", q.Movie)
	}
	if q.TV.Limit != 0 || q.TV.Used != 0 || q.TV.Restricted {
		t.Errorf("tv quota: %+v", q.TV)
	}

}

func TestQuotaWindowExpiry(t *testing.T) {
	s, h := newSeerrServer(t)
	setDefaults(t, s, config.Requests{MovieLimit: 1, MovieDays: 7, SeasonDays: 7})
	bob := signIn(t, h, false)
	id := userID(t, bob)

	// A request outside the window no longer counts.
	if err := s.st.LogRequest(id, 1, "movie", 1, time.Now().Add(-8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var q quotasOut
	bob.json("GET", "/api/v1/user/"+strconv.FormatInt(id, 10)+"/quota", "", 200, &q)
	if q.Movie.Used != 0 || q.Movie.Restricted {
		t.Errorf("movie quota: %+v", q.Movie)
	}
	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &req)
	if req.RequestedBy.DisplayName != "bob" || req.RequestedBy.ID != id {
		t.Errorf("requestedBy: %+v", req.RequestedBy)
	}
	bob.json("GET", "/api/v1/user/"+strconv.FormatInt(id, 10)+"/quota", "", 200, &q)
	if q.Movie.Used != 1 {
		t.Errorf("used after the request: %+v", q.Movie)
	}
	// It is shown as requested by bob when fetched too.
	var got seerrRequestOut
	bob.json("GET", "/api/v1/request/"+strconv.FormatInt(req.ID, 10), "", 200, &got)
	if got.RequestedBy.DisplayName != "bob" {
		t.Errorf("fetched requestedBy: %+v", got.RequestedBy)
	}
}

func TestQuotaSeasons(t *testing.T) {
	s, h := newSeerrServer(t)
	setDefaults(t, s, config.Requests{SeasonLimit: 1, SeasonDays: 7, MovieDays: 7})
	bob := signIn(t, h, false)
	id := userID(t, bob)

	// "all" would add two seasons, over the limit of one.
	var msg struct{ Message string }
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":"all"}`, 403, &msg)
	if msg.Message != "Series Quota exceeded." {
		t.Errorf("message %q", msg.Message)
	}
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1,2]}`, 403, nil)
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[2]}`, 201, nil)
	bob.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`, 403, nil)

	var q quotasOut
	bob.json("GET", "/api/v1/user/"+strconv.FormatInt(id, 10)+"/quota", "", 200, &q)
	if q.TV.Limit != 1 || q.TV.Used != 1 || !q.TV.Restricted {
		t.Errorf("tv quota: %+v", q.TV)
	}
}

func TestQuotaAdminUnlimited(t *testing.T) {
	s, h := newSeerrServer(t)
	setDefaults(t, s, config.Requests{MovieLimit: 1, SeasonLimit: 1, MovieDays: 7, SeasonDays: 7})
	alice := signIn(t, h, true)
	bob := signIn(t, h, false)
	bobID := userID(t, bob)

	alice.json("POST", "/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":"all"}`, 201, nil)
	var q quotasOut
	aliceID := userID(t, alice)
	alice.json("GET", "/api/v1/user/"+strconv.FormatInt(aliceID, 10)+"/quota", "", 200, &q)
	if q.TV.Limit != 0 || q.TV.Used != 2 || q.TV.Restricted {
		t.Errorf("admin quota: %+v", q.TV)
	}

	// Only admins see another's quota.
	bob.json("GET", "/api/v1/user/"+strconv.FormatInt(aliceID, 10)+"/quota", "", 403, nil)
	alice.json("GET", "/api/v1/user/"+strconv.FormatInt(bobID, 10)+"/quota", "", 200, &q)
	if q.TV.Limit != 1 {
		t.Errorf("bob's quota seen by an admin: %+v", q.TV)
	}
}

func TestQuotaPerUserOverride(t *testing.T) {
	s, h := newSeerrServer(t)
	setDefaults(t, s, config.Requests{MovieLimit: 1, MovieDays: 7, SeasonDays: 7})
	bob := signIn(t, h, false)
	id := userID(t, bob)
	if err := s.st.LogRequest(id, 1, "movie", 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 403, nil)

	// The web UI's API lists bob with the default, then sets his own limit.
	api := func(method, path, body string, want int, out any) {
		t.Helper()
		w := do(h, method, path, body, "hunter2")
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var users []userView
	api("GET", "/api/users", "", 200, &users)
	if len(users) != 1 || users[0].Name != "bob" || users[0].Limits.MovieLimit != 1 || users[0].Own.MovieLimit != nil || users[0].MovieUsed != 1 {
		t.Fatalf("users: %+v", users)
	}
	api("PUT", "/api/users/"+strconv.FormatInt(id, 10), `{"movieLimit":2}`, 204, nil)
	api("GET", "/api/users", "", 200, &users)
	if users[0].Limits.MovieLimit != 2 || users[0].Own.MovieLimit == nil || users[0].Limits.MovieDays != 7 {
		t.Errorf("users after override: %+v", users)
	}
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, nil)

	// null clears it, back to the default.
	api("PUT", "/api/users/"+strconv.FormatInt(id, 10), `{}`, 204, nil)
	api("GET", "/api/users", "", 200, &users)
	if users[0].Own.MovieLimit != nil || users[0].Limits.MovieLimit != 1 {
		t.Errorf("users after clearing: %+v", users)
	}
	api("PUT", "/api/users/"+strconv.FormatInt(id, 10), `{"movieLimit":-1}`, 400, nil)
	api("PUT", "/api/users/999", `{}`, 404, nil)

	// 0 as an own limit is no limit.
	api("PUT", "/api/users/"+strconv.FormatInt(id, 10), `{"movieLimit":0}`, 204, nil)
	var q quotasOut
	bob.json("GET", "/api/v1/user/"+strconv.FormatInt(id, 10)+"/quota", "", 200, &q)
	if q.Movie.Limit != 0 || q.Movie.Remaining != nil {
		t.Errorf("unlimited quota: %+v", q.Movie)
	}
}

// A 4K request over the quota is refused before the title changes profile.
func TestQuotaStops4KUpgrade(t *testing.T) {
	s, h := newSeerrServer(t)
	s.conf.Update(func(c *config.Config) error {
		c.Requests.MovieLimit = 1
		return nil
	})
	bob := signIn(t, h, false)
	var req seerrRequestOut
	bob.json("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603}`, 201, &req)
	items, _ := s.st.Items(req.ID)
	s.st.SetImported(items[0].ID, "/movies/The Matrix (1999)/The Matrix (1999).mkv")

	w := bob.do("POST", "/api/v1/request", `{"mediaType":"movie","mediaId":603,"is4k":true}`)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "Movie Quota exceeded.") {
		t.Fatalf("4K over the quota: %d %s", w.Code, w.Body)
	}
	m, _ := s.st.Media(req.ID)
	it, _ := s.st.Item(items[0].ID)
	if m.Profile != "" || it.State != store.Imported || it.Upgrade {
		t.Errorf("changed though refused: profile %q, item %+v", m.Profile, it)
	}
}

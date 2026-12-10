package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// from sends a request from an address, with the web UI's password.
func from(h http.Handler, addr, path, password string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "http://localhost:8080"+path, nil)
	r.RemoteAddr = addr
	if password != "" {
		r.SetBasicAuth("anyone", password)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWrongPasswordsSlowDown(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	now := time.Unix(1_000_000, 0)
	s.guesses.now = func() time.Time { return now }
	const me, other = "192.0.2.1:1234", "192.0.2.99:5555"

	// Browsers send the password with every request: right ones never count.
	for i := range 50 {
		if w := from(h, me, "/api/library", "hunter2"); w.Code != 200 {
			t.Fatalf("right password #%d: %d", i, w.Code)
		}
	}
	// Nor do requests without one, which browsers send first.
	for range 20 {
		if w := from(h, me, "/api/library", ""); w.Code != 401 {
			t.Fatalf("no password: %d", w.Code)
		}
	}
	// A few typos are only wrong.
	for i := range guessBurst {
		if w := from(h, me, "/api/library", "hunter3"); w.Code != 401 {
			t.Fatalf("wrong password #%d: %d", i, w.Code)
		}
	}
	// Then the address has to wait, even with the right password, which
	// would otherwise tell a guesser that it was right.
	for _, pw := range []string{"hunter3", "hunter2"} {
		w := from(h, me, "/api/library", pw)
		if w.Code != 429 || w.Header().Get("Retry-After") != "5" {
			t.Errorf("%s while limited: %d %v %s", pw, w.Code, w.Header(), w.Body)
		}
	}
	// Other addresses are not held up.
	if w := from(h, other, "/api/library", "hunter2"); w.Code != 200 {
		t.Errorf("another address: %d", w.Code)
	}
	// One try every few seconds after that.
	now = now.Add(guessEvery)
	if w := from(h, me, "/api/library", "hunter2"); w.Code != 200 {
		t.Errorf("right password after waiting: %d", w.Code)
	}
	if w := from(h, me, "/api/library", "hunter3"); w.Code != 401 {
		t.Errorf("wrong password after waiting: %d", w.Code)
	}
	if w := from(h, me, "/api/library", "hunter3"); w.Code != 429 {
		t.Errorf("wrong password right after: %d", w.Code)
	}
	// And all tries back after a while.
	now = now.Add(guessBurst * guessEvery)
	for i := range guessBurst {
		if w := from(h, me, "/api/library", "hunter3"); w.Code != 401 {
			t.Fatalf("wrong password #%d after a while: %d", i, w.Code)
		}
	}
}

func TestWrongJellyfinPasswordsSlowDown(t *testing.T) {
	s, h := newSeerrServer(t)
	now := time.Unix(1_000_000, 0)
	s.guesses.now = func() time.Time { return now }
	c := &client{t: t, h: h}
	// Quick Connect secrets can't be guessed, and apps ask again while the
	// code waits for approval: those don't count.
	for range 2 * guessBurst {
		c.json("POST", "/api/v1/auth/jellyfin/quickconnect/authenticate", `{"secret":"not yet"}`, 403, nil)
	}
	for range guessBurst {
		c.json("POST", "/api/v1/auth/jellyfin", `{"username":"alice","password":"nope"}`, 403, nil)
	}
	w := c.do("POST", "/api/v1/auth/jellyfin", `{"username":"alice","password":"pw"}`)
	if w.Code != 429 || w.Header().Get("Retry-After") != "5" || !strings.Contains(w.Body.String(), "message") {
		t.Errorf("while limited: %d %v %s", w.Code, w.Header(), w.Body)
	}
	now = now.Add(guessEvery)
	c.json("POST", "/api/v1/auth/jellyfin", `{"username":"alice","password":"pw"}`, 200, nil)
	// Signed in, the session works regardless.
	c.json("GET", "/api/v1/auth/me", "", 200, nil)
}

func TestGuessLimiterStaysSmall(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	g := &guessLimiter{now: func() time.Time { return now }}
	guess := func(addr string) {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		g.try(r)
	}
	for i := range 3 * guessClients {
		guess(fmt.Sprintf("10.%d.%d.%d:1", i>>16&255, i>>8&255, i&255))
	}
	if n := len(g.clients); n > guessClients {
		t.Errorf("%d addresses remembered, at most %d wanted", n, guessClients)
	}
	// Once their tries are all back, they are forgotten.
	now = now.Add(guessBurst*guessEvery + time.Minute)
	guess("192.0.2.1:1")
	if n := len(g.clients); n != 1 {
		t.Errorf("%d addresses remembered after a quiet while, want 1", n)
	}
}

func TestGuessKey(t *testing.T) {
	for _, c := range []struct{ a, b string }{
		{"192.0.2.1:1", "192.0.2.1:2"},
		{"[::ffff:192.0.2.1]:1", "192.0.2.1:2"},
		// One home's IPv6 addresses are one.
		{"[2001:db8:1:2::1]:1", "[2001:db8:1:2:aaaa::9]:2"},
	} {
		if ka, kb := guessKey(&http.Request{RemoteAddr: c.a}), guessKey(&http.Request{RemoteAddr: c.b}); ka != kb {
			t.Errorf("%s is %q, %s is %q; want them alike", c.a, ka, c.b, kb)
		}
	}
	if guessKey(&http.Request{RemoteAddr: "[2001:db8:1:2::1]:1"}) == guessKey(&http.Request{RemoteAddr: "[2001:db8:1:3::1]:1"}) {
		t.Error("two /64 networks counted as one")
	}
	// X-Forwarded-For is anyone's to send.
	r := &http.Request{RemoteAddr: "192.0.2.1:1", Header: http.Header{"X-Forwarded-For": {"198.51.100.7"}}}
	if guessKey(r) != "192.0.2.1" {
		t.Errorf("key %q", guessKey(r))
	}
}

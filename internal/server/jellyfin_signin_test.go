package server

import (
	"encoding/json"
	"testing"

	"unified/internal/config"
	"unified/internal/store"
)

func setJellyfinSignIn(t *testing.T, s *server, on bool) {
	t.Helper()
	if err := s.setJellyfinSignIn(on); err != nil {
		t.Fatal(err)
	}
}

func signInOptions(t *testing.T, c *client) (o struct{ Front, OIDC, Password bool }) {
	t.Helper()
	c.json("GET", "/api/v1/unified/signin", "", 200, &o)
	return o
}

// It can only be turned on with Jellyfin answering to the API key, which
// finds people signing in with OIDC and checks on everyone.
func TestJellyfinSignInNeedsAPIKey(t *testing.T) {
	s, h, _ := newSeerrServerJF(t, "")
	if w := do(h, "PUT", "/api/login/jellyfin", `{"on":true}`, "hunter2"); w.Code != 400 {
		t.Errorf("without an API key: %d %s", w.Code, w.Body)
	}
	s.conf.Update(func(c *config.Config) error { c.JellyfinAPIKey = "wrong"; return nil })
	if w := do(h, "PUT", "/api/login/jellyfin", `{"on":true}`, "hunter2"); w.Code != 400 {
		t.Errorf("with a key Jellyfin refuses: %d %s", w.Code, w.Body)
	}
	if s.jellyfinSignIn() {
		t.Error("turned on anyway")
	}
	s.conf.Update(func(c *config.Config) error { c.JellyfinAPIKey = "jfkey"; return nil })
	if w := do(h, "PUT", "/api/login/jellyfin", `{"on":true}`, "hunter2"); w.Code != 204 || !s.jellyfinSignIn() {
		t.Errorf("with the key: %d %s", w.Code, w.Body)
	}
}

func TestJellyfinSignInGate(t *testing.T) {
	s, h, jf := newSeerrServerJF(t, "jfkey")
	anon := &client{t: t, h: h}
	if o := signInOptions(t, anon); o.Front {
		t.Errorf("before turning it on: %+v", o)
	}
	setJellyfinSignIn(t, s, true)
	if o := signInOptions(t, anon); !o.Front || !o.Password || o.OIDC {
		t.Errorf("options: %+v", o)
	}

	// Nobody signed in goes to the requests page's sign-in.
	if w := anon.do("GET", "/", ""); w.Code != 302 || w.Header().Get("Location") != "requests/" {
		t.Errorf("app before signing in: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := anon.do("GET", "/api/library", ""); w.Code != 401 || w.Header().Get("X-Unified-Login") != "jellyfin" {
		t.Errorf("API before signing in: %d %q", w.Code, w.Header().Get("X-Unified-Login"))
	}

	// Jellyfin's admins get everything.
	alice := signIn(t, h, true)
	if w := alice.do("GET", "/api/library", ""); w.Code != 200 {
		t.Errorf("admin: %d %s", w.Code, w.Body)
	}
	var st struct{ User string }
	json.Unmarshal(alice.do("GET", "/api/status", "").Body.Bytes(), &st)
	if st.User != "alice" {
		t.Errorf("status user %q", st.User)
	}

	// Everyone else, the web UI as a member, and the requests page.
	bob := signIn(t, h, false)
	if w := bob.do("GET", "/", ""); w.Code != 200 {
		t.Errorf("app for bob: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := bob.do("GET", "/api/library", ""); w.Code != 200 {
		t.Errorf("library for bob: %d", w.Code)
	}
	if w := bob.do("GET", "/api/settings", ""); w.Code != 403 {
		t.Errorf("settings for bob: %d", w.Code)
	}
	bob.json("GET", "/api/v1/unified/library", "", 200, nil)

	// The password still signs in, for scripts and when Jellyfin is down.
	if w := do(h, "GET", "/api/library", "", "hunter2"); w.Code != 200 {
		t.Errorf("password: %d", w.Code)
	}
	if w := do(h, "GET", "/api/library", "", "wrong"); w.Code != 401 {
		t.Errorf("wrong password: %d", w.Code)
	}

	// An admin no longer is once Jellyfin's word on them is checked again.
	jf.set("alice", func(u *fakeJFUser) { u.admin = false })
	staleCheck(t, s, alice)
	if w := alice.do("GET", "/api/settings", ""); w.Code != 403 {
		t.Errorf("demoted admin: %d", w.Code)
	}
	jf.set("alice", func(u *fakeJFUser) { u.admin = true })
	staleCheck(t, s, alice)

	// Signing out of the web UI signs out of Jellyfin's session too.
	if w := alice.do("POST", "/auth/logout", ""); w.Code != 204 {
		t.Errorf("logout: %d", w.Code)
	}
	alice.cookie = ""
	if w := alice.do("GET", "/api/library", ""); w.Code != 401 {
		t.Errorf("after signing out: %d", w.Code)
	}

	// Changing the password keeps signing in with Jellyfin; so does
	// removing it, which leaves no way in but Jellyfin.
	if err := s.setPassword("a new password"); err != nil {
		t.Fatal(err)
	}
	if !s.jellyfinSignIn() || !s.passwordSet() {
		t.Error("changing the password turned off signing in with Jellyfin")
	}
	if err := s.setPassword(""); err != nil {
		t.Fatal(err)
	}
	if !s.jellyfinSignIn() || s.passwordSet() || signInOptions(t, anon).Password {
		t.Error("after removing the password")
	}
	if w := do(h, "GET", "/api/library", "", "a new password"); w.Code != 401 {
		t.Errorf("removed password: %d", w.Code)
	}

	// Turned off without a password, nobody needs to sign in.
	setJellyfinSignIn(t, s, false)
	if l, _ := s.st.WebLogin(); l.Mode != store.LoginNone {
		t.Errorf("turned off: %+v", l)
	}
}

// Turning it on and off keeps the password, and the browsers it signed in.
func TestJellyfinSignInKeepsPassword(t *testing.T) {
	s, h, _ := newSeerrServerJF(t, "jfkey")
	w := form(h, "localhost:8080", "/auth/password", map[string][]string{"password": {"hunter2"}}, nil)
	cookie := sessionCookie(w)
	if cookie == nil {
		t.Fatalf("signing in with the password: %d %s", w.Code, w.Body)
	}
	setJellyfinSignIn(t, s, true)
	if w := get(h, "localhost:8080", "/api/library", cookie); w.Code != 200 {
		t.Errorf("password session after turning it on: %d", w.Code)
	}
	// unified adopts UNIFIED_PASSWORD at every start, which must not turn
	// it off, nor sign anyone out.
	s.conf.Update(func(c *config.Config) error { c.Password = "hunter2"; return nil })
	if err := s.adoptConfigPassword(); err != nil {
		t.Fatal(err)
	}
	if !s.jellyfinSignIn() {
		t.Error("adopting the config's password turned it off")
	}
	if w := get(h, "localhost:8080", "/api/library", cookie); w.Code != 200 {
		t.Errorf("password session after a restart: %d", w.Code)
	}
	setJellyfinSignIn(t, s, false)
	if l, _ := s.st.WebLogin(); l.Mode != store.LoginPassword {
		t.Errorf("turned off: %+v", l)
	}
	if w := get(h, "localhost:8080", "/api/library", cookie); w.Code != 200 {
		t.Errorf("password session after turning it off: %d", w.Code)
	}
}

// With OIDC, the provider signs people in as the Jellyfin user of the same
// name, as Jellyfin's SSO plugin names them.
func TestJellyfinSignInWithOIDC(t *testing.T) {
	s, h, p := newOIDCServer(t, nil)
	jf := fakeJellyfin(t)
	if err := s.conf.Update(func(c *config.Config) error {
		c.JellyfinURL, c.JellyfinAPIKey = jf.URL, "jfkey"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	setJellyfinSignIn(t, s, true)
	if o := signInOptions(t, &client{t: t, h: h}); !o.OIDC {
		t.Errorf("options: %+v", o)
	}

	// Carol, hidden from Jellyfin's login screen, with no password there.
	b := &browser{h: h, cookies: map[string]string{}}
	w := b.signIn(t, p, map[string]any{"preferred_username": "carol"})
	if w.Code != 302 || w.Header().Get("Location") != "../requests/" {
		t.Fatalf("carol: %d %q %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	if b.get("GET", "/api/v1/unified/library").Code != 200 {
		t.Error("carol can't use the requests page")
	}
	if got := b.get("GET", "/api/library").Code; got != 200 {
		t.Errorf("carol in the web UI: %d", got)
	}
	if got := b.get("GET", "/api/settings").Code; got != 403 {
		t.Errorf("carol in the settings: %d", got)
	}

	// Names match as in Jellyfin, without regard to case.
	b = &browser{h: h, cookies: map[string]string{}}
	w = b.signIn(t, p, map[string]any{"preferred_username": "Alice"})
	if w.Code != 302 || w.Header().Get("Location") != "../" {
		t.Fatalf("alice: %d %q %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	if got := b.get("GET", "/api/library").Code; got != 200 {
		t.Errorf("alice in the web UI: %d", got)
	}

	for _, c := range []struct {
		name   string
		claims map[string]any
	}{
		{"no such account", map[string]any{"preferred_username": "dave"}},
		{"no user name", map[string]any{"email": "carol@example.com"}},
	} {
		b := &browser{h: h, cookies: map[string]string{}}
		if w := b.signIn(t, p, c.claims); w.Code < 400 || b.cookies[seerrCookie] != "" {
			t.Errorf("%s: %d, cookies %v", c.name, w.Code, b.cookies)
		}
	}
	jf.set("carol", func(u *fakeJFUser) { u.disabled = true })
	b = &browser{h: h, cookies: map[string]string{}}
	if w := b.signIn(t, p, map[string]any{"preferred_username": "carol"}); w.Code != 403 {
		t.Errorf("disabled: %d", w.Code)
	}
}

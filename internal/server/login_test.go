package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"unified/internal/config"
	"unified/internal/store"
)

// form posts a form to a page under auth/, as a browser at host does, with
// a session cookie if given.
func form(h http.Handler, host, path string, values url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "http://"+host+path, strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// get asks for a path at host, with a session cookie if given.
func get(h http.Handler, host, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "http://"+host+path, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func sessionCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == webCookie && c.Value != "" {
			return c
		}
	}
	return nil
}

// The first time unified is opened from the network, it asks how to sign
// in; the first to answer chooses.
func TestFirstStartOnTheNetwork(t *testing.T) {
	s, h := newTestServer(t, "")
	s.exposed = true
	const host = "192.168.1.5:8080"

	if w := get(h, host, "/", nil); w.Code != 302 || w.Header().Get("Location") != "auth/setup" {
		t.Errorf("app: %d to %q", w.Code, w.Header().Get("Location"))
	}
	if w := get(h, host, "/api/settings", nil); w.Code != 401 || w.Header().Get("X-Unified-Login") != "setup" {
		t.Errorf("API: %d %q", w.Code, w.Header().Get("X-Unified-Login"))
	}
	// The container's health check and the Seerr API keep working.
	if w := get(h, host, "/health", nil); w.Code != 200 {
		t.Errorf("health: %d", w.Code)
	}
	if w := get(h, host, "/api/v1/status", nil); w.Code != 200 {
		t.Errorf("Seerr status: %d", w.Code)
	}
	if w := get(h, host, "/auth/setup", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "without a password") {
		t.Errorf("setup page: %d", w.Code)
	}
	// Not at a name a web page elsewhere could have pointed here.
	if w := get(h, "unified.example.com", "/auth/setup", nil); w.Code != 403 {
		t.Errorf("setup at a public name: %d", w.Code)
	}
	if w := form(h, "unified.example.com", "/auth/setup", url.Values{"password": {"long enough"}, "again": {"long enough"}}, nil); w.Code != 403 {
		t.Errorf("setting up at a public name: %d", w.Code)
	}

	for _, bad := range []url.Values{
		{"password": {"short"}, "again": {"short"}},
		{"password": {"long enough"}, "again": {"long enougH"}},
	} {
		if w := form(h, host, "/auth/setup", bad, nil); w.Code != 400 {
			t.Errorf("setup with %v: %d", bad, w.Code)
		}
	}
	w := form(h, host, "/auth/setup", url.Values{"password": {"long enough"}, "again": {"long enough"}}, nil)
	cookie := sessionCookie(w)
	if w.Code != 303 || w.Header().Get("Location") != "../" || cookie == nil {
		t.Fatalf("setting up: %d to %q, cookie %v", w.Code, w.Header().Get("Location"), cookie)
	}
	if login, _ := s.st.WebLogin(); login.Mode != store.LoginPassword || !strings.HasPrefix(login.Hash, "$argon2id$") {
		t.Errorf("stored %+v", login)
	}
	// Signed in by the setup, and others are asked for the password.
	if w := get(h, host, "/api/settings", cookie); w.Code != 200 {
		t.Errorf("API with the session: %d", w.Code)
	}
	if w := get(h, host, "/api/settings", nil); w.Code != 401 || w.Header().Get("X-Unified-Login") != "password" {
		t.Errorf("API without: %d %q", w.Code, w.Header().Get("X-Unified-Login"))
	}
	if w := get(h, host, "/", nil); w.Code != 302 || w.Header().Get("Location") != "auth/password" {
		t.Errorf("app without: %d to %q", w.Code, w.Header().Get("Location"))
	}
	if w := do(h, "GET", "/api/settings", "", "long enough"); w.Code != 200 {
		t.Errorf("basic auth: %d", w.Code)
	}
	// It is chosen: a second answer changes nothing.
	if w := form(h, host, "/auth/setup", url.Values{"choice": {"none"}}, nil); w.Code != 303 {
		t.Errorf("second setup: %d", w.Code)
	}
	if login, _ := s.st.WebLogin(); login.Mode != store.LoginPassword {
		t.Errorf("a second setup changed it: %+v", login)
	}
}

func TestSignInWithPassword(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	const host = "localhost:8080"
	// The password from the config is kept as a hash, and out of the file.
	if s.conf.Get().Password != "" {
		t.Error("the live config still has the password")
	}
	if data, _ := os.ReadFile(s.conf.Path()); strings.Contains(string(data), "hunter2") {
		t.Errorf("the config file still has the password:\n%s", data)
	}

	if w := get(h, host, "/auth/password", nil); w.Code != 200 {
		t.Errorf("sign-in page: %d", w.Code)
	}
	if w := form(h, host, "/auth/password", url.Values{"password": {"wrong"}}, nil); w.Code != 401 || sessionCookie(w) != nil {
		t.Errorf("wrong password: %d", w.Code)
	}
	w := form(h, host, "/auth/password", url.Values{"password": {"hunter2"}}, nil)
	cookie := sessionCookie(w)
	if w.Code != 303 || cookie == nil {
		t.Fatalf("signing in: %d, cookie %v", w.Code, cookie)
	}
	if w := get(h, host, "/api/library", cookie); w.Code != 200 {
		t.Errorf("with the session: %d", w.Code)
	}
	// Signing out ends the session.
	r := httptest.NewRequest("POST", "http://"+host+"/auth/logout", nil)
	r.AddCookie(cookie)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, r)
	if out.Code != 204 {
		t.Errorf("signing out: %d", out.Code)
	}
	if w := get(h, host, "/api/library", cookie); w.Code != 401 {
		t.Errorf("after signing out: %d", w.Code)
	}
}

func TestChosenWithoutPassword(t *testing.T) {
	s, h := newTestServer(t, "")
	s.exposed = true
	if w := form(h, "192.168.1.5", "/auth/setup", url.Values{"choice": {"none"}}, nil); w.Code != 303 {
		t.Fatalf("choosing none: %d", w.Code)
	}
	// Anyone who reaches it by a local name may use it, but not a page
	// elsewhere through DNS rebinding.
	for host, want := range map[string]int{"192.168.1.5": 200, "nas": 200, "unified.lan": 200, "box.home.arpa": 200, "unified.example.com": 403} {
		if w := get(h, host, "/api/settings", nil); w.Code != want {
			t.Errorf("at %s: %d, want %d", host, w.Code, want)
		}
	}
	// Told that something in front decides who gets in, at any name.
	restart(t, s, func(f string) string { return f + "allow_no_password = true\n" })
	if w := get(h, "unified.example.com", "/api/settings", nil); w.Code != 200 {
		t.Errorf("with allow_no_password: %d", w.Code)
	}
	// With OIDC, sign-in is asked for instead.
	restart(t, s, func(f string) string {
		return strings.Replace(f, "allow_no_password = true", "allow_no_password = false", 1)
	})
	if err := s.conf.Update(func(c *config.Settings) error {
		c.OIDC = config.OIDC{Issuer: "https://id.example", ClientID: "unified"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if w := get(h, "192.168.1.5", "/api/settings", nil); w.Code != 401 || w.Header().Get("X-Unified-Login") != "oidc" {
		t.Errorf("with OIDC: %d", w.Code)
	}
}

// On loopback only, before anything is chosen, unified works at localhost
// and IP addresses, as it always did.
func TestOnThisMachineBeforeChoosing(t *testing.T) {
	_, h := newTestServer(t, "")
	for _, host := range []string{"localhost:8080", "LOCALHOST", "127.0.0.1:8080", "[::1]:8080"} {
		if w := get(h, host, "/api/library", nil); w.Code != 200 {
			t.Errorf("at %s: %d %s", host, w.Code, w.Body)
		}
	}
	// At a local name, the setup page; at a public one, nothing.
	if w := get(h, "unified.lan", "/api/settings", nil); w.Code != 401 || w.Header().Get("X-Unified-Login") != "setup" {
		t.Errorf("at a local name: %d", w.Code)
	}
	for _, host := range []string{"evil.example:8080", "localhost.evil.example"} {
		if w := get(h, host, "/api/settings", nil); w.Code != 403 {
			t.Errorf("at %s: %d", host, w.Code)
		}
	}
}

func TestPrivateHost(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.1.5:8080": true, "[fd00::1]": true, "localhost": true, "nas": true, "nas:8080": true,
		"nas.local": true, "unified.lan": true, "box.home.arpa": true, "x.internal.": true,
		"unified.example.com": false, "localhost.evil.example": false, "lan.example.org": false,
	} {
		if got := privateHost(host); got != want {
			t.Errorf("%s: %v, want %v", host, got, want)
		}
	}
}

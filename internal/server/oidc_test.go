package server

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"unified/internal/config"
)

// fakeProvider is an OIDC provider that signs in whoever the test says,
// checking the PKCE verifier, and signs its ID tokens with an RSA key.
type fakeProvider struct {
	*httptest.Server
	key *rsa.PrivateKey

	mu        sync.Mutex
	claims    map[string]any // of the next ID token
	challenge string         // from the authorization request
	nonce     string
	// Signs ID tokens with another key, to check signatures are verified.
	forge bool
}

func newFakeProvider(t *testing.T) *fakeProvider {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{key: key}
	p.Server = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.Close)
	return p
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (p *fakeProvider) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	case "/jwks":
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64(p.key.N.Bytes()), "e": b64(big.NewInt(int64(p.key.E)).Bytes()),
		}}})
	case "/token":
		r.ParseForm()
		p.mu.Lock()
		defer p.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		// Client credentials come by basic auth or in the form.
		user, pass, ok := r.BasicAuth()
		if !ok {
			user, pass = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		if r.Form.Get("code") != "good-code" || b64(sum[:]) != p.challenge || user != "unified" || pass != "secret" {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		claims := map[string]any{
			"iss": p.URL, "aud": "unified", "sub": "u1", "nonce": p.nonce,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		}
		for k, v := range p.claims {
			claims[k] = v
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": p.sign(claims),
		})
	default:
		http.NotFound(w, r)
	}
}

func (p *fakeProvider) sign(claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "k1"})
	body, _ := json.Marshal(claims)
	input := b64(header) + "." + b64(body)
	key := p.key
	if p.forge {
		key, _ = rsa.GenerateKey(rand.Reader, 2048)
	}
	sum := sha256.Sum256([]byte(input))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	return input + "." + b64(sig)
}

func newOIDCServer(t *testing.T, users []string) (*server, http.Handler, *fakeProvider) {
	s, h := newTestServer(t, "hunter2")
	p := newFakeProvider(t)
	if err := s.conf.Update(func(c *config.Settings) error {
		c.OIDC = config.OIDC{Issuer: p.URL, ClientID: "unified", ClientSecret: "secret", Users: users}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s, h, p
}

type browser struct {
	h       http.Handler
	cookies map[string]string
	https   bool
}

func (b *browser) get(method, path string) *httptest.ResponseRecorder {
	return b.send(method, path, "")
}

// send is get with a JSON body, as the app sends one.
func (b *browser) send(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://unified.test"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if b.https {
		r.Header.Set("X-Forwarded-Proto", "https")
	}
	for k, v := range b.cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return w
}

// signIn goes through the provider as it would in a browser, and returns
// the callback's response.
func (b *browser) signIn(t *testing.T, p *fakeProvider, claims map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	w := b.get("GET", "/auth/login")
	if w.Code != 302 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	to, _ := url.Parse(w.Header().Get("Location"))
	q := to.Query()
	if !strings.HasPrefix(to.String(), p.URL+"/authorize") || q.Get("code_challenge_method") != "S256" ||
		q.Get("redirect_uri") != map[bool]string{false: "http", true: "https"}[b.https]+"://unified.test/auth/callback" ||
		!strings.Contains(q.Get("scope"), "openid") {
		t.Fatalf("authorization request: %s", to)
	}
	p.mu.Lock()
	p.claims, p.challenge, p.nonce = claims, q.Get("code_challenge"), q.Get("nonce")
	p.mu.Unlock()
	return b.get("GET", "/auth/callback?code=good-code&state="+url.QueryEscape(q.Get("state")))
}

func TestOIDCSignIn(t *testing.T) {
	_, h, p := newOIDCServer(t, nil)
	b := &browser{h: h, cookies: map[string]string{}, https: true}

	// Opening the app goes to sign in; the API answers so the app does too.
	if w := b.get("GET", "/"); w.Code != 302 || w.Header().Get("Location") != "auth/login" {
		t.Errorf("app before signing in: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := b.get("GET", "/api/library"); w.Code != 401 || w.Header().Get("X-Unified-Login") != "oidc" {
		t.Errorf("API before signing in: %d", w.Code)
	}
	// With OIDC, the password no longer works.
	if got := do(h, "GET", "/api/library", "", "hunter2").Code; got != 401 {
		t.Errorf("password with OIDC on: %d, want 401", got)
	}
	// /health and the Seerr API keep their own rules.
	if got := do(h, "GET", "/health", "", "").Code; got != 200 {
		t.Errorf("health: %d", got)
	}

	w := b.signIn(t, p, map[string]any{"email": "emil@example.com", "email_verified": true})
	if w.Code != 302 || w.Header().Get("Location") != "../" {
		t.Fatalf("callback: %d %s", w.Code, w.Body)
	}
	if b.cookies[webCookie] == "" || b.cookies[stateCookie] != "" {
		t.Errorf("cookies after signing in: %v", b.cookies)
	}
	if got := b.get("GET", "/api/library").Code; got != 200 {
		t.Errorf("API after signing in: %d", got)
	}
	var st struct{ User string }
	json.Unmarshal(b.get("GET", "/api/status").Body.Bytes(), &st)
	if st.User != "emil@example.com" {
		t.Errorf("status user %q", st.User)
	}

	// A used state can't sign in again.
	if got := b.get("GET", "/auth/callback?code=good-code&state=used").Code; got != 400 {
		t.Errorf("callback without a matching state: %d", got)
	}

	if got := b.get("POST", "/auth/logout").Code; got != 204 {
		t.Errorf("logout: %d", got)
	}
	if got := b.get("GET", "/api/library").Code; got != 401 {
		t.Errorf("API after signing out: %d", got)
	}
}

func TestOIDCRefuses(t *testing.T) {
	_, h, p := newOIDCServer(t, []string{"Emil@Example.com", "friend"})

	// Only listed users, matched by verified email or user name.
	for _, c := range []struct {
		claims map[string]any
		want   int
	}{
		{map[string]any{"email": "emil@example.com"}, 302},
		{map[string]any{"preferred_username": "friend"}, 302},
		{map[string]any{"email": "emil@example.com", "email_verified": false}, 403},
		{map[string]any{"email": "stranger@example.com", "preferred_username": "stranger"}, 403},
	} {
		b := &browser{h: h, cookies: map[string]string{}}
		if got := b.signIn(t, p, c.claims).Code; got != c.want {
			t.Errorf("%v: %d, want %d", c.claims, got, c.want)
		}
	}

	// A callback without the browser's state cookie: someone else's sign-in.
	b := &browser{h: h, cookies: map[string]string{}}
	w := b.get("GET", "/auth/login")
	to, _ := url.Parse(w.Header().Get("Location"))
	other := &browser{h: h, cookies: map[string]string{}}
	if got := other.get("GET", "/auth/callback?code=good-code&state="+to.Query().Get("state")).Code; got != 400 {
		t.Errorf("callback in another browser: %d, want 400", got)
	}

	// An ID token not signed by the provider.
	p.forge = true
	b = &browser{h: h, cookies: map[string]string{}}
	if got := b.signIn(t, p, map[string]any{"email": "emil@example.com"}).Code; got != 502 {
		t.Errorf("forged ID token: %d, want 502", got)
	}
	p.forge = false

	// The provider saying no.
	if got := b.get("GET", "/auth/callback?error=access_denied").Code; got != 403 {
		t.Errorf("provider error: %d", got)
	}
}

func TestPasswordWithoutOIDC(t *testing.T) {
	_, h := newTestServer(t, "hunter2")
	if got := do(h, "GET", "/auth/login", "", "").Code; got != 404 {
		t.Errorf("login without OIDC: %d, want 404", got)
	}
	if got := do(h, "GET", "/api/library", "", "hunter2").Code; got != 200 {
		t.Errorf("password without OIDC: %d", got)
	}
}

// oidcBody is a save of the settings page with an OIDC sign-in.
func oidcBody(issuer, clientID string, users ...string) string {
	b, _ := json.Marshal(map[string]any{
		"quality": map[string]any{"resolutions": []string{"1080p"}},
		"oidc":    oidcView{Issuer: issuer, ClientID: clientID, ClientSecret: "secret", Users: users},
	})
	return string(b)
}

// OIDC is set up from the settings page: checked with its provider first,
// put into effect at once, and turned off again.
func TestOIDCSettings(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	p := newFakeProvider(t)
	put := func(body, password string) *httptest.ResponseRecorder {
		return do(h, "PUT", "/api/settings", body, password)
	}

	// Refused, changing nothing: half of it, an address that isn't one, and
	// an issuer with no provider at it.
	nothing := httptest.NewServer(http.NotFoundHandler())
	defer nothing.Close()
	for _, body := range []string{
		oidcBody(p.URL, ""),
		oidcBody("", "unified"),
		oidcBody("id.example.com", "unified"),
		oidcBody(nothing.URL, "unified"),
	} {
		if w := put(body, "hunter2"); w.Code != 400 {
			t.Errorf("%s: %d %s, want 400", body, w.Code, w.Body)
		}
	}
	if w := put(oidcBody(nothing.URL, "unified"), "hunter2"); !strings.Contains(w.Body.String(), "found no OIDC provider at "+nothing.URL) {
		t.Errorf("no provider: %s", w.Body)
	}
	if s.conf.Get().OIDC.Enabled() {
		t.Fatal("a refused save turned OIDC on")
	}

	// Turned on, the password stops working, but the browser that turned
	// it on stays signed in, to put a mistake right.
	w := put(oidcBody(p.URL, " unified ", " Emil@Example.com", "", "emil@example.com", "friend"), "hunter2")
	if w.Code != 204 {
		t.Fatalf("turning OIDC on: %d %s", w.Code, w.Body)
	}
	if c := s.conf.Get().OIDC; c.Issuer != p.URL || c.ClientID != "unified" || strings.Join(c.Users, " ") != "Emil@Example.com friend" {
		t.Errorf("saved %+v", c)
	}
	if got := do(h, "GET", "/api/library", "", "hunter2").Code; got != 401 {
		t.Errorf("password with OIDC on: %d, want 401", got)
	}
	owner := &browser{h: h, cookies: map[string]string{}}
	for _, c := range w.Result().Cookies() {
		owner.cookies[c.Name] = c.Value
	}
	var got struct {
		OIDCIssuer string   `json:"oidcIssuer"`
		OIDC       oidcView `json:"oidc"`
	}
	if w := owner.get("GET", "/api/settings"); w.Code != 200 {
		t.Fatalf("the browser that turned OIDC on: %d", w.Code)
	} else {
		json.Unmarshal(w.Body.Bytes(), &got)
	}
	if got.OIDCIssuer != p.URL || got.OIDC.ClientSecret != "secret" || len(got.OIDC.Users) != 2 {
		t.Errorf("settings read back: %+v", got)
	}

	// Signing in works, and fewer users sign out whoever is no longer one,
	// but not the browser making the change.
	emil, friend := &browser{h: h, cookies: map[string]string{}}, &browser{h: h, cookies: map[string]string{}}
	emil.signIn(t, p, map[string]any{"email": "emil@example.com"})
	friend.signIn(t, p, map[string]any{"preferred_username": "friend"})
	if emil.get("GET", "/api/library").Code != 200 || friend.get("GET", "/api/library").Code != 200 {
		t.Fatal("signing in with OIDC after setting it up")
	}
	// Adding someone signs nobody out.
	if w := emil.send("PUT", "/api/settings", oidcBody(p.URL, "unified", "emil@example.com", "friend", "third")); w.Code != 204 {
		t.Fatalf("adding a user: %d %s", w.Code, w.Body)
	}
	if friend.get("GET", "/api/library").Code != 200 {
		t.Error("adding a user signed others out")
	}
	if w := emil.send("PUT", "/api/settings", oidcBody(p.URL, "unified", "emil@example.com")); w.Code != 204 {
		t.Fatalf("taking a user off: %d %s", w.Code, w.Body)
	}
	if friend.get("GET", "/api/library").Code != 401 || owner.get("GET", "/api/library").Code != 401 {
		t.Error("taking users off left other browsers signed in")
	}
	if emil.get("GET", "/api/library").Code != 200 {
		t.Error("the browser making the change was signed out")
	}

	// Another provider is asked anew, not the one before it.
	p2 := newFakeProvider(t)
	if w := emil.send("PUT", "/api/settings", oidcBody(p2.URL, "unified")); w.Code != 204 {
		t.Fatalf("changing the issuer: %d %s", w.Code, w.Body)
	}
	b := &browser{h: h, cookies: map[string]string{}}
	if w := b.signIn(t, p2, map[string]any{"email": "someone@example.com"}); w.Code != 302 {
		t.Errorf("signing in at the new provider: %d %s", w.Code, w.Body)
	}
	// With the issuer as it was, saving doesn't need the provider.
	p2.Close()
	if w := emil.send("PUT", "/api/settings", oidcBody(p2.URL, "unified", "someone@example.com")); w.Code != 204 {
		t.Errorf("saving with the provider down: %d %s", w.Code, w.Body)
	}

	// Turned off, the password signs in again.
	if w := emil.send("PUT", "/api/settings", oidcBody("", "")); w.Code != 204 {
		t.Fatalf("turning OIDC off: %d %s", w.Code, w.Body)
	}
	if s.conf.Get().OIDC.Enabled() {
		t.Error("OIDC still on")
	}
	if got := do(h, "GET", "/api/library", "", "hunter2").Code; got != 200 {
		t.Errorf("password with OIDC off: %d", got)
	}
	if got := emil.get("GET", "/api/library").Code; got != 401 {
		t.Errorf("an OIDC session with OIDC off: %d, want 401", got)
	}
}

// Members never see the OIDC client secret, nor change the sign-in.
func TestOIDCSettingsAdminsOnly(t *testing.T) {
	s, _, _, bob, alice := membersServer(t)
	if err := s.conf.Update(func(c *config.Settings) error {
		c.OIDC = config.OIDC{Issuer: "https://id.example.com", ClientID: "unified", ClientSecret: "very-secret"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/settings", "/api/status", "/api/me"} {
		if w := web(bob, "GET", path, ""); strings.Contains(w.Body.String(), "very-secret") {
			t.Errorf("a member reads the client secret at %s", path)
		}
	}
	if w := web(bob, "GET", "/api/settings", ""); w.Code != 403 {
		t.Errorf("member GET settings: %d", w.Code)
	}
	if w := web(bob, "PUT", "/api/settings", oidcBody("", "")); w.Code != 403 {
		t.Errorf("member PUT settings: %d", w.Code)
	}
	if !s.conf.Get().OIDC.Enabled() {
		t.Error("a member turned OIDC off")
	}
	if w := web(alice, "GET", "/api/settings", ""); !strings.Contains(w.Body.String(), "very-secret") {
		t.Errorf("an admin does not get the client secret: %d %s", w.Code, w.Body)
	}
	// Beside Jellyfin accounts, OIDC only adds a way in: admins keep their
	// Jellyfin sign-in, and no session of the owner's is made.
	p := newFakeProvider(t)
	w := web(alice, "PUT", "/api/settings", oidcBody(p.URL, "unified"))
	if w.Code != 204 {
		t.Fatalf("admin saving OIDC: %d %s", w.Code, w.Body)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == webCookie {
			t.Error("saving OIDC beside Jellyfin accounts started an owner's session")
		}
	}
	if web(alice, "GET", "/api/settings", "").Code != 200 || web(bob, "GET", "/api/library", "").Code != 200 {
		t.Error("saving OIDC signed out Jellyfin accounts")
	}
}

// The provider's name is optional and only labels the sign-in page's
// button: kept short, trimmed, and told to the sign-in page.
func TestOIDCProviderName(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	p := newFakeProvider(t)
	body := func(name string) string {
		b, _ := json.Marshal(map[string]any{
			"quality": map[string]any{"resolutions": []string{"1080p"}},
			"oidc":    oidcView{Issuer: p.URL, ClientID: "unified", ClientSecret: "secret", Name: name},
		})
		return string(b)
	}
	if w := do(h, "PUT", "/api/settings", body(strings.Repeat("x", 41)), "hunter2"); w.Code != 400 {
		t.Errorf("a 41-character name: %d %s, want 400", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/settings", body(" Pocket ID "), "hunter2"); w.Code != 204 {
		t.Fatalf("saving with a name: %d %s", w.Code, w.Body)
	}
	if got := s.conf.Get().OIDC.Name; got != "Pocket ID" {
		t.Errorf("saved name %q, want Pocket ID", got)
	}
	var opts struct {
		OwnerSSO bool   `json:"ownerSSO"`
		OIDCName string `json:"oidcName"`
	}
	w := do(h, "GET", "/api/v1/unified/signin", "", "")
	json.Unmarshal(w.Body.Bytes(), &opts)
	if !opts.OwnerSSO || opts.OIDCName != "Pocket ID" {
		t.Errorf("sign-in options %s", w.Body)
	}
}

// Without a name, which is optional, OIDC still signs in, and the sign-in
// page falls back to "single sign-on".
func TestOIDCProviderNameOptional(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	p := newFakeProvider(t)
	if w := do(h, "PUT", "/api/settings", oidcBody(p.URL, "unified"), "hunter2"); w.Code != 204 {
		t.Fatalf("saving without a name: %d %s", w.Code, w.Body)
	}
	if !s.conf.Get().OIDC.Enabled() {
		t.Fatal("OIDC is not on")
	}
	w := do(h, "GET", "/api/v1/unified/signin", "", "")
	if !strings.Contains(w.Body.String(), `"oidcName":""`) {
		t.Errorf("sign-in options %s", w.Body)
	}
}

// Matched names from the settings page: trimmed, blank lines dropped,
// half lines and a name matched twice refused, read back in order.
func TestOIDCNameMatchSettings(t *testing.T) {
	s, h := newTestServer(t, "hunter2")
	p := newFakeProvider(t)
	body := func(m ...nameMatch) string {
		b, _ := json.Marshal(map[string]any{
			"quality": map[string]any{"resolutions": []string{"1080p"}},
			"oidc":    oidcView{Issuer: p.URL, ClientID: "unified", ClientSecret: "secret", JellyfinNames: m},
		})
		return string(b)
	}
	for _, bad := range []string{
		body(nameMatch{"emil.e", ""}),
		body(nameMatch{"", "Emil"}),
		body(nameMatch{"emil.e", "Emil"}, nameMatch{"Emil.E", "other"}),
	} {
		if w := do(h, "PUT", "/api/settings", bad, "hunter2"); w.Code != 400 {
			t.Errorf("%s: %d %s, want 400", bad, w.Code, w.Body)
		}
	}
	w := do(h, "PUT", "/api/settings", body(nameMatch{" zed ", " Zed "}, nameMatch{"", ""}, nameMatch{"emil.e", "Emil"}), "hunter2")
	if w.Code != 204 {
		t.Fatalf("saving: %d %s", w.Code, w.Body)
	}
	if got := s.conf.Get().OIDC.JellyfinNames; len(got) != 2 || got["zed"] != "Zed" || got["emil.e"] != "Emil" {
		t.Errorf("saved %v", got)
	}
	owner := &browser{h: h, cookies: map[string]string{}}
	for _, c := range w.Result().Cookies() {
		owner.cookies[c.Name] = c.Value
	}
	var got struct {
		OIDC oidcView `json:"oidc"`
	}
	json.Unmarshal(owner.get("GET", "/api/settings").Body.Bytes(), &got)
	if m := got.OIDC.JellyfinNames; len(m) != 2 || m[0].Provider != "emil.e" || m[1].Provider != "zed" {
		t.Errorf("read back %+v", m)
	}
}

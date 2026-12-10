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
	if err := s.conf.Update(func(c *config.Config) error {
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
	r := httptest.NewRequest(method, "http://unified.test"+path, nil)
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

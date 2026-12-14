package server

// Signing in to the web UI with an OpenID Connect provider: the
// authorization code flow with PKCE, a state bound to the browser by a
// cookie, and a nonce in the ID token, whose signature is checked against
// the provider's keys.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"unified/internal/config"
	"unified/internal/jellyfin"
	"unified/internal/store"
)

const (
	webCookie   = "unified_session"
	stateCookie = "unified_oidc_state"
	// How long a sign-in at the provider may take.
	loginWindow = 10 * time.Minute
)

// oidcAuth keeps the provider's metadata, and the sign-ins under way.
type oidcAuth struct {
	mu       sync.Mutex
	issuer   string
	provider *oidc.Provider
	pending  map[string]pendingLogin // by state
}

type pendingLogin struct {
	verifier, nonce string
	at              time.Time
}

func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// providerFor looks up the provider's endpoints and keys, once per issuer;
// a failed lookup is tried again on the next sign-in.
func (a *oidcAuth) providerFor(issuer string) (*oidc.Provider, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.provider != nil && a.issuer == issuer {
		return a.provider, nil
	}
	// The provider keeps this context to fetch its keys later, so it must
	// outlive the request.
	p, err := oidc.NewProvider(oidc.ClientContext(context.Background(), &http.Client{Timeout: 15 * time.Second}), issuer)
	if err != nil {
		return nil, err
	}
	a.issuer, a.provider = issuer, p
	return p, nil
}

func (a *oidcAuth) start(state string, l pendingLogin) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		a.pending = map[string]pendingLogin{}
	}
	for k, p := range a.pending {
		if time.Since(p.at) > loginWindow {
			delete(a.pending, k)
		}
	}
	a.pending[state] = l
}

func (a *oidcAuth) finish(state string) (pendingLogin, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l, ok := a.pending[state]
	delete(a.pending, state)
	return l, ok && time.Since(l.at) <= loginWindow
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// redirectURL is where the provider sends people back: as configured, or
// the address unified was opened at.
func redirectURL(c config.OIDC, r *http.Request) string {
	if c.RedirectURL != "" {
		return c.RedirectURL
	}
	scheme := "http"
	if secureRequest(r) {
		scheme = "https"
	}
	host := r.Host
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		host = h
	}
	return scheme + "://" + host + "/auth/callback"
}

func (s *server) oauthConfig(r *http.Request) (*oauth2.Config, *oidc.Provider, error) {
	c := s.conf.Get().OIDC
	p, err := s.oidc.providerFor(c.Issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("could not reach the OIDC provider at %s: %w", c.Issuer, err)
	}
	return &oauth2.Config{
		ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: redirectURL(c, r), Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
	}, p, nil
}

// loginPage tells someone why signing in did not work, with a way to try
// again.
func loginPage(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sign in - unified</title>
<body style="font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 16px;line-height:1.5">
<h1 style="font-size:1.3rem">Could not sign in</h1><p>%s</p><p><a href="login">Try again</a></p></body>`, html.EscapeString(message))
}

func (s *server) oidcLogin(w http.ResponseWriter, r *http.Request) {
	if !s.conf.Get().OIDC.Enabled() {
		http.NotFound(w, r)
		return
	}
	oc, _, err := s.oauthConfig(r)
	if err != nil {
		loginPage(w, http.StatusBadGateway, err.Error())
		return
	}
	state, nonce, verifier := randomToken(), randomToken(), oauth2.GenerateVerifier()
	s.oidc.start(state, pendingLogin{verifier: verifier, nonce: nonce, at: time.Now()})
	// Ties the sign-in to this browser, so a link to the callback made for
	// someone else's sign-in does not sign this browser in.
	http.SetCookie(w, &http.Cookie{
		Name: stateCookie, Value: state, Path: "/", MaxAge: int(loginWindow.Seconds()),
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, oc.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

func (s *server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	c := s.conf.Get().OIDC
	if !c.Enabled() {
		http.NotFound(w, r)
		return
	}
	if e := r.FormValue("error"); e != "" {
		msg := "The provider refused the sign-in: " + e
		if d := r.FormValue("error_description"); d != "" {
			msg += " (" + d + ")"
		}
		loginPage(w, http.StatusForbidden, msg)
		return
	}
	state := r.FormValue("state")
	cookie, err := r.Cookie(stateCookie)
	if err != nil || state == "" || cookie.Value != state {
		loginPage(w, http.StatusBadRequest, "This sign-in was started in another browser, or took too long.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: "", Path: "/", MaxAge: -1})
	pending, ok := s.oidc.finish(state)
	if !ok {
		loginPage(w, http.StatusBadRequest, "This sign-in has expired, or unified was restarted meanwhile.")
		return
	}
	oc, provider, err := s.oauthConfig(r)
	if err != nil {
		loginPage(w, http.StatusBadGateway, err.Error())
		return
	}
	ctx := oidc.ClientContext(r.Context(), &http.Client{Timeout: 15 * time.Second})
	token, err := oc.Exchange(ctx, r.FormValue("code"), oauth2.VerifierOption(pending.verifier))
	if err != nil {
		loginPage(w, http.StatusBadGateway, "The provider did not complete the sign-in: "+err.Error())
		return
	}
	raw, _ := token.Extra("id_token").(string)
	if raw == "" {
		loginPage(w, http.StatusBadGateway, "The provider sent no ID token.")
		return
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: c.ClientID}).Verify(ctx, raw)
	if err != nil {
		loginPage(w, http.StatusBadGateway, "The provider's ID token is not valid: "+err.Error())
		return
	}
	if idToken.Nonce != pending.nonce {
		loginPage(w, http.StatusBadRequest, "The provider's ID token is for another sign-in.")
		return
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified *bool  `json:"email_verified"`
		Username      string `json:"preferred_username"`
		Name          string `json:"name"`
	}
	if err := idToken.Claims(&claims); err != nil {
		loginPage(w, http.StatusBadGateway, err.Error())
		return
	}
	name, ok := allowedUser(c.Users, claims.Email, claims.EmailVerified, claims.Username)
	if !ok {
		who := cmpOr(claims.Email, claims.Username, idToken.Subject)
		s.run.Warnf("%s signed in with OIDC but is not in [oidc] users", who)
		loginPage(w, http.StatusForbidden, who+" may not use unified. Add them to users under [oidc] in the config.")
		return
	}
	if login, err := s.st.WebLogin(); err != nil {
		loginPage(w, http.StatusInternalServerError, err.Error())
		return
	} else if login.Mode == store.LoginJellyfin {
		s.oidcAsJellyfinUser(w, r, claims.Username)
		return
	}
	name = cmpOr(name, claims.Name, idToken.Subject)
	session := randomToken()
	expires := time.Now().Add(sessionLife)
	if err := s.st.AddWebSession(session, name, expires); err != nil {
		loginPage(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: webCookie, Value: session, Path: "/", Expires: expires,
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	})
	s.run.Logf("%s signed in", name)
	// Back to the app; relative, so a path prefix in front of unified stays.
	w.Header().Set("Location", "../")
	w.WriteHeader(http.StatusFound)
}

// oidcAsJellyfinUser signs in, after the provider did, as the Jellyfin
// user of the same name, as Jellyfin's SSO plugin names them after
// preferred_username: admins get all of the web UI, the rest what members
// may of it.
func (s *server) oidcAsJellyfinUser(w http.ResponseWriter, r *http.Request, username string) {
	c := s.conf.Get()
	if username == "" {
		loginPage(w, http.StatusBadGateway, "The provider did not say your user name (preferred_username), which unified needs to find your Jellyfin account.")
		return
	}
	if c.JellyfinAPIKey == "" {
		loginPage(w, http.StatusInternalServerError, "unified needs jellyfin_api_key to find your Jellyfin account.")
		return
	}
	ju, err := s.jellyfin().UserByName(c.JellyfinAPIKey, username)
	switch {
	case errors.Is(err, jellyfin.ErrNotFound):
		s.run.Warnf("%s signed in with OIDC, but has no Jellyfin account of that name", username)
		loginPage(w, http.StatusForbidden, "There is no Jellyfin account named "+username+". Sign in to Jellyfin once to have it made, or ask whoever runs it.")
		return
	case err != nil:
		loginPage(w, http.StatusBadGateway, fmt.Sprintf("unified could not ask Jellyfin at %s about %s: %v", c.JellyfinURL, username, err))
		return
	case ju.Disabled:
		loginPage(w, http.StatusForbidden, "Your Jellyfin account is disabled.")
		return
	}
	if _, err := s.startMemberSession(w, r, ju, ""); err != nil {
		loginPage(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Admins and members alike go on to the app, which shows each what
	// they may use; relative, so a path prefix in front of unified stays.
	w.Header().Set("Location", "../")
	w.WriteHeader(http.StatusFound)
}

// allowedUser says whether whom the provider signed in may use unified,
// and by which name. Unless the list is empty, their email (if the provider
// has not said it is unverified) or user name must be on it.
func allowedUser(users []string, email string, verified *bool, username string) (string, bool) {
	name := cmpOr(email, username)
	if len(users) == 0 {
		return name, true
	}
	match := func(v string) bool {
		return v != "" && slices.ContainsFunc(users, func(u string) bool { return strings.EqualFold(strings.TrimSpace(u), v) })
	}
	if (verified == nil || *verified) && match(email) {
		return email, true
	}
	if match(username) {
		return username, true
	}
	return name, false
}

func cmpOr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// webUser is who is signed in to the web UI with OIDC, or "" when OIDC is
// off or nobody is.
func (s *server) webUser(r *http.Request) string {
	c, err := r.Cookie(webCookie)
	if err != nil {
		return ""
	}
	name, err := s.st.WebSession(c.Value)
	if err != nil {
		if !errors.Is(err, store.ErrNoSession) {
			s.run.Warnf("checking a web session: %v", err)
		}
		return ""
	}
	return name
}

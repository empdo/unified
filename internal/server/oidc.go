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
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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
	p, err := discover(issuer)
	if err != nil {
		return nil, err
	}
	a.issuer, a.provider = issuer, p
	return p, nil
}

// discover reads a provider's discovery document, at the issuer plus
// /.well-known/openid-configuration, without the cache.
func discover(issuer string) (*oidc.Provider, error) {
	// The provider keeps this context to fetch its keys later, so it must
	// outlive the request.
	return oidc.NewProvider(oidc.ClientContext(context.Background(), &http.Client{Timeout: 15 * time.Second}), issuer)
}

// use makes a provider just looked up the one signed in with, and drops
// sign-ins started with the one before.
func (a *oidcAuth) use(issuer string, p *oidc.Provider) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.issuer, a.provider, a.pending = issuer, p, nil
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
		loginPage(w, http.StatusForbidden, who+" may not use unified. Add them to the allowed users under Settings → Login, or users under [oidc] in the config file.")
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
// preferred_username, or of the name jellyfin_names gives theirs: admins
// get all of the web UI, the rest what members may of it.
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
	account, ok := jellyfinNameFor(c.OIDC.JellyfinNames, username)
	if !ok {
		s.run.Warnf("%s signed in with OIDC, but the Jellyfin account %s is matched to other names under Settings → Login", username, account)
		loginPage(w, http.StatusForbidden, "The Jellyfin account "+account+" is matched to another user name of your provider, so "+username+" can't sign in as it. Ask whoever runs unified to match "+username+" to your Jellyfin account under Settings → Login.")
		return
	}
	ju, err := s.jellyfin().UserByName(c.JellyfinAPIKey, account)
	switch {
	case errors.Is(err, jellyfin.ErrNotFound) && account != username:
		s.run.Warnf("%s signed in with OIDC, matched to the Jellyfin account %s, which does not exist", username, account)
		loginPage(w, http.StatusForbidden, username+" is matched to the Jellyfin account "+account+", but Jellyfin has no account of that name. Ask whoever runs unified to fix the match under Settings → Login.")
		return
	case errors.Is(err, jellyfin.ErrNotFound):
		s.run.Warnf("%s signed in with OIDC, but has no Jellyfin account of that name", username)
		loginPage(w, http.StatusForbidden, "There is no Jellyfin account named "+username+". Sign in to Jellyfin once to have it made, or ask whoever runs unified to match your name to your Jellyfin account.")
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

// jellyfinNameFor is the Jellyfin account a provider's user name signs in
// as: the one the list matches it to, or else the one of the same name,
// regardless of case. A Jellyfin account the list matches names to is
// theirs alone, so that nobody given its name at the provider gets in as
// it: for any other name it reports that account and false.
func jellyfinNameFor(names map[string]string, username string) (string, bool) {
	for from, to := range names {
		if strings.EqualFold(from, username) {
			return to, true
		}
	}
	for _, to := range names {
		if strings.EqualFold(to, username) {
			return to, false
		}
	}
	return username, true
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

// oidcView is the OIDC sign-in as the settings page shows and saves it.
type oidcView struct {
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"clientId"`
	ClientSecret string   `json:"clientSecret"`
	Users        []string `json:"users"`
	RedirectURL  string   `json:"redirectUrl"`
	// Optional: the provider's name on the sign-in page.
	Name string `json:"name"`
	// Provider user names and the Jellyfin accounts they sign in as, where
	// the two differ; in the order the page lists them.
	JellyfinNames []nameMatch `json:"jellyfinNames"`
}

// nameMatch is a provider's user name and the Jellyfin account it signs in as.
type nameMatch struct {
	Provider string `json:"provider"`
	Jellyfin string `json:"jellyfin"`
}

// nameMatches lists jellyfin_names for the settings page, sorted by the
// provider's name, as a map has no order of its own.
func nameMatches(m map[string]string) []nameMatch {
	out := []nameMatch{}
	for from, to := range m {
		out = append(out, nameMatch{from, to})
	}
	slices.SortFunc(out, func(a, b nameMatch) int {
		return strings.Compare(strings.ToLower(a.Provider), strings.ToLower(b.Provider))
	})
	return out
}

// checkOIDC tidies and checks an OIDC sign-in from the settings page:
// an issuer and client ID, or neither to turn it off, and addresses that
// are. Signing in with an issuer it did not sign in with before, the
// provider must answer there, with the provider it found; a mistake
// there would leave nobody able to sign in.
func checkOIDC(v oidcView, old config.OIDC) (config.OIDC, *oidc.Provider, error) {
	c := config.OIDC{
		Issuer: strings.TrimSpace(v.Issuer), ClientID: strings.TrimSpace(v.ClientID),
		ClientSecret: strings.TrimSpace(v.ClientSecret), RedirectURL: strings.TrimSpace(v.RedirectURL),
		Name: strings.TrimSpace(v.Name),
	}
	for _, m := range v.JellyfinNames {
		from, to := strings.TrimSpace(m.Provider), strings.TrimSpace(m.Jellyfin)
		switch {
		case from == "" && to == "":
			continue
		case from == "" || to == "":
			return c, nil, errors.New("each matched name needs both the provider's user name and the Jellyfin account")
		}
		for have := range c.JellyfinNames {
			if strings.EqualFold(have, from) {
				return c, nil, fmt.Errorf("%s is matched twice; give each user name one Jellyfin account", from)
			}
		}
		if c.JellyfinNames == nil {
			c.JellyfinNames = map[string]string{}
		}
		c.JellyfinNames[from] = to
	}
	for _, u := range v.Users {
		if u = strings.TrimSpace(u); u != "" && !slices.ContainsFunc(c.Users, func(o string) bool { return strings.EqualFold(o, u) }) {
			c.Users = append(c.Users, u)
		}
	}
	if (c.Issuer == "") != (c.ClientID == "") {
		return c, nil, errors.New("OIDC needs both the issuer URL and the client ID; empty both to turn it off")
	}
	if c.Issuer != "" && !webAddress(c.Issuer) {
		return c, nil, errors.New("the OIDC issuer URL must start with https:// or http://")
	}
	if utf8.RuneCountInString(c.Name) > 40 {
		return c, nil, errors.New("the provider name is shown on a button: keep it to 40 characters")
	}
	if c.RedirectURL != "" && !webAddress(c.RedirectURL) {
		return c, nil, errors.New("the OIDC redirect URL must start with https:// or http://")
	}
	if !c.Enabled() || old.Enabled() && c.Issuer == old.Issuer {
		return c, nil, nil
	}
	p, err := discover(c.Issuer)
	if err != nil {
		return c, nil, fmt.Errorf("found no OIDC provider at %s (%v); check the issuer URL, which for Pocket ID is its address, such as https://id.example.com", c.Issuer, err)
	}
	return c, p, nil
}

func webAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// oidcSaved puts a change to the OIDC sign-in into effect. When it signs
// in with another provider or client, lets fewer people in, or matches
// names to other Jellyfin accounts, everyone it let in is signed out, and without Jellyfin accounts every other browser
// too, since OIDC then replaces the password. The browser that made the
// change stays signed in, so that a mistake can be put right from it.
func (s *server) oidcSaved(w http.ResponseWriter, r *http.Request, old, now config.OIDC, p *oidc.Provider) {
	if p != nil || !now.Enabled() {
		s.oidc.use(now.Issuer, p)
	}
	if old.Issuer == now.Issuer && old.ClientID == now.ClientID && !narrower(old.Users, now.Users) && maps.Equal(old.JellyfinNames, now.JellyfinNames) {
		return
	}
	jellyfin := s.jellyfinSignIn()
	keep := ""
	if c, err := r.Cookie(webCookie); err == nil {
		if _, err := s.st.WebSession(c.Value); err == nil {
			keep = c.Value
		}
	}
	if err := s.st.EndWebSessions(keep, jellyfin); err != nil {
		s.run.Warnf("signing out browsers after the OIDC change: %v", err)
	}
	// This browser got in some other way, which OIDC now replaces.
	if keep == "" && !jellyfin && now.Enabled() {
		if err := s.startWebSession(w, r, store.PasswordSession); err != nil {
			s.run.Warnf("could not keep this browser signed in: %v", err)
		}
	}
	switch {
	case now.Enabled() && !old.Enabled() && jellyfin:
		s.run.Logf("people can now sign in with OIDC at %s, as their Jellyfin account", now.Issuer)
	case now.Enabled() && !old.Enabled():
		s.run.Logf("the web UI now signs in with OIDC at %s; the password no longer works", now.Issuer)
	case now.Enabled():
		s.run.Logf("the OIDC sign-in changed; browsers signed in with it before are signed out")
	case jellyfin || s.passwordSet():
		s.run.Logf("OIDC sign-in is off")
	default:
		s.run.Warnf("OIDC sign-in is off, and there is no password: anyone who reaches the web UI by a local name can use it")
	}
}

// narrower reports whether a list of who may sign in lets in fewer than
// before.
func narrower(old, now []string) bool {
	if len(now) == 0 {
		return false
	}
	if len(old) == 0 {
		return true
	}
	return slices.ContainsFunc(old, func(o string) bool {
		return !slices.ContainsFunc(now, func(n string) bool { return strings.EqualFold(o, n) })
	})
}

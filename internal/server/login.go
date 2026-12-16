package server

// Signing in to the web UI without OIDC: with a password, kept as an
// Argon2id hash in the database, or with none, as its owner chooses on the
// setup page the first time unified is opened from the network. Later, it
// may sign in with Jellyfin accounts instead: Jellyfin's admins get all of
// the web UI, everyone else what a member may use of it (roles.go), and
// the password, if kept, is the way in for scripts and for when Jellyfin is
// down.

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"unified/internal/config"
	"unified/internal/jellyfin"
	"unified/internal/password"
	"unified/internal/store"
)

// privateHost reports whether a Host header names unified in a way only
// someone on its own network uses: an IP address, localhost, or a local name
// ("nas", "nas.local", "unified.lan", "box.home.arpa"). Without a password,
// unified answers only at such names: a web page elsewhere could otherwise
// point its own public name at unified's address (DNS rebinding) and use
// it from the browser of someone on that network.
func privateHost(host string) bool {
	if localHost(host) {
		return true
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".local", ".lan", ".home", ".internal", ".home.arpa", ".localdomain"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// requireLogin lets through who may use the web UI and its API, saying
// whom a request comes from (withViewer):
//   - signing in with Jellyfin accounts, everyone signed in with one, and
//     with the password if one is kept (see jellyfinGate);
//   - otherwise too, with requests on, people signed in with Jellyfin on the
//     sign-in page, as members, beside the owner's way in (asMember);
//   - with OIDC set up, whom it signed in;
//   - with allow_no_password, everyone, as something in front decides;
//   - with a password, a browser signed in with it, or a script sending it
//     with HTTP basic auth (any user name);
//   - with no password, as chosen, everyone who reaches it by a local name;
//   - before anything is chosen, everyone on this machine, when unified only
//     listens there; otherwise the setup page is all there is.
func (s *server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := s.conf.Get()
		login, err := s.st.WebLogin()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if login.Mode == store.LoginJellyfin {
			s.jellyfinGate(w, r, next, login)
			return
		}
		if c.OIDC.Enabled() {
			if name := s.webUser(r); name != "" {
				next.ServeHTTP(w, withViewer(r, ownerViewer(viaOIDC, name)))
				return
			}
			if s.asMember(w, r, next) {
				return
			}
			signInNeeded(w, r, "oidc", "auth/login")
			return
		}
		owner := withViewer(r, ownerViewer(viaNone, ""))
		if c.AllowNoPassword {
			next.ServeHTTP(w, owner)
			return
		}
		switch login.Mode {
		case store.LoginPassword:
			if _, _, basic := r.BasicAuth(); !basic && !s.passwordSession(r) && s.asMember(w, r, next) {
				return
			}
			if s.passwordSignedIn(w, r, login.Hash) {
				next.ServeHTTP(w, withViewer(r, ownerViewer(viaPassword, "")))
			}
		case store.LoginNone:
			if !privateHost(r.Host) {
				notHere(w, r)
				return
			}
			next.ServeHTTP(w, owner)
		default:
			if !s.exposed && localHost(r.Host) {
				next.ServeHTTP(w, owner)
				return
			}
			if !privateHost(r.Host) {
				notHere(w, r)
				return
			}
			signInNeeded(w, r, "setup", "auth/setup")
		}
	})
}

// asMember lets in, as a member, someone signed in with Jellyfin on the
// sign-in page while Jellyfin accounts are not the way in to all of
// unified: whatever Jellyfin makes them, they may use only what members may
// (roles.go), as the owner chose another way in for admins. It reports
// whether it let them in; without such a sign-in it answers nothing.
func (s *server) asMember(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
	if s.conf.Get().JellyfinURL == "" {
		return false
	}
	u, err := s.member(r)
	if err != nil {
		return false
	}
	u.Admin = false
	next.ServeHTTP(w, withViewer(r, viewer{User: u, Via: viaJellyfin}))
	return true
}

// jellyfinGate lets in everyone signed in with Jellyfin on the sign-in
// page: its admins to all of the web UI, everyone else as members, with
// what rights gives them. Without a Jellyfin sign-in, or beside a member's,
// the password signs in, if one is kept.
func (s *server) jellyfinGate(w http.ResponseWriter, r *http.Request, next http.Handler, login store.WebLogin) {
	u, err := s.member(r)
	switch {
	case err == nil && u.Admin:
		next.ServeHTTP(w, withViewer(r, viewer{User: u, Via: viaJellyfin}))
		return
	case err != nil && !errors.Is(err, errNotSignedIn) && !errors.Is(err, errUserGone):
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if login.Hash != "" {
		_, _, basic := r.BasicAuth()
		if basic || s.passwordSession(r) {
			if s.passwordSignedIn(w, r, login.Hash) {
				next.ServeHTTP(w, withViewer(r, ownerViewer(viaPassword, "")))
			}
			return
		}
	}
	if err != nil {
		signInNeeded(w, r, "jellyfin", "signin/")
		return
	}
	// Signed in, but not as an admin.
	next.ServeHTTP(w, withViewer(r, viewer{User: u, Via: viaJellyfin}))
}

// passwordSession reports whether a browser is signed in with the password.
func (s *server) passwordSession(r *http.Request) bool {
	c, err := r.Cookie(webCookie)
	if err != nil {
		return false
	}
	name, err := s.st.WebSession(c.Value)
	return err == nil && name == store.PasswordSession
}

// signInNeeded sends someone opening the app to a page (relative to the
// app, so a path prefix in front of unified stays), and tells the API's
// callers to go there, which the app does.
func signInNeeded(w http.ResponseWriter, r *http.Request, kind, page string) {
	if r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
		w.Header().Set("Location", page)
		w.WriteHeader(http.StatusFound)
		return
	}
	w.Header().Set("X-Unified-Login", kind)
	writeError(w, http.StatusUnauthorized, errors.New("sign in first"))
}

// notHere refuses a request, without a password, at a name another site
// could be at; see privateHost.
func notHere(w http.ResponseWriter, r *http.Request) {
	msg := fmt.Sprintf("Without a password, unified only answers at its IP address, localhost or a local name such as nas.local, not at %s. "+
		"Open it at one of those, or set a password; if something in front of unified decides who gets in, set allow_no_password = true.", r.Host)
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusForbidden, errors.New(msg))
		return
	}
	page(w, http.StatusForbidden, "Not at this address", "<p>"+html.EscapeString(msg)+"</p>")
}

// passwordSignedIn reports whether a request is signed in with the
// password, by its session or basic auth, and answers it when not.
func (s *server) passwordSignedIn(w http.ResponseWriter, r *http.Request, hash string) bool {
	if s.passwordSession(r) {
		return true
	}
	_, given, ok := r.BasicAuth()
	if !ok {
		signInNeeded(w, r, "password", "auth/password")
		return false
	}
	if ok, wait := s.guesses.try(r); !ok {
		w.Header().Set("Retry-After", retryAfter(wait))
		writeError(w, http.StatusTooManyRequests, errors.New(tooManyGuesses(wait)))
		return false
	}
	if !s.checkPassword(hash, given) {
		writeError(w, http.StatusUnauthorized, errors.New("wrong password"))
		return false
	}
	s.guesses.refund(r)
	return true
}

// checkPassword reports whether a password is the one hashed. Scripts send
// the password with every request, and checking a hash takes a moment by
// design, so a password found right is remembered, by a digest, until the
// password changes.
func (s *server) checkPassword(hash, given string) bool {
	sum := sha256.Sum256([]byte(given))
	key := hash + "\x00" + string(sum[:])
	if _, ok := s.passwordsRight.Load(key); ok {
		return true
	}
	if !password.Check(hash, given) {
		return false
	}
	s.passwordsRight.Store(key, true)
	return true
}

// passwordSet reports whether the web UI signs in with a password, alone
// or beside Jellyfin accounts.
func (s *server) passwordSet() bool {
	login, err := s.st.WebLogin()
	return err == nil && login.Hash != "" && (login.Mode == store.LoginPassword || login.Mode == store.LoginJellyfin)
}

// passwordUsable reports whether the password sign-in page is a way in:
// with a password, unless OIDC signs in instead, or beside Jellyfin
// accounts.
func (s *server) passwordUsable(login store.WebLogin) bool {
	switch login.Mode {
	case store.LoginPassword:
		return !s.conf.Get().OIDC.Enabled()
	case store.LoginJellyfin:
		return login.Hash != ""
	}
	return false
}

// jellyfinSignIn reports whether the web UI signs in with Jellyfin accounts.
func (s *server) jellyfinSignIn() bool {
	login, err := s.st.WebLogin()
	return err == nil && login.Mode == store.LoginJellyfin
}

// setJellyfinSignIn turns signing in with Jellyfin accounts on or off. On,
// it needs Jellyfin to answer to jellyfin_api_key, with which unified looks
// up people signing in with OIDC and checks on everyone signed in. Off, the
// password, if kept, signs in alone, and without one nobody needs to.
func (s *server) setJellyfinSignIn(on bool) error {
	login, err := s.st.WebLogin()
	if err != nil {
		return err
	}
	if !on {
		if login.Mode != store.LoginJellyfin {
			return nil
		}
		login.Mode = store.LoginNone
		if login.Hash != "" {
			login.Mode = store.LoginPassword
		}
		return s.st.SetWebLogin(login)
	}
	c := s.conf.Get()
	if c.JellyfinURL == "" || c.JellyfinAPIKey == "" {
		return errors.New("set the Jellyfin address and an API key first, under Jellyfin")
	}
	jf := jellyfin.New(c.JellyfinURL)
	if _, _, err := jf.ServerInfo(c.JellyfinAPIKey); err != nil {
		if errors.Is(err, jellyfin.ErrDenied) {
			return errors.New("Jellyfin refused the API key; check it under Jellyfin")
		}
		return fmt.Errorf("could not reach Jellyfin at %s: %w", c.JellyfinURL, err)
	}
	if login.Mode == store.LoginPassword || login.Mode == store.LoginJellyfin {
		login.Mode = store.LoginJellyfin
	} else {
		login = store.WebLogin{Mode: store.LoginJellyfin}
	}
	return s.st.SetWebLogin(login)
}

// setPassword makes a new password the web UI's, or with "" none, signing
// out the browsers the old one signed in.
func (s *server) setPassword(pw string) error {
	if pw != "" && len([]rune(pw)) < password.MinLength {
		return fmt.Errorf("the password needs at least %d characters", password.MinLength)
	}
	return s.storePassword(pw)
}

// storePassword is setPassword without the length rule, for a password
// someone already had, which must keep working however short.
func (s *server) storePassword(pw string) error {
	login := store.WebLogin{Mode: store.LoginNone}
	if pw != "" {
		hash, err := password.Hash(pw)
		if err != nil {
			return err
		}
		login = store.WebLogin{Mode: store.LoginPassword, Hash: hash}
	}
	// Beside Jellyfin accounts, the password is only kept or dropped.
	if s.jellyfinSignIn() {
		login.Mode = store.LoginJellyfin
	}
	if err := s.st.SetWebLogin(login); err != nil {
		return err
	}
	s.passwordsRight.Clear()
	return nil
}

// startWebSession signs a browser in to the web UI as name.
func (s *server) startWebSession(w http.ResponseWriter, r *http.Request, name string) error {
	token := randomToken()
	expires := time.Now().Add(sessionLife)
	if err := s.st.AddWebSession(token, name, expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: webCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// backToApp sends a browser from a page under auth/ back to the app.
func backToApp(w http.ResponseWriter) {
	w.Header().Set("Location", "../")
	w.WriteHeader(http.StatusSeeOther)
}

// setupPage asks, before anything is chosen, for a password or for none.
func (s *server) setupPage(w http.ResponseWriter, r *http.Request) {
	if !s.setupOpen(w, r) {
		return
	}
	setupForm(w, http.StatusOK, "")
}

// setupOpen reports whether the setup page may be used, answering when not.
func (s *server) setupOpen(w http.ResponseWriter, r *http.Request) bool {
	c := s.conf.Get()
	login, err := s.st.WebLogin()
	switch {
	case err != nil:
		page(w, http.StatusInternalServerError, "Could not set up", "<p>"+html.EscapeString(err.Error())+"</p>")
		return false
	case login.Mode != "" || c.OIDC.Enabled() || c.AllowNoPassword:
		backToApp(w) // chosen already
		return false
	case !privateHost(r.Host):
		notHere(w, r)
		return false
	}
	return true
}

func setupForm(w http.ResponseWriter, code int, problem string) {
	body := `<p>Choose how to sign in to unified. Whoever opens this page first chooses, so do it now.</p>`
	if problem != "" {
		body += `<p class="problem">` + html.EscapeString(problem) + `</p>`
	}
	body += fmt.Sprintf(`<form method="post" action="setup">
<input type="hidden" name="choice" value="password">
<label>Password<input type="password" name="password" autocomplete="new-password" minlength="%d" required autofocus></label>
<label>Again<input type="password" name="again" autocomplete="new-password" required></label>
<button>Set the password</button>
</form>
<form method="post" action="setup" onsubmit="return confirm('Anyone who can reach unified will be able to use it, and read the API keys in its settings. Go on without a password?')">
<input type="hidden" name="choice" value="none">
<p class="muted">Or, on a network you trust, or behind something that already decides who gets in: <button class="plain">use unified without a password</button>. You can set one later under Settings → Login.</p>
</form>`, password.MinLength)
	page(w, code, "Set up unified", body)
}

// setup takes the choice made on the setup page.
func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	if !s.setupOpen(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<14)
	if err := r.ParseForm(); err != nil {
		setupForm(w, http.StatusBadRequest, "That did not come through; try again.")
		return
	}
	login := store.WebLogin{Mode: store.LoginNone}
	if r.PostForm.Get("choice") != "none" {
		pw := r.PostForm.Get("password")
		switch {
		case len([]rune(pw)) < password.MinLength:
			setupForm(w, http.StatusBadRequest, fmt.Sprintf("The password needs at least %d characters.", password.MinLength))
			return
		case pw != r.PostForm.Get("again"):
			setupForm(w, http.StatusBadRequest, "The two passwords are not the same.")
			return
		}
		hash, err := password.Hash(pw)
		if err != nil {
			setupForm(w, http.StatusInternalServerError, err.Error())
			return
		}
		login = store.WebLogin{Mode: store.LoginPassword, Hash: hash}
	}
	won, err := s.st.ChooseWebLogin(login)
	if err != nil {
		setupForm(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !won {
		backToApp(w) // someone chose a moment earlier
		return
	}
	if login.Mode == store.LoginNone {
		s.run.Warnf("set up to be used without a password, from %s", r.RemoteAddr)
		backToApp(w)
		return
	}
	s.run.Logf("set up with a password, from %s", r.RemoteAddr)
	if err := s.startWebSession(w, r, store.PasswordSession); err != nil {
		s.run.Warnf("could not sign in after setting up: %v", err)
	}
	backToApp(w)
}

// passwordPage asks for the password.
func (s *server) passwordPage(w http.ResponseWriter, r *http.Request) {
	login, err := s.st.WebLogin()
	if err != nil || !s.passwordUsable(login) {
		backToApp(w)
		return
	}
	s.passwordForm(w, http.StatusOK, "")
}

func (s *server) passwordForm(w http.ResponseWriter, code int, problem string) {
	body := ""
	if problem != "" {
		body += `<p class="problem">` + html.EscapeString(problem) + `</p>`
	}
	body += `<form method="post" action="password">
<label>Password<input type="password" name="password" autocomplete="current-password" required autofocus></label>
<button>Sign in</button>
</form>`
	// Someone who only asks for things to watch has no password, but a
	// Jellyfin account, which the sign-in page signs in with.
	if s.jellyfinSignIn() {
		body += `<p class="muted"><a href="../signin/">Sign in with your Jellyfin account instead</a>.</p>`
	} else if s.conf.Get().JellyfinURL != "" {
		body += `<p class="muted">Here to ask for something to watch? <a href="../signin/">Sign in with your Jellyfin account</a>.</p>`
	}
	page(w, code, "Sign in to unified", body)
}

// signIn checks the password from the sign-in page.
func (s *server) signIn(w http.ResponseWriter, r *http.Request) {
	login, err := s.st.WebLogin()
	if err != nil || !s.passwordUsable(login) {
		backToApp(w)
		return
	}
	if ok, wait := s.guesses.try(r); !ok {
		w.Header().Set("Retry-After", retryAfter(wait))
		s.passwordForm(w, http.StatusTooManyRequests, tooManyGuesses(wait))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<14)
	if err := r.ParseForm(); err != nil || !s.checkPassword(login.Hash, r.PostForm.Get("password")) {
		s.passwordForm(w, http.StatusUnauthorized, "Wrong password.")
		return
	}
	s.guesses.refund(r)
	if err := s.startWebSession(w, r, store.PasswordSession); err != nil {
		s.passwordForm(w, http.StatusInternalServerError, err.Error())
		return
	}
	backToApp(w)
}

// signOut ends a browser's sessions, whether OIDC, the password or
// Jellyfin began them.
func (s *server) signOut(w http.ResponseWriter, r *http.Request) {
	s.endSessions(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// adoptConfigPassword takes a password still written in the config, as
// unified kept it before, or given by UNIFIED_PASSWORD, as the web UI's,
// kept as a hash. One from the file is then taken out of it; the variable
// stays the password while it is set, as the container sets it each start.
func (s *server) adoptConfigPassword() error {
	c := s.conf.Get()
	if c.Password == "" {
		return nil
	}
	login, err := s.st.WebLogin()
	if err != nil {
		return err
	}
	if login.Hash == "" || !s.checkPassword(login.Hash, c.Password) {
		if err := s.storePassword(c.Password); err != nil {
			return err
		}
	}
	if config.FromEnv("password") {
		s.run.Logf("UNIFIED_PASSWORD sets the web UI's password, which unified keeps as a hash; the variable can go once unified has started with it")
		return nil
	}
	if err := s.conf.Update(func(c *config.Config) error { c.Password = ""; return nil }); err != nil {
		return fmt.Errorf("taking the password out of the config file: %w", err)
	}
	s.run.Logf("the web UI's password is now kept as a hash in unified's database, and no longer in the config file")
	return nil
}

// page is a page of its own, outside the app: setting up and signing in.
func page(w http.ResponseWriter, code int, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%[1]s</title>
<style>
:root { color-scheme: light dark; --fg: #1d1b18; --bg: #f7f4ee; --muted: #6b655c; --line: #d9d2c5; --accent: #9a3b1b; }
@media (prefers-color-scheme: dark) { :root { --fg: #ece6da; --bg: #17150f; --muted: #a39b8d; --line: #3a362e; --accent: #e07a52; } }
body { font: 16px/1.5 system-ui, sans-serif; color: var(--fg); background: var(--bg); max-width: 26rem; margin: 4rem auto; padding: 0 16px; }
h1 { font-size: 1.4rem; margin: 0 0 1rem; }
label { display: block; margin: 0 0 .9rem; font-weight: 600; }
input { display: block; width: 100%%; box-sizing: border-box; margin-top: .3rem; padding: .55rem .65rem; font: inherit; color: inherit; background: transparent; border: 1px solid var(--line); border-radius: 6px; }
button { font: inherit; font-weight: 600; padding: .55rem 1rem; border: 0; border-radius: 6px; background: var(--accent); color: #fff; cursor: pointer; }
button.plain { padding: 0; background: none; color: var(--accent); font-weight: 400; text-decoration: underline; }
form + form { margin-top: 2rem; padding-top: 1rem; border-top: 1px solid var(--line); }
.muted { color: var(--muted); font-size: .95rem; }
.problem { color: var(--accent); font-weight: 600; }
</style>
<h1>%[1]s</h1>
%[2]s`, html.EscapeString(title), body)
}

// loopbackOnly reports whether a listener only takes connections from this
// machine.
func loopbackOnly(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	return ok && tcp.IP.IsLoopback()
}

// localHost reports whether a Host header names unified in a way no other
// site can: localhost, or an IP address. A browser sends a site's own name
// even when that site's DNS points it at this machine.
func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	// Without a Host at all, as from HTTP/1.0 clients, it is no browser.
	return host == "" || strings.EqualFold(host, "localhost")
}

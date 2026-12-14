package server

// A part of Seerr's API (https://github.com/seerr-team/seerr), so apps made
// for Seerr, such as mako and Streamyfin, can search for movies and shows
// and request them from unified. Users sign in with their account on the
// Jellyfin server in jellyfin_url, as with Seerr. A request adds the title to
// the library as wanted; the library is the list of requests, so what is
// added in the web UI or from a list shows up as requested too.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"

	"unified/internal/config"
	"unified/internal/jellyfin"
	"unified/internal/library"
	"unified/internal/runner"
	"unified/internal/store"
	"unified/internal/tmdb"
)

const (
	// Seerr's own cookie name.
	seerrCookie = "connect.sid"
	sessionLife = 30 * 24 * time.Hour
	// The Seerr version this API follows, for apps that check it.
	seerrVersion = "2.7.3"
)

// Seerr's MediaStatus.
const (
	statusUnknown    = 1
	statusProcessing = 3
	statusPartial    = 4
	statusAvailable  = 5
)

// Seerr's MediaRequestStatus. Requests to unified are approved at once.
const (
	requestApproved  = 2
	requestCompleted = 5
)

// Seerr's Permission flags.
const (
	permAdmin       = 2
	permRequest     = 32
	permAutoApprove = 128
)

func (s *server) seerrRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/status", s.seerrStatus)
	mux.HandleFunc("GET /api/v1/settings/public", s.seerrPublicSettings)
	mux.HandleFunc("POST /api/v1/auth/jellyfin", s.seerrSignIn)
	mux.HandleFunc("POST /api/v1/auth/jellyfin/quickconnect/initiate", s.seerrQuickConnect)
	mux.HandleFunc("POST /api/v1/auth/jellyfin/quickconnect/authenticate", s.seerrQuickConnectDone)
	mux.HandleFunc("POST /api/v1/auth/logout", s.seerrSignOut)
	mux.HandleFunc("GET /api/v1/auth/me", s.signedIn(s.seerrMe))
	mux.HandleFunc("GET /api/v1/user/{id}/quota", s.signedIn(s.seerrQuota))
	mux.HandleFunc("GET /api/v1/search", s.signedIn(s.seerrSearch))
	mux.HandleFunc("GET /api/v1/movie/{id}", s.signedIn(s.seerrMovie))
	mux.HandleFunc("GET /api/v1/tv/{id}", s.signedIn(s.seerrShow))
	mux.HandleFunc("GET /api/v1/tv/{id}/season/{season}", s.signedIn(s.seerrSeason))
	mux.HandleFunc("GET /api/v1/request", s.signedIn(s.seerrRequests))
	mux.HandleFunc("POST /api/v1/request", s.signedIn(s.seerrRequest))
	mux.HandleFunc("GET /api/v1/request/{id}", s.signedIn(s.seerrGetRequest))
	mux.HandleFunc("DELETE /api/v1/request/{id}", s.signedIn(s.seerrWithdraw))
	mux.HandleFunc("DELETE /api/v1/media/{id}/file", s.signedIn(s.seerrDeleteFiles))
	mux.HandleFunc("GET /api/v1/service/{kind}", s.signedIn(s.seerrServices))
	mux.HandleFunc("GET /api/v1/service/{kind}/{id}", s.signedIn(s.seerrService))
	// unified's own, for its requests page (members.go).
	mux.HandleFunc("GET /api/v1/unified/signin", s.memberSignInOptions)
	mux.HandleFunc("GET /api/v1/unified/users", s.memberUsers)
	mux.HandleFunc("GET /api/v1/unified/users/{id}/image", s.memberUserImage)
	mux.HandleFunc("GET /api/v1/unified/library", s.signedIn(s.memberLibrary))
	mux.HandleFunc("DELETE /api/v1/unified/media/{id}", s.signedIn(s.memberRemove))
	mux.HandleFunc("POST /api/v1/unified/media/{id}/seasons/{season}", s.signedIn(s.memberWantSeason))
	mux.HandleFunc("DELETE /api/v1/unified/media/{id}/seasons/{season}", s.signedIn(s.memberRemoveSeason))
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		seerrError(w, http.StatusNotFound, "unified does not offer this part of Seerr's API")
	})
	// Without a Jellyfin server nobody can sign in, so the API is off and
	// apps looking for Seerr here move on.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Apps that run in a browser, such as mako on the web, call from
		// another origin with the session cookie. Only those listed in
		// seerr_origins may: were every origin let in, any page someone
		// signed in here visits could act and read as them, and delete
		// files as a Jellyfin admin.
		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Add("Vary", "Origin")
		}
		switch {
		case origin != "" && s.seerrOriginAllowed(origin):
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type, Accept, X-Api-Key")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		case origin != "" && r.Method == http.MethodOptions:
			seerrError(w, http.StatusForbidden, "This site may not use unified's Seerr API: add its address to seerr_origins in unified's config.")
			return
		default:
			// A page on a site not listed cannot read the answers, but a
			// form on it could still send a request in someone's name.
			// Native apps send no Origin, and pass.
			if err := seerrCrossOrigin.Check(r); err != nil {
				seerrError(w, http.StatusForbidden, "This site may not use unified's Seerr API: add its address to seerr_origins in unified's config.")
				return
			}
		}
		if s.conf.Get().JellyfinURL == "" {
			seerrError(w, http.StatusNotFound, "requests are off: set jellyfin_url in unified's settings")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// seerrCrossOrigin refuses writes from pages on sites not in seerr_origins.
// It lets through requests without an Origin or Sec-Fetch-Site header, as
// apps on phones and TVs send them, and those from unified's own site.
var seerrCrossOrigin = http.NewCrossOriginProtection()

// seerrOriginAllowed reports whether a page at an origin, as browsers send it
// in the Origin header, may call the Seerr API: whether seerr_origins has it.
func (s *server) seerrOriginAllowed(origin string) bool {
	o, err := config.Origin(origin)
	return err == nil && slices.Contains(s.conf.Get().SeerrOrigins, o)
}

// seerrError answers as Seerr does, with a message apps show as it is.
func seerrError(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"message": message})
}

// seerrFail answers with an error as Seerr does, with the status a refusal
// (refuse) carries, or 500.
func seerrFail(w http.ResponseWriter, err error) {
	seerrError(w, errorCode(err), err.Error())
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *server) seerrStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"version": seerrVersion, "commitTag": "unified",
		"updateAvailable": false, "commitsBehind": 0, "restartRequired": false,
	})
}

func (s *server) seerrPublicSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"initialized": true, "applicationTitle": "unified", "applicationUrl": "",
		"mediaServerType": 2, // Jellyfin
		"localLogin":      false, "mediaServerLogin": true,
		// Apps offer 4K when a profile prefers 2160p; a 4K request gets it.
		"movie4kEnabled": s.conf.Get().Profile4K() != nil, "series4kEnabled": s.conf.Get().Profile4K() != nil,
		"partialRequestsEnabled": true, "enableSpecialEpisodes": false,
		"locale": "en", "region": "", "originalLanguage": "",
	})
}

// Signing in.

type seerrUser struct {
	ID               int64  `json:"id"`
	Email            string `json:"email"`
	Username         string `json:"username"`
	JellyfinUsername string `json:"jellyfinUsername"`
	JellyfinUserID   string `json:"jellyfinUserId"`
	DisplayName      string `json:"displayName"`
	Permissions      int    `json:"permissions"`
	UserType         int    `json:"userType"` // 3: Jellyfin
	Avatar           string `json:"avatar"`
}

func newSeerrUser(u store.User) seerrUser {
	perms := permRequest | permAutoApprove
	if u.Admin {
		perms = permAdmin
	}
	return seerrUser{
		ID: u.ID, Email: u.Name, Username: u.Name, JellyfinUsername: u.Name, JellyfinUserID: u.JellyfinID,
		DisplayName: u.Name, Permissions: perms, UserType: 3, Avatar: "",
	}
}

// Who made requests in unified itself, or that came from a list.
var unifiedUser = seerrUser{DisplayName: "unified", Username: "unified", Permissions: permAdmin, UserType: 3}

func (s *server) jellyfin() *jellyfin.Client { return jellyfin.New(s.conf.Get().JellyfinURL) }

func (s *server) seerrSignIn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		seerrError(w, http.StatusBadRequest, "invalid request")
		return
	}
	// Taken before asking Jellyfin, which takes a moment, so guesses sent
	// all at once count too.
	if ok, wait := s.guesses.try(r); !ok {
		w.Header().Set("Retry-After", retryAfter(wait))
		seerrError(w, http.StatusTooManyRequests, tooManyGuesses(wait))
		return
	}
	u, err := s.jellyfin().SignIn(req.Username, req.Password)
	if !errors.Is(err, jellyfin.ErrDenied) {
		s.guesses.refund(r)
	}
	s.startSession(w, r, u, err)
}

func (s *server) seerrQuickConnect(w http.ResponseWriter, r *http.Request) {
	code, secret, err := s.jellyfin().QuickConnect()
	if errors.Is(err, jellyfin.ErrDenied) {
		seerrError(w, http.StatusForbidden, "Quick Connect is turned off on the Jellyfin server")
		return
	}
	if err != nil {
		s.jellyfinError(w, err)
		return
	}
	writeJSON(w, map[string]string{"code": code, "secret": secret})
}

func (s *server) seerrQuickConnectDone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.Secret == "" {
		seerrError(w, http.StatusBadRequest, "invalid request")
		return
	}
	// Not counted as a wrong password: the secret is Jellyfin's own long
	// random one, which nobody guesses, and apps may ask again and again
	// while the code waits to be approved (403).
	u, err := s.jellyfin().QuickConnectUser(req.Secret)
	if errors.Is(err, jellyfin.ErrNotFound) {
		seerrError(w, http.StatusNotFound, "This Quick Connect code is no longer valid. Get a new one.")
		return
	}
	s.startSession(w, r, u, err)
}

// startSession signs in whom Jellyfin accepted, with a session cookie.
func (s *server) startSession(w http.ResponseWriter, r *http.Request, ju jellyfin.User, err error) {
	switch {
	case errors.Is(err, jellyfin.ErrDenied):
		seerrError(w, http.StatusForbidden, "Jellyfin did not accept the sign-in")
		return
	case err != nil:
		s.jellyfinError(w, err)
		return
	}
	// With an API key, unified asks Jellyfin about users with that, and ends
	// the session the sign-in opened at once: it only needed to know who
	// signed in. Without one, it keeps the session's token to ask with.
	keep := ""
	if s.conf.Get().JellyfinAPIKey == "" {
		keep = ju.Token
	} else if ju.Token != "" {
		s.jellyfin().SignOut(ju.Token)
	}
	u, err := s.startMemberSession(w, r, ju, keep)
	if err != nil {
		if keep != "" {
			s.jellyfin().SignOut(keep)
		}
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, newSeerrUser(u))
}

// startMemberSession signs a browser or app in as a Jellyfin user, with a
// session cookie, keeping the token of their Jellyfin session if given.
func (s *server) startMemberSession(w http.ResponseWriter, r *http.Request, ju jellyfin.User, keep string) (store.User, error) {
	u, err := s.st.SaveUser(store.User{JellyfinID: ju.ID, Name: ju.Name, Admin: ju.Admin, CheckedAt: time.Now()})
	if err != nil {
		return u, err
	}
	b := make([]byte, 32)
	rand.Read(b)
	token := hex.EncodeToString(b)
	expires := time.Now().Add(sessionLife)
	if err := s.st.AddSession(token, u.ID, expires, keep); err != nil {
		return u, err
	}
	cookie := &http.Cookie{
		Name: seerrCookie, Value: token, Path: "/", Expires: expires, HttpOnly: true,
		Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	}
	// An app on another site listed in seerr_origins, such as mako in a
	// browser, needs its calls to carry the cookie. Browsers only allow
	// that over HTTPS, and only it gets such a cookie: for everyone else,
	// pages on other sites can't make use of it.
	if cookie.Secure && s.seerrOriginAllowed(r.Header.Get("Origin")) {
		cookie.SameSite = http.SameSiteNoneMode
	}
	http.SetCookie(w, cookie)
	s.run.Logf("%s signed in with Jellyfin", u.Name)
	return u, nil
}

// jellyfinError reports a Jellyfin server unified could not use, naming the
// address set in jellyfin_url, which is the usual culprit.
func (s *server) jellyfinError(w http.ResponseWriter, err error) {
	msg := fmt.Sprintf("unified could not reach Jellyfin at %s (jellyfin_url): %v", s.conf.Get().JellyfinURL, err)
	s.run.Warnf("%s", msg)
	seerrError(w, http.StatusBadGateway, msg)
}

func (s *server) seerrSignOut(w http.ResponseWriter, r *http.Request) {
	s.endSessions(w, r)
	writeJSON(w, map[string]string{"status": "ok"})
}

// endSessions signs a browser out of everything: its session as a Jellyfin
// user, and its web UI session.
func (s *server) endSessions(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(seerrCookie); err == nil {
		token, err := s.st.RemoveSession(c.Value)
		if err != nil {
			s.run.Warnf("could not end a session: %v", err)
		}
		// Signed out everywhere, the user's session in Jellyfin is of no
		// more use either.
		if token != "" {
			if err := s.jellyfin().SignOut(token); err != nil {
				s.run.Warnf("could not end a session in Jellyfin: %v", err)
			}
		}
		http.SetCookie(w, &http.Cookie{Name: seerrCookie, Value: "", Path: "/", MaxAge: -1})
	}
	if c, err := r.Cookie(webCookie); err == nil {
		if err := s.st.RemoveWebSession(c.Value); err != nil {
			s.run.Warnf("could not end a web session: %v", err)
		}
		http.SetCookie(w, &http.Cookie{Name: webCookie, Value: "", Path: "/", MaxAge: -1})
	}
}

// errNotSignedIn is a request without a session as a Jellyfin user.
var errNotSignedIn = errors.New("not signed in")

// member is whom a request is signed in as with Jellyfin. Once Jellyfin's
// word on them is an hour old it is asked again: those it no longer lets
// in get errUserGone, and their sessions end.
func (s *server) member(r *http.Request) (store.User, error) {
	c, err := r.Cookie(seerrCookie)
	if err != nil {
		return store.User{}, errNotSignedIn
	}
	u, err := s.st.SessionUser(c.Value)
	if errors.Is(err, store.ErrNoSession) {
		return u, errNotSignedIn
	}
	if err != nil {
		return u, err
	}
	if time.Since(u.CheckedAt) >= userCheckLife && s.checks.due(u.ID) {
		switch checked, err := s.checkUser(u); {
		case errors.Is(err, errUserGone):
			return u, err
		case errors.Is(err, errCannotCheck):
			// Signed in before tokens were kept, and there is no API
			// key: nothing to ask with, which their next sign-in fixes.
		case err != nil:
			// A short outage should not sign everyone out: they go on
			// with the rights they had, though without deleting files.
			s.run.Warnf("could not check with Jellyfin whether %s may still sign in: %v", u.Name, err)
		default:
			u = checked
		}
	}
	return u, nil
}

// signedIn passes on requests from a signed-in user; others get a 401, which
// apps take as the sign to sign in.
func (s *server) signedIn(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.member(r)
		switch {
		case errors.Is(err, errNotSignedIn):
			seerrError(w, http.StatusUnauthorized, "You do not have permission to access this endpoint")
		case errors.Is(err, errUserGone):
			seerrError(w, http.StatusUnauthorized, "Your Jellyfin account may no longer sign in here.")
		case err != nil:
			seerrError(w, http.StatusInternalServerError, err.Error())
		default:
			next(w, r, u)
		}
	}
}

func (s *server) seerrMe(w http.ResponseWriter, r *http.Request, u store.User) {
	writeJSON(w, newSeerrUser(u))
}

// What the library has of a title, in Seerr's terms.

type seerrMediaInfo struct {
	ID               int64             `json:"id"`
	TMDBID           int               `json:"tmdbId"`
	MediaType        string            `json:"mediaType"`
	Status           int               `json:"status"`
	Status4k         int               `json:"status4k"`
	DownloadStatus   []seerrDownload   `json:"downloadStatus"`
	DownloadStatus4k []seerrDownload   `json:"downloadStatus4k"`
	Requests         []seerrRequestOut `json:"requests,omitempty"`
	Seasons          []seerrSeason     `json:"seasons"`
}

type seerrSeason struct {
	ID           int64 `json:"id"`
	SeasonNumber int   `json:"seasonNumber"`
	Status       int   `json:"status"`
	Status4k     int   `json:"status4k"`
}

// seerrDownload is one entry of Radarr's or Sonarr's queue as Seerr passes
// it on. A season pack has one per episode, all with the torrent's size.
type seerrDownload struct {
	ExternalID              int64            `json:"externalId"`
	Title                   string           `json:"title"`
	Status                  string           `json:"status"`
	MediaType               string           `json:"mediaType"`
	Size                    int64            `json:"size"`
	SizeLeft                int64            `json:"sizeLeft"`
	TimeLeft                string           `json:"timeLeft,omitempty"`
	EstimatedCompletionTime *time.Time       `json:"estimatedCompletionTime,omitempty"`
	Episode                 *seerrEpisodeRef `json:"episode,omitempty"`
}

type seerrEpisodeRef struct {
	SeasonNumber  int `json:"seasonNumber"`
	EpisodeNumber int `json:"episodeNumber"`
}

type seerrSeasonRequest struct {
	ID           int `json:"id"`
	SeasonNumber int `json:"seasonNumber"`
	Status       int `json:"status"`
}

type seerrRequestOut struct {
	ID          int64                `json:"id"`
	Status      int                  `json:"status"`
	Type        string               `json:"type"`
	Is4k        bool                 `json:"is4k"`
	Media       *seerrMediaInfo      `json:"media,omitempty"`
	RequestedBy seerrUser            `json:"requestedBy"`
	ModifiedBy  *seerrUser           `json:"modifiedBy"`
	Seasons     []seerrSeasonRequest `json:"seasons"`
	// Its quality profile, numbered as /service lists them.
	ProfileID int `json:"profileId,omitempty"`
}

func seerrType(kind string) string {
	if kind == "show" {
		return "tv"
	}
	return "movie"
}

// mediaStatus is where a title stands. A movie, or a season, is available
// once everything of it that has aired is in the library, partly available
// with some of it, and processing while some of it is wanted.
func mediaStatus(m store.Media, items []store.Item, sp *seasonSplit) (status int, seasons []seerrSeason) {
	today := time.Now().Format("2006-01-02")
	type tally struct{ imported, active, airedMissing int }
	bySeason := map[int]*tally{}
	var order []int
	for _, it := range items {
		n := sp.season(it.Season, it.Episode)
		t := bySeason[n]
		if t == nil {
			t = &tally{}
			bySeason[n] = t
			order = append(order, n)
		}
		// A file in the library counts, also while a better one is wanted.
		if it.State == store.Imported || it.Path != "" {
			t.imported++
			continue
		}
		switch it.State {
		case store.Wanted, store.Downloading:
			t.active++
		}
		if !m.IsShow() || (it.AirDate != "" && it.AirDate <= today) {
			t.airedMissing++
		}
	}
	statusOf := func(t *tally) int {
		switch {
		case t.imported > 0 && t.airedMissing == 0:
			return statusAvailable
		case t.imported > 0:
			return statusPartial
		case t.active > 0:
			return statusProcessing
		}
		return statusUnknown
	}
	if !m.IsShow() {
		if t := bySeason[0]; t != nil {
			return statusOf(t), []seerrSeason{}
		}
		return statusUnknown, []seerrSeason{}
	}
	sort.Ints(order)
	seasons = []seerrSeason{}
	var available, some, processing, counted int
	for _, n := range order {
		t := bySeason[n]
		st := statusOf(t)
		seasons = append(seasons, seerrSeason{ID: m.ID*1000 + int64(n), SeasonNumber: n, Status: st, Status4k: statusUnknown})
		if n == 0 {
			continue
		}
		switch st {
		case statusAvailable:
			available++
			some++
		case statusPartial:
			some++
		case statusProcessing:
			processing++
		}
		// Seasons not out yet don't keep a show from being available.
		if t.imported > 0 || t.airedMissing > 0 {
			counted++
		}
	}
	switch {
	case counted > 0 && available >= counted:
		return statusAvailable, seasons
	case some > 0:
		return statusPartial, seasons
	case processing > 0:
		return statusProcessing, seasons
	}
	return statusUnknown, seasons
}

// request is what the library wants of a title, as a Seerr request: one
// per title, with the seasons that have anything wanted or in the library.
// Without any, there is no request.
func request(m store.Media, items []store.Item, sp *seasonSplit) (seerrRequestOut, bool) {
	type tally struct{ any, active bool }
	bySeason := map[int]*tally{}
	var order []int
	for _, it := range items {
		if it.State == store.Ignored {
			continue
		}
		n := sp.season(it.Season, it.Episode)
		t := bySeason[n]
		if t == nil {
			t = &tally{}
			bySeason[n] = t
			order = append(order, n)
		}
		t.any = true
		t.active = t.active || it.State != store.Imported
	}
	if len(order) == 0 {
		return seerrRequestOut{}, false
	}
	sort.Ints(order)
	req := seerrRequestOut{ID: m.ID, Status: requestCompleted, Type: seerrType(m.Kind), RequestedBy: unifiedUser, Seasons: []seerrSeasonRequest{}}
	for _, n := range order {
		st := requestCompleted
		if bySeason[n].active {
			st = requestApproved
			req.Status = requestApproved
		}
		if m.IsShow() {
			req.Seasons = append(req.Seasons, seerrSeasonRequest{ID: int(m.ID)*1000 + n, SeasonNumber: n, Status: st})
		}
	}
	return req, true
}

// downloads lists the running and queued downloads of each title, by its
// library id.
func (s *server) downloads() map[int64][]runner.Progress {
	st := s.run.Snapshot()
	out := map[int64][]runner.Progress{}
	for _, p := range slices.Concat(st.Active, st.Queued) {
		out[p.MediaID] = append(out[p.MediaID], p)
	}
	return out
}

func (s *server) downloadStatus(m store.Media, running []runner.Progress, sp *seasonSplit) []seerrDownload {
	out := []seerrDownload{}
	now := time.Now()
	for _, p := range running {
		d := seerrDownload{
			ExternalID: p.ID, Title: p.Name, Status: p.Status, MediaType: seerrType(m.Kind),
			Size: p.Total, SizeLeft: max(p.Total-p.Done, 0),
		}
		if p.Rate > 0 && d.SizeLeft > 0 {
			left := time.Duration(float64(d.SizeLeft) / p.Rate * float64(time.Second)).Round(time.Second)
			eta := now.Add(left)
			d.EstimatedCompletionTime = &eta
			d.TimeLeft = fmt.Sprintf("%02d:%02d:%02d", int(left.Hours()), int(left.Minutes())%60, int(left.Seconds())%60)
		}
		if !m.IsShow() {
			out = append(out, d)
			continue
		}
		items, _ := s.st.DownloadItems(p.ID)
		for _, it := range items {
			e := d
			sn, ep := sp.of(it.Season, it.Episode)
			e.Episode = &seerrEpisodeRef{sn, ep}
			out = append(out, e)
		}
		if len(items) == 0 {
			out = append(out, d)
		}
	}
	return out
}

// mediaInfo is what the library has of a title, or nil when it is not in it.
func (s *server) mediaInfo(kind string, tmdbID int, running map[int64][]runner.Progress) (*seerrMediaInfo, error) {
	id := s.st.MediaByTMDB(kind, tmdbID)
	if id == 0 {
		return nil, nil
	}
	m, err := s.st.Media(id)
	if err != nil {
		return nil, err
	}
	return s.mediaInfoOf(m, running, true)
}

func (s *server) mediaInfoOf(m store.Media, running map[int64][]runner.Progress, withRequests bool) (*seerrMediaInfo, error) {
	items, err := s.st.Items(m.ID)
	if err != nil {
		return nil, err
	}
	sp := s.splitOf(m)
	status, seasons := mediaStatus(m, items, sp)
	info := &seerrMediaInfo{
		ID: m.ID, TMDBID: m.TMDBID, MediaType: seerrType(m.Kind), Status: status, Status4k: statusUnknown,
		DownloadStatus: s.downloadStatus(m, running[m.ID], sp), DownloadStatus4k: []seerrDownload{}, Seasons: seasons,
	}
	// Unified has one library: a title in the 4K profile is its 4K copy too.
	if s.is4K(m) {
		info.Status4k, info.DownloadStatus4k = status, info.DownloadStatus
		for i := range info.Seasons {
			info.Seasons[i].Status4k = info.Seasons[i].Status
		}
	}
	if withRequests {
		info.Requests = []seerrRequestOut{}
		if req, ok := s.requestOf(m, items); ok {
			info.Requests = append(info.Requests, req)
		}
	}
	return info, nil
}

// Search and details, from TMDB in Seerr's shape.

func tmdbImage(path string) string {
	if path == "" {
		return ""
	}
	return "https://image.tmdb.org/t/p/original" + path
}

func nilIfEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (s *server) titleView(kind string, t tmdb.Title, info *seerrMediaInfo) map[string]any {
	v := map[string]any{
		"id": t.ID, "mediaType": seerrType(kind), "overview": t.Overview,
		"posterPath": nullable(t.PosterPath), "backdropPath": nullable(t.BackdropPath),
		"voteAverage": t.VoteAverage, "voteCount": t.VoteCount, "popularity": t.Popularity,
		"originalLanguage": t.Language, "genreIds": nilIfEmpty(t.GenreIDs),
		"mediaInfo": info,
	}
	if kind == "show" {
		v["name"], v["originalName"], v["firstAirDate"] = t.Name, t.OriginalName, t.FirstAirDate
	} else {
		v["title"], v["originalTitle"], v["releaseDate"] = t.Title, t.OriginalTitle, t.ReleaseDate
	}
	return v
}

// nullable is a TMDB image path, or null when there is none, as Seerr gives.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *server) seerrSearch(w http.ResponseWriter, r *http.Request, _ store.User) {
	page, _ := strconv.Atoi(r.FormValue("page"))
	page = max(page, 1)
	results, pages, total, err := tmdb.New(s.conf.Get().TMDBKey).SearchAll(r.FormValue("query"), page)
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	running := s.downloads()
	out := []map[string]any{}
	for _, t := range results {
		switch t.MediaType {
		case "movie", "tv":
			kind := "movie"
			if t.MediaType == "tv" {
				kind = "show"
			}
			info, err := s.mediaInfo(kind, t.ID, running)
			if err != nil {
				seerrError(w, http.StatusInternalServerError, err.Error())
				return
			}
			out = append(out, s.titleView(kind, t, info))
		case "person":
			out = append(out, map[string]any{
				"id": t.ID, "mediaType": "person", "name": t.Name,
				"profilePath": nullable(t.ProfilePath), "popularity": t.Popularity, "knownFor": []any{},
			})
		}
	}
	writeJSON(w, map[string]any{"page": page, "totalPages": pages, "totalResults": total, "results": out})
}

func (s *server) tmdbError(w http.ResponseWriter, err error) {
	if errors.Is(err, tmdb.ErrNotFound) {
		seerrError(w, http.StatusNotFound, "Unable to retrieve details")
		return
	}
	seerrError(w, http.StatusInternalServerError, err.Error())
}

func (s *server) details(w http.ResponseWriter, r *http.Request, kind string) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		seerrError(w, http.StatusBadRequest, "invalid id")
		return
	}
	t, err := tmdb.New(s.conf.Get().TMDBKey).Title(kind, id)
	if err != nil {
		s.tmdbError(w, err)
		return
	}
	info, err := s.mediaInfo(kind, id, s.downloads())
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	v := s.titleView(kind, t, info)
	delete(v, "genreIds")
	v["genres"], v["status"], v["tagline"] = nilIfEmpty(t.Genres), t.Status, t.Tagline
	if kind == "movie" {
		v["runtime"] = t.Runtime
	} else {
		sp := s.seasonSplit(id)
		seasons := []map[string]any{}
		numSeasons := t.NumSeasons
		for _, sn := range t.Seasons {
			if sp != nil && sn.Number > 0 {
				continue
			}
			seasons = append(seasons, map[string]any{
				"id": sn.ID, "seasonNumber": sn.Number, "name": sn.Name, "overview": sn.Overview,
				"posterPath": nullable(sn.PosterPath), "airDate": nullable(sn.AirDate), "episodeCount": sn.EpisodeCount,
			})
		}
		if sp != nil {
			from := map[int]tmdb.SeasonSummary{}
			for _, sn := range t.Seasons {
				from[sn.Number] = sn
			}
			for _, sn := range sp.seasons {
				// The first takes the TMDB season's overview; the rest have none.
				overview := ""
				if sn.Number == 1 {
					overview = from[sn.From].Overview
				}
				seasons = append(seasons, map[string]any{
					"id": splitSeasonID(id, sn.Number), "seasonNumber": sn.Number, "name": sn.Name, "overview": overview,
					"posterPath": nullable(from[sn.From].PosterPath), "airDate": nullable(sn.AirDate), "episodeCount": sn.Episodes,
				})
			}
			numSeasons = len(sp.seasons)
		}
		v["seasons"], v["numberOfSeasons"], v["numberOfEpisodes"] = seasons, numSeasons, t.NumEpisodes
		v["nextEpisodeToAir"], v["lastEpisodeToAir"] = episodeView(t.NextEpisode, sp), episodeView(t.LastEpisode, sp)
	}
	writeJSON(w, v)
}

// splitSeasonID is an id for a season a split shows, which TMDB has none
// for; far above TMDB's own season ids.
func splitSeasonID(showID, season int) int { return 1<<30 + showID*1000 + season }

func episodeView(e *tmdb.EpisodeDetails, sp *seasonSplit) any {
	if e == nil {
		return nil
	}
	sn, ep := sp.of(e.Season, e.Number)
	return map[string]any{
		"id": e.ID, "seasonNumber": sn, "episodeNumber": ep, "name": e.Name,
		"overview": e.Overview, "airDate": nullable(e.AirDate), "stillPath": nullable(tmdbImage(e.StillPath)),
		"voteAverage": e.VoteAverage,
	}
}

func (s *server) seerrMovie(w http.ResponseWriter, r *http.Request, _ store.User) {
	s.details(w, r, "movie")
}

func (s *server) seerrShow(w http.ResponseWriter, r *http.Request, _ store.User) {
	s.details(w, r, "show")
}

func (s *server) seerrSeason(w http.ResponseWriter, r *http.Request, _ store.User) {
	id, err1 := strconv.Atoi(r.PathValue("id"))
	n, err2 := strconv.Atoi(r.PathValue("season"))
	if err1 != nil || err2 != nil {
		seerrError(w, http.StatusBadRequest, "invalid id")
		return
	}
	c := tmdb.New(s.conf.Get().TMDBKey)
	if sp := s.seasonSplit(id); sp != nil && n > 0 {
		s.splitSeason(w, c, id, n, sp)
		return
	}
	season, err := c.Season(id, n)
	if err != nil {
		s.tmdbError(w, err)
		return
	}
	episodes := []any{}
	for _, e := range season.Episodes {
		episodes = append(episodes, episodeView(&e, nil))
	}
	writeJSON(w, map[string]any{
		"id": season.ID, "seasonNumber": season.Number, "name": season.Name, "overview": season.Overview,
		"posterPath": nullable(season.PosterPath), "airDate": nullable(season.AirDate), "episodes": episodes,
	})
}

// Requests.

// seerrRequests lists the library as requests, newest first.
func (s *server) seerrRequests(w http.ResponseWriter, r *http.Request, _ store.User) {
	take, err := strconv.Atoi(r.FormValue("take"))
	if err != nil || take <= 0 {
		take = 10
	}
	skip, _ := strconv.Atoi(r.FormValue("skip"))
	skip = max(skip, 0)
	filter := r.FormValue("filter")
	media, err := s.st.AllMedia()
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	running := s.downloads()
	var all []seerrRequestOut
	for i := len(media) - 1; i >= 0; i-- {
		m := media[i]
		items, err := s.st.Items(m.ID)
		if err != nil {
			seerrError(w, http.StatusInternalServerError, err.Error())
			return
		}
		req, ok := s.requestOf(m, items)
		if !ok {
			continue
		}
		info, err := s.mediaInfoOf(m, running, false)
		if err != nil {
			seerrError(w, http.StatusInternalServerError, err.Error())
			return
		}
		switch filter {
		case "", "all":
		case "approved", "processing":
			if req.Status != requestApproved {
				continue
			}
		case "available", "completed":
			if req.Status != requestCompleted {
				continue
			}
		case "unavailable":
			if req.Status != requestApproved || info.Status == statusAvailable {
				continue
			}
		default: // pending, failed, declined, deleted: none of these here
			continue
		}
		req.Media = info
		all = append(all, req)
	}
	page := all[min(skip, len(all)):min(skip+take, len(all))]
	writeJSON(w, map[string]any{
		"pageInfo": map[string]int{
			"pages": (len(all) + take - 1) / take, "pageSize": take, "results": len(all), "page": skip/take + 1,
		},
		"results": nilIfEmpty(page),
	})
}

func (s *server) requestFor(w http.ResponseWriter, r *http.Request) (store.Media, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		seerrError(w, http.StatusBadRequest, "invalid id")
		return store.Media{}, false
	}
	m, err := s.st.Media(id)
	if err != nil {
		seerrError(w, http.StatusNotFound, "Request not found.")
		return store.Media{}, false
	}
	return m, true
}

func (s *server) writeRequest(w http.ResponseWriter, code int, m store.Media) {
	items, err := s.st.Items(m.ID)
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	req, ok := s.requestOf(m, items)
	if !ok {
		seerrError(w, http.StatusNotFound, "Request not found.")
		return
	}
	req.Media, err = s.mediaInfoOf(m, s.downloads(), false)
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONStatus(w, code, req)
}

func (s *server) seerrGetRequest(w http.ResponseWriter, r *http.Request, _ store.User) {
	if m, ok := s.requestFor(w, r); ok {
		s.writeRequest(w, http.StatusOK, m)
	}
}

// seasonList is a request's seasons: "all", or a list of season numbers.
func seasonList(raw json.RawMessage) (all bool, seasons map[int]bool, err error) {
	if len(raw) == 0 || string(raw) == `"all"` || string(raw) == "null" {
		return true, nil, nil
	}
	var list []int
	if err := json.Unmarshal(raw, &list); err != nil {
		return false, nil, errors.New(`seasons must be "all" or a list of season numbers`)
	}
	seasons = map[int]bool{}
	for _, n := range list {
		// unified leaves specials out of the library.
		if n > 0 {
			seasons[n] = true
		}
	}
	if len(seasons) == 0 {
		return false, nil, errors.New("no seasons to request; specials (season 0) can't be requested")
	}
	return false, seasons, nil
}

// seerrRequest adds a movie or show to the library, wanting the movie or the
// asked-for seasons, which unified then searches for and downloads. A show
// already in the library gets the episodes TMDB has added since.
func (s *server) seerrRequest(w http.ResponseWriter, r *http.Request, u store.User) {
	var req struct {
		MediaType string          `json:"mediaType"`
		MediaID   int             `json:"mediaId"`
		Seasons   json.RawMessage `json:"seasons"`
		// 4K: the first quality profile preferring 2160p. A profileId, one
		// of those /service lists, picks one itself.
		Is4k      bool `json:"is4k"`
		ProfileID int  `json:"profileId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		seerrError(w, http.StatusBadRequest, "invalid request")
		return
	}
	var kind string
	switch req.MediaType {
	case "movie":
		kind = "movie"
	case "tv":
		kind = "show"
	default:
		seerrError(w, http.StatusBadRequest, `mediaType must be "movie" or "tv"`)
		return
	}
	cfg := s.conf.Get()
	profile := ""
	switch {
	case req.ProfileID > 0:
		if req.ProfileID > len(cfg.Profiles) {
			seerrError(w, http.StatusBadRequest, fmt.Sprintf("no quality profile %d", req.ProfileID))
			return
		}
		profile = cfg.Profiles[req.ProfileID-1].ID
	case req.Is4k:
		p := cfg.Profile4K()
		if p == nil {
			seerrError(w, http.StatusBadRequest, "unified has no quality profile for 4K")
			return
		}
		profile = p.ID
	}
	all, seasons, err := seasonList(req.Seasons)
	if kind == "show" && err != nil {
		seerrError(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := s.requestTitle(u, kind, req.MediaID, all, seasons, profile)
	if err != nil {
		seerrFail(w, err)
		return
	}
	s.writeRequest(w, http.StatusCreated, m)
}

// requestTitle adds a movie or show to the library for someone who asks for
// it, wanting the movie, or all of a show's seasons or those listed, as
// Seerr's apps are shown them (seasonSplit). A show already in the library
// gets the episodes TMDB has added since. Asked for in a quality profile
// other than its own, a title in the library is replaced in that one; ""
// keeps its profile, and gives a new title the default. Whoever asks takes
// every season they asked for as theirs, and is refused at their space
// limit. The Seerr API asks with it, and so do members in the web UI.
func (s *server) requestTitle(u store.User, kind string, tmdbID int, all bool, seasons map[int]bool, profile string) (store.Media, error) {
	cfg := s.conf.Get()
	var sp *seasonSplit
	if kind == "show" {
		sp = s.seasonSplit(tmdbID)
	}

	// What was wanted or in the library before, to tell whether the request
	// adds anything.
	before := map[[2]int]bool{}
	// Asked for in another profile, as 4K, a title in the library gets that
	// profile, and what it has is replaced in its quality, as Seerr would add
	// a 4K copy; its files stay until then. Worked out here, done only once
	// the request is allowed.
	var upgradeIDs []int64
	upgradeSeasons := map[int]bool{}
	existing := int64(0)
	if id := s.st.MediaByTMDB(kind, tmdbID); id != 0 {
		existing = id
		items, err := s.st.Items(id)
		if err != nil {
			return store.Media{}, err
		}
		for _, it := range items {
			before[[2]int{it.Season, it.Episode}] = it.State != store.Ignored
		}
		if m, err := s.st.Media(id); err == nil && profile != "" && cfg.Profile(m.Profile).ID != profile {
			m.Profile = profile
			for _, it := range library.Upgradable(cfg, s.st, m, items) {
				upgradeIDs = append(upgradeIDs, it.ID)
				upgradeSeasons[sp.season(it.Season, it.Episode)] = true
			}
		}
	}
	// Seasons are asked for as the Seerr app was shown them.
	want := func(season, episode int) bool {
		return kind == "movie" || all || seasons[sp.season(season, episode)]
	}
	pick, err := tmdb.New(cfg.TMDBKey).Details(kind, tmdbID)
	if errors.Is(err, tmdb.ErrNotFound) {
		return store.Media{}, refuse(http.StatusNotFound, "Unable to retrieve details")
	}
	if err != nil {
		return store.Media{}, err
	}
	// Seerr refuses a request that asks for nothing new before changing
	// anything; here that is only known for titles already in the library.
	if len(before) > 0 && kind == "movie" && before[[2]int{0, 0}] && len(upgradeIDs) == 0 {
		return store.Media{}, refuse(http.StatusConflict, requestExists)
	}
	if err := s.spaceLeft(u); err != nil {
		return store.Media{}, err
	}
	if len(upgradeIDs) > 0 {
		if err := s.st.SetProfile(existing, profile); err != nil {
			return store.Media{}, err
		}
		if err := s.st.WantUpgrade(upgradeIDs); err != nil {
			return store.Media{}, err
		}
	}
	id, _, _, err := library.Add(cfg, s.st, kind, pick, profile, want)
	if err != nil {
		return store.Media{}, err
	}
	// Brought into the library by this request, it is the requester's,
	// not the owner's (see store.AddMedia).
	if existing == 0 {
		if err := s.st.HandOver(id); err != nil {
			s.run.Warnf("could not record who requested %s: %v", pick.Title, err)
		}
	}
	m, err := s.st.Media(id)
	if err != nil {
		return store.Media{}, err
	}
	items, err := s.st.Items(id)
	if err != nil {
		return store.Media{}, err
	}
	var added []store.Item
	for _, it := range items {
		if it.State == store.Wanted && !before[[2]int{it.Season, it.Episode}] && want(it.Season, it.Episode) {
			added = append(added, it)
		}
	}
	if len(added) == 0 && len(upgradeIDs) == 0 {
		return store.Media{}, refuse(http.StatusConflict, requestExists)
	}
	// Every season asked for is theirs too, also what of it someone else
	// wanted first: its files count towards their space.
	var asked []int
	for _, it := range items {
		if n := tvdbSeason(it); it.State != store.Ignored && want(it.Season, it.Episode) && !slices.Contains(asked, n) {
			asked = append(asked, n)
		}
	}
	if err := s.st.AddSeasonRequests(id, u.ID, asked); err != nil {
		s.run.Warnf("could not record what %s requested of %s: %v", u.Name, m.Title, err)
	}
	s.spaceChanged()
	if len(upgradeIDs) > 0 {
		s.record(store.EventAdded, id, library.Describe(m, nil),
			fmt.Sprintf("requested by %s in %s: %d files to replace", u.Name, cfg.Profile(profile).Name, len(upgradeIDs)))
		s.run.Logf("%s requested %s in %s", u.Name, m.Title, cfg.Profile(profile).Name)
	}
	if len(added) > 0 {
		s.record(store.EventAdded, id, library.Describe(m, added), "requested by "+u.Name)
		s.run.Logf("%s requested %s", u.Name, library.Describe(m, added))
	}
	// For quotas: a movie counts 1, a show the seasons added or upgraded.
	count := 1
	if kind == "show" {
		distinct := maps.Clone(upgradeSeasons)
		for _, it := range added {
			distinct[sp.season(it.Season, it.Episode)] = true
		}
		count = len(distinct)
	}
	if err := s.st.LogRequest(u.ID, id, kind, count, time.Now()); err != nil {
		s.run.Warnf("could not log the request of %s: %v", m.Title, err)
	}
	s.run.Wake()
	return m, nil
}

// requestExists is Seerr's answer to a request that asks for nothing new,
// which its apps know.
const requestExists = "Request for this media already exists."

// spaceFull is the answer to a request from someone at their space limit.
const spaceFull = "You're out of space. Remove something you asked for to make room, then ask again."

// seerrWithdraw, for admins, stops wanting what of a title is not in the
// library yet, and stops its downloads. A title with nothing in the library
// is removed from it, as though never requested. Others may withdraw their
// own request where someone else wants the title too (withdraw): it stays
// for the others.
func (s *server) seerrWithdraw(w http.ResponseWriter, r *http.Request, u store.User) {
	m, ok := s.requestFor(w, r)
	if !ok {
		return
	}
	if !u.Admin {
		// Seerr lets people withdraw their own requests only while they
		// await approval, and requests here are approved at once; what
		// only they asked for they remove on unified's own pages instead.
		items, err := s.st.Items(m.ID)
		if err != nil {
			seerrError(w, http.StatusInternalServerError, err.Error())
			return
		}
		reqs, err := s.st.Requesters()
		if err != nil {
			seerrError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !yoursOf(viewer{User: u, Via: viaJellyfin}, reqs, m, items, nil).CanWithdraw {
			seerrError(w, http.StatusForbidden, "You do not have permission to delete this request.")
			return
		}
		if err := s.withdraw(u, m, items, reqs, store.WholeTitle); err != nil {
			seerrFail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	items, err := s.st.Items(m.ID)
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var downloading []int64
	inLibrary := false
	for _, it := range items {
		switch it.State {
		case store.Wanted:
			// First, so nothing new is grabbed meanwhile.
			if err := s.st.SetItemWanted(it.ID, false); err != nil {
				seerrError(w, http.StatusInternalServerError, err.Error())
				return
			}
		case store.Downloading:
			downloading = append(downloading, it.ID)
		case store.Imported:
			inLibrary = true
		}
	}
	if err := s.run.CancelItems(r.Context(), m.ID, downloading); err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !inLibrary {
		if err := s.run.Remove(r.Context(), m.ID, false, true); err != nil {
			seerrError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.run.Logf("%s withdrew the request for %s", u.Name, m.Title)
	w.WriteHeader(http.StatusNoContent)
}

// seerrDeleteFiles is Seerr's "remove from Radarr/Sonarr": it stops the
// downloads of a title and deletes its files. The title stays in the
// library, no longer wanted.
func (s *server) seerrDeleteFiles(w http.ResponseWriter, r *http.Request, u store.User) {
	if !u.Admin {
		seerrError(w, http.StatusForbidden, "You do not have permission to delete media.")
		return
	}
	// Deleted files are gone for good, so Jellyfin is asked again whether
	// they are still an admin, however recently it was, and without its
	// answer nothing is deleted.
	u, err := s.checkUser(u)
	switch {
	case errors.Is(err, errUserGone):
		seerrError(w, http.StatusUnauthorized, "Your Jellyfin account may no longer sign in here.")
		return
	case errors.Is(err, errCannotCheck):
		seerrError(w, http.StatusForbidden, "Sign in again before deleting media, so that unified can check with Jellyfin that you are an admin.")
		return
	case err != nil:
		s.run.Warnf("could not check with Jellyfin whether %s is still an admin: %v", u.Name, err)
		seerrError(w, http.StatusServiceUnavailable, "unified could not check with Jellyfin that you are still an admin, so it deleted nothing. Try again later.")
		return
	case !u.Admin:
		seerrError(w, http.StatusForbidden, "You do not have permission to delete media.")
		return
	}
	m, ok := s.requestFor(w, r)
	if !ok {
		return
	}
	if err := s.run.Remove(r.Context(), m.ID, true, false); err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.run.Logf("%s deleted the files of %s", u.Name, m.Title)
	w.WriteHeader(http.StatusNoContent)
}

// Seerr's apps list Radarr and Sonarr servers and their quality profiles to
// pick from when requesting. Unified is one server for both, its profiles
// numbered from 1 in their order in the settings.

func (s *server) seerrServer(kind string) (map[string]any, bool) {
	c := s.conf.Get()
	dir := c.MoviesDir
	switch kind {
	case "radarr":
	case "sonarr":
		dir = c.TVDir
	default:
		return nil, false
	}
	return map[string]any{
		"id": 0, "name": "unified", "is4k": false, "isDefault": true,
		"activeDirectory": dir, "activeProfileId": 1, "activeTags": []int{},
	}, true
}

func (s *server) seerrServices(w http.ResponseWriter, r *http.Request, _ store.User) {
	srv, ok := s.seerrServer(r.PathValue("kind"))
	if !ok {
		seerrError(w, http.StatusNotFound, "no such service")
		return
	}
	writeJSON(w, []any{srv})
}

func (s *server) seerrService(w http.ResponseWriter, r *http.Request, _ store.User) {
	srv, ok := s.seerrServer(r.PathValue("kind"))
	if !ok || r.PathValue("id") != "0" {
		seerrError(w, http.StatusNotFound, "no such service")
		return
	}
	profiles := []map[string]any{}
	for i, p := range s.conf.Get().Profiles {
		profiles = append(profiles, map[string]any{"id": i + 1, "name": p.Name})
	}
	writeJSON(w, map[string]any{
		"server": srv, "profiles": profiles,
		"rootFolders":      []map[string]any{{"id": 1, "path": srv["activeDirectory"], "freeSpace": 0, "totalSpace": 0}},
		"languageProfiles": []any{}, "tags": []any{},
	})
}

// seerrProfileID is a quality profile's number in /service, from 1.
func seerrProfileID(c *config.Config, profile string) int {
	id := c.Profile(profile).ID
	for i, p := range c.Profiles {
		if p.ID == id {
			return i + 1
		}
	}
	return 1
}

// requestOf is what the library wants of a title as a Seerr request, with
// its quality profile.
func (s *server) requestOf(m store.Media, items []store.Item) (seerrRequestOut, bool) {
	req, ok := request(m, items, s.splitOf(m))
	if ok {
		req.ProfileID = seerrProfileID(s.conf.Get(), m.Profile)
		req.Is4k = s.is4K(m)
		if u, found, err := s.st.Requester(m.ID); err == nil && found {
			req.RequestedBy = newSeerrUser(u)
		}
	}
	return req, ok
}

// is4K reports whether a title has the profile 4K requests get.
func (s *server) is4K(m store.Media) bool {
	c := s.conf.Get()
	p4k := c.Profile4K()
	return p4k != nil && c.Profile(m.Profile).ID == p4k.ID
}

// splitOf is how a title's seasons are shown: nil for a movie.
func (s *server) splitOf(m store.Media) *seasonSplit {
	if !m.IsShow() {
		return nil
	}
	return s.seasonSplit(m.TMDBID)
}

// splitSeason answers for season n as a split shows it, from the TMDB
// seasons its episodes are in.
func (s *server) splitSeason(w http.ResponseWriter, c *tmdb.Client, id, n int, sp *seasonSplit) {
	if n > len(sp.seasons) {
		seerrError(w, http.StatusNotFound, "Unable to retrieve details")
		return
	}
	var from []int
	for k, to := range sp.shown {
		if to[0] == n && !slices.Contains(from, k[0]) {
			from = append(from, k[0])
		}
	}
	sort.Ints(from)
	type shown struct {
		ep int
		e  tmdb.EpisodeDetails
	}
	var eps []shown
	poster := ""
	for _, tn := range from {
		season, err := c.Season(id, tn)
		if err != nil {
			s.tmdbError(w, err)
			return
		}
		if tn == sp.seasons[n-1].From {
			poster = season.PosterPath
		}
		for _, e := range season.Episodes {
			if sn, ep := sp.of(e.Season, e.Number); sn == n {
				eps = append(eps, shown{ep, e})
			}
		}
	}
	sort.Slice(eps, func(i, j int) bool { return eps[i].ep < eps[j].ep })
	episodes := []any{}
	for _, e := range eps {
		episodes = append(episodes, episodeView(&e.e, sp))
	}
	sn := sp.seasons[n-1]
	writeJSON(w, map[string]any{
		"id": splitSeasonID(id, n), "seasonNumber": n, "name": sn.Name, "overview": "",
		"posterPath": nullable(poster), "airDate": nullable(sn.AirDate), "episodes": episodes,
	})
}

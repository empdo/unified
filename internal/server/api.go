// Package server is unified's web side: the API the web UI uses, the part
// of Seerr's API that request apps use, and signing in. It translates HTTP
// and holds nothing else. What runs beside the download loop (list syncs,
// subtitles, Jellyfin updates, poster art, space) lives in its own packages,
// which Serve wires together.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"unified/internal/art"
	"unified/internal/config"
	"unified/internal/disk"
	"unified/internal/importer"
	"unified/internal/jellysync"
	"unified/internal/library"
	"unified/internal/lists"
	"unified/internal/notify"
	"unified/internal/password"
	"unified/internal/release"
	"unified/internal/runner"
	"unified/internal/space"
	"unified/internal/store"
	"unified/internal/subfinder"
	"unified/internal/tmdb"
	"unified/internal/torznab"
)

type server struct {
	conf *config.Live
	st   *store.Store
	run  *runner.Runner
	// The web UI's files: index.html and its assets.
	ui fs.FS

	// One scan of the library folders at a time.
	scanMu sync.Mutex

	// What runs beside the download loop, which the handlers ask or tell.
	subs     *subfinder.Finder
	jelly    *jellysync.Sync
	listSync *lists.Syncer
	// How much space the people who request take; see the space package.
	space *space.Tracker

	// Sign-ins to the web UI with OIDC.
	oidc oidcAuth

	// The last storage report; walking the library takes a moment.
	storageMu   sync.Mutex
	storageAt   time.Time
	storageLast []folderView

	// How shows' seasons are shown to Seerr apps; see seasonSplit.
	splits splitCache
	// When Seerr API users were last checked with Jellyfin; see checkUser.
	checks userChecks

	// Whether the web UI listens on more than this machine's loopback
	// address, so that others on the network can reach it.
	exposed bool
	// Wrong passwords per address; see guessLimiter.
	guesses guessLimiter
	// Passwords found right, by digest; see checkPassword.
	passwordsRight sync.Map
}

// wireServices makes the services that run beside the download loop, and
// joins them: the subtitles the finder saves are reported to Jellyfin.
func (s *server) wireServices() {
	s.subs = subfinder.New(s.conf.Get, s.st, s.run.Logf, s.run.Warnf)
	s.jelly = jellysync.New(s.conf.Get, s.run.Warnf)
	s.listSync = lists.New(s.conf.Get, s.st, s.run)
	s.space = space.New(s.st, s.downloads, s.run.Warnf)
	s.subs.Changed = s.jelly.Changed
}

// Serve runs unified as a service until ctx ends: the download loop, the
// web UI (its files in ui) and API at addr, and what runs beside them.
func Serve(ctx context.Context, st *store.Store, addr string, ui fs.FS) error {
	conf, err := config.NewLive(config.DefaultPath())
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	r, err := runner.New(ctx, conf.Get, st)
	if err != nil {
		ln.Close()
		return err
	}
	defer r.Close()
	s := &server{conf: conf, st: st, run: r, ui: ui}
	s.wireServices()
	s.exposed = !loopbackOnly(ln.Addr())
	r.OnImported = func(ids []int64) { go s.subs.FindForItems(ctx, ids) }
	r.OnChanged = s.jelly.Changed
	r.SetHold(s.space.Hold)
	// Only the header read and idle keep-alive connections are limited. A whole-
	// request ReadTimeout or a WriteTimeout would cut off the handlers that run
	// for a long time (release search, scan, subtitle search, indexer tests).
	srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go srv.Serve(ln)
	go art.Fill(ctx, conf.Get, st, r.Warnf)
	go s.listSync.Every(ctx, lists.Interval)
	go s.subs.SweepEvery(ctx, subfinder.SweepInterval)
	r.Logf("web UI at http://%s", ln.Addr())
	if err := s.adoptConfigPassword(); err != nil {
		r.Warnf("could not take over the password from the config: %v", err)
	}
	if login, err := st.WebLogin(); err == nil && login.Mode == "" && s.exposed {
		if c := conf.Get(); !c.OIDC.Enabled() && !c.AllowNoPassword {
			r.Warnf("no password chosen yet: whoever first opens the web UI sets one, or chooses none; open it now at http://%s/", ln.Addr())
		}
	}

	err = r.Run(true)
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdown)
	return err
}

// apiRoutes is the web UI's API and its files, and who may use each (see
// roles.go). Members may use only what is marked forMembers, and those
// handlers keep them to their rules; mark a new endpoint forAdmins unless
// members need it, and TestRouteRights will want to hear of it.
func (s *server) apiRoutes() []apiRoute {
	f := func(h http.HandlerFunc) http.Handler { return h }
	return []apiRoute{
		// Who is signed in, and what unified is doing.
		{"GET /api/me", f(s.me), forMembers},
		{"GET /api/status", f(s.status), forMembers},
		// The library, and getting and removing what is in it.
		{"GET /api/library", f(s.library), forMembers},
		{"POST /api/media", f(s.addMedia), forMembers},
		{"GET /api/media/{id}", f(s.media), forMembers},
		{"DELETE /api/media/{id}", f(s.removeMedia), forMembers},
		{"DELETE /api/media/{id}/files", f(s.deleteFiles), forAdmins},
		{"POST /api/media/{id}/seasons/{season}", f(s.wantSeason), forMembers},
		{"DELETE /api/media/{id}/seasons/{season}", f(s.removeSeasonOf), forMembers},
		// Taking back one's own request for what others want too, which
		// deletes nothing; removing is the two above.
		{"DELETE /api/media/{id}/request", f(s.withdrawTitle), forMembers},
		{"DELETE /api/media/{id}/seasons/{season}/request", f(s.withdrawSeason), forMembers},
		{"PUT /api/media/{id}/profile", f(s.setProfile), forAdmins},
		{"POST /api/media/{id}/upgrade", f(s.upgradeMedia), forAdmins},
		{"GET /api/profiles", f(s.profiles), forMembers},
		{"DELETE /api/media/{id}/seasons/{season}/files", f(s.deleteSeasonFiles), forAdmins},
		{"POST /api/media/{id}/seasons/{season}/cancel", f(s.cancelSeason), forMembers},
		{"POST /api/items/{id}", f(s.wantItem), forAdmins},
		{"DELETE /api/items/{id}/files", f(s.deleteItemFiles), forAdmins},
		// Subtitles: members may add them, not delete them.
		{"GET /api/items/{id}/subtitles", f(s.itemSubtitles), forMembers},
		{"GET /api/items/{id}/subtitles/search", f(s.searchSubtitles), forMembers},
		{"POST /api/items/{id}/subtitles", f(s.downloadSubtitle), forMembers},
		{"POST /api/items/{id}/subtitles/find", f(s.findSubtitles), forMembers},
		{"DELETE /api/items/{id}/subtitles/{file}", f(s.deleteSubtitle), forAdmins},
		{"POST /api/media/{id}/subtitles/find", f(s.findMediaSubtitles), forMembers},
		{"GET /api/media/{id}/subtitles/job", f(s.subtitleJob), forMembers},
		// Finding movies and shows.
		{"GET /api/find", f(s.find), forMembers},
		{"GET /api/frontpage", f(s.frontPage), forMembers},
		{"GET /api/calendar", f(s.calendar), forMembers},
		{"GET /api/discover", f(s.discover), forMembers},
		{"GET /api/history", f(s.history), forMembers},
		// Downloads: members may watch one while it downloads.
		{"GET /api/downloads/{id}/stream", f(s.streamFiles), forMembers},
		{"GET /api/releases", f(s.releases), forAdmins},
		{"POST /api/releases/grab", f(s.grabRelease), forAdmins},
		{"POST /api/search", f(s.searchNow), forAdmins},
		{"POST /api/downloads/{id}/fail", f(s.failDownload), forAdmins},
		{"GET /api/blocklist", f(s.blocklist), forAdmins},
		{"POST /api/blocklist/remove", f(s.unblock), forAdmins},
		// Settings and the rest of running unified. Lists stay with admins:
		// what they bring is downloaded by itself, past anyone's space limit.
		{"GET /api/settings", f(s.settings), forAdmins},
		{"PUT /api/settings", f(s.saveSettings), forAdmins},
		{"GET /api/users", f(s.users), forAdmins},
		{"PUT /api/users/{id}", f(s.saveUser), forAdmins},
		{"POST /api/indexers/test", f(s.testIndexer), forAdmins},
		{"POST /api/notify/test", f(s.testNotify), forAdmins},
		{"POST /api/jellyfin/test", f(s.testJellyfin), forAdmins},
		{"PUT /api/login/jellyfin", f(s.putJellyfinSignIn), forAdmins},
		{"GET /api/storage", f(s.storage), forAdmins},
		{"GET /api/debug/peers", f(s.debugPeers), forAdmins},
		{"GET /api/debug/memory", f(s.debugMemory), forAdmins},
		{"POST /api/scan", f(s.scan), forAdmins},
		{"POST /api/scan/import", f(s.scanImport), forAdmins},
		{"GET /api/lists", f(s.lists), forAdmins},
		{"POST /api/lists", f(s.addList), forAdmins},
		{"DELETE /api/lists/{id}", f(s.removeList), forAdmins},
		{"POST /api/lists/{id}/sync", f(s.syncListNow), forAdmins},
		{"/api/", f(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusNotFound, errors.New("no such API endpoint"))
		}), forMembers},
		// The app itself, which holds nothing private.
		{"/", http.FileServerFS(s.ui), forMembers},
	}
}

func (s *server) routes() http.Handler {
	api := http.NewServeMux()
	table := s.apiRoutes()
	for _, rt := range table {
		api.Handle(rt.pattern, rt.handler)
	}

	// Browsers send the web UI's password, or its sign-in cookie, along with
	// requests made by pages on any site, so a page elsewhere could change
	// things here in the name of whoever opens it. POST, PUT, PATCH and
	// DELETE from pages on other sites are refused, by Sec-Fetch-Site or
	// else Origin. Scripts send neither header, and pass.
	sameSite := http.NewCrossOriginProtection()
	sameSite.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusForbidden, errors.New("refused: the request came from a page on another site"))
	}))

	outer := http.NewServeMux()
	outer.HandleFunc("GET /health", s.health)
	// Players open these without signing in: the secret in the link is
	// what lets them (see stream.go).
	outer.HandleFunc("GET /stream/{token}/playlist.m3u", s.streamPlaylist)
	outer.HandleFunc("GET /stream/{token}/{file}/{name}", s.stream)
	outer.HandleFunc("GET /auth/login", s.oidcLogin)
	outer.HandleFunc("GET /auth/callback", s.oidcCallback)
	// So that a page elsewhere can't sign people out either.
	outer.Handle("POST /auth/logout", sameSite.Handler(http.HandlerFunc(s.signOut)))
	// Setting up, the first time, and signing in with the password.
	outer.HandleFunc("GET /auth/setup", s.setupPage)
	outer.Handle("POST /auth/setup", sameSite.Handler(http.HandlerFunc(s.setup)))
	outer.HandleFunc("GET /auth/password", s.passwordPage)
	outer.Handle("POST /auth/password", sameSite.Handler(http.HandlerFunc(s.signIn)))
	// For apps made for Seerr; they sign in with Jellyfin, not the password.
	// Web apps on other sites use it too, so seerrRoutes decides itself
	// which sites may.
	outer.Handle("/api/v1/", s.seerrRoutes())
	// The sign-in page, for people who sign in with Jellyfin (members.go),
	// and the scripts, styles and fonts it shares with the app, which hold
	// nothing private.
	outer.HandleFunc("GET /signin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "signin/")
		w.WriteHeader(http.StatusMovedPermanently)
	})
	outer.Handle("GET /signin/", http.FileServerFS(s.ui))
	outer.Handle("GET /assets/", noListing(http.FileServerFS(s.ui)))
	// The requests page was folded into the app; its links go to the
	// sign-in page, which sends whoever is signed in on to the app.
	outer.HandleFunc("GET /requests", toSignIn)
	outer.HandleFunc("GET /requests/{rest...}", toSignIn)
	outer.Handle("/", sameSite.Handler(s.requireLogin(rights(api, table))))
	return outer
}

// toSignIn sends an old link to the requests page, from before it was
// folded into the app, to the sign-in page, relative to where it points, so
// a path prefix in front of unified stays.
func toSignIn(w http.ResponseWriter, r *http.Request) {
	up := strings.Repeat("../", strings.Count(r.URL.Path, "/")-1)
	w.Header().Set("Location", up+"signin/")
	w.WriteHeader(http.StatusMovedPermanently)
}

// noListing serves files, but not lists of a folder's files.
func noListing(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// health is for container health checks: 200 while unified does its work,
// 503 while the VPN is down or the database fails. The database failing
// counts, as nothing is grabbed or imported meanwhile, though the web UI
// and the downloads go on. Docker marks a container unhealthy only after
// three failed checks in a row, so a moment's lock does not count, and it
// does not restart an unhealthy container by itself.
func (s *server) health(w http.ResponseWriter, r *http.Request) {
	code, msg := healthOf(s.run.Snapshot())
	if code != http.StatusOK {
		http.Error(w, msg, code)
		return
	}
	fmt.Fprintln(w, msg)
}

// healthOf is the answer to a health check, given where the runner stands.
func healthOf(st runner.Status) (code int, msg string) {
	if st.VPNErr != "" {
		return http.StatusServiceUnavailable, st.VPNErr
	}
	if st.DBErr != "" {
		// Anyone may ask, so without paths.
		return http.StatusServiceUnavailable, "database: " + redact(st.DBErr)
	}
	return http.StatusOK, "ok"
}

// record adds an event to the history. A failure is only logged: the
// history is a record of what happened, not what makes it happen.
func (s *server) record(event string, mediaID int64, title, detail string) {
	if err := s.st.AddEvent(event, mediaID, title, detail); err != nil {
		s.run.Warnf("could not add to the history: %v", err)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// fail answers with an error, with the status a refusal (refuse) carries,
// or 500.
func fail(w http.ResponseWriter, err error) {
	writeError(w, errorCode(err), err)
}

// refusal is a request refused, or that failed, with the status to answer
// it with and a message for people. What both the web UI's API and the
// Seerr API do returns one, and each answers it in its own way.
type refusal struct {
	code int
	msg  string
}

func (e *refusal) Error() string { return e.msg }

// refuse is a refusal with a status and a message.
func refuse(code int, msg string) error { return &refusal{code, msg} }

// errorCode is the status to answer an error with: a refusal's own, or 500.
func errorCode(err error) int {
	if r, ok := errors.AsType[*refusal](err); ok {
		return r.code
	}
	return http.StatusInternalServerError
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	// A form on another site can send text/plain or form data without the
	// browser asking first, but not JSON. Should a request from one ever get
	// past the check in routes, it is still refused here. The web UI always
	// says it sends JSON.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, errors.New("send the body as JSON, with Content-Type: application/json"))
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request: %w", err))
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid %s", name))
	}
	return id, err == nil
}

// Status and downloads.

type downloadView struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	st := s.run.Snapshot()
	st.Log = st.Log[:min(len(st.Log), 50)]
	dls, err := s.st.RecentInactive(20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	recent := make([]downloadView, 0, len(dls))
	for _, d := range dls {
		recent = append(recent, downloadView{d.ID, d.Name, d.State})
	}
	if st.Active == nil {
		st.Active = []runner.Progress{}
	}
	if st.Seeding == nil {
		st.Seeding = []runner.Progress{}
	}
	if st.Queued == nil {
		st.Queued = []runner.Progress{}
	}
	if st.Log == nil {
		st.Log = []string{}
	}
	if viewerOf(r).member() {
		st = redactStatus(st)
	}
	writeJSON(w, map[string]any{
		"status": st,
		"recent": recent,
		"tmdb":   s.conf.Get().TMDBKey != "",
		// Who is signed in with OIDC or Jellyfin, "" otherwise.
		"user":      s.signedInAs(r),
		"indexers":  len(s.conf.Get().Indexers),
		"seedRatio": s.conf.Get().SeedRatio,
		// Movies and episodes imported since midnight, for the dateline.
		"arrivedToday": s.st.CountEvents(store.EventImported, midnight(time.Now())),
	})
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func (s *server) searchNow(w http.ResponseWriter, r *http.Request) {
	s.run.SearchAll()
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) failDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	s.run.Fail(id)
	w.WriteHeader(http.StatusNoContent)
}

type blockView struct {
	Name   string    `json:"name"`
	Reason string    `json:"reason"`         // "" for entries from before reasons were kept
	At     time.Time `json:"at,omitzero"`    // when it was blocked, if known
	Until  time.Time `json:"until,omitzero"` // when it is let go; absent for good
}

// blocklist lists the releases that are never grabbed by themselves.
func (s *server) blocklist(w http.ResponseWriter, r *http.Request) {
	entries, err := s.st.Blocklist()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	out := []blockView{}
	for _, e := range entries {
		out = append(out, blockView{e.Name, e.Reason, e.At, e.Until})
	}
	writeJSON(w, out)
}

// unblock takes releases off the blocklist. The items they were for are
// looked for again when their turn comes, or at once with Search now.
func (s *server) unblock(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Names []string `json:"names"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.st.Unblock(req.Names); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	for _, n := range req.Names {
		s.run.Logf("took %s off the blocklist", n)
	}
	w.WriteHeader(http.StatusNoContent)
}

// Library.

type mediaView struct {
	ID       int64          `json:"id"`
	Kind     string         `json:"kind"`
	TMDBID   int            `json:"tmdbId"`
	Title    string         `json:"title"`
	Year     int            `json:"year"`
	Poster   string         `json:"poster"` // full image URL, "" when unknown
	Overview string         `json:"overview,omitempty"`
	Profile  string         `json:"profile"` // quality profile id
	Counts   map[string]int `json:"counts"`  // items per state
	// When something of it was last imported, if within newFor.
	ArrivedAt time.Time `json:"arrivedAt,omitzero"`
}

// How long a movie or show counts as new after something of it arrived.
const newFor = 7 * 24 * time.Hour

func newMediaView(m store.Media, items []store.Item) mediaView {
	v := mediaView{
		ID: m.ID, Kind: m.Kind, TMDBID: m.TMDBID, Title: m.Title, Year: m.Year,
		Poster: tmdb.ImageURL(m.Poster, "w342"), Profile: m.Profile, Counts: map[string]int{},
	}
	for _, it := range items {
		v.Counts[it.State]++
	}
	return v
}

func (s *server) library(w http.ResponseWriter, r *http.Request) {
	media, err := s.st.AllMedia()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	arrived, err := s.st.LastEvents(store.EventImported, time.Now().Add(-newFor))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	who := viewerOf(r)
	reqs, err := s.st.Requesters()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	names, err := s.requesterNames(who)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	type entry struct {
		mediaView
		yoursView
	}
	out := []entry{}
	for i := len(media) - 1; i >= 0; i-- {
		items, err := s.st.Items(media[i].ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		v := newMediaView(media[i], items)
		v.ArrivedAt = arrived[media[i].ID]
		out = append(out, entry{v, yoursOf(who, reqs, media[i], items, names)})
	}
	writeJSON(w, out)
}

type itemView struct {
	ID int64 `json:"id"`
	// In TheTVDB's numbering, which splits into seasons what TMDB keeps in
	// one, as for much anime; TMDB's when they don't differ.
	Season  int `json:"season"`
	Episode int `json:"episode"`
	// TMDB's numbering, "S01E29", when it differs.
	TMDB    string `json:"tmdb,omitempty"`
	Title   string `json:"title"`
	AirDate string `json:"airDate"`
	State   string `json:"state"`
	Path    string `json:"path,omitempty"`
	// The download bringing it, while it is downloading.
	DownloadID int64 `json:"downloadId,omitempty"`
	// Where the search for it stands, while it is wanted.
	Search *runner.ItemSearch `json:"search,omitempty"`
	// Its subtitles, once in the library.
	Subtitles *subtitleView `json:"subtitles,omitempty"`
}

type seasonView struct {
	Number   int        `json:"number"`
	Episodes []itemView `json:"episodes"`
}

// newItemView is an item as the UI shows it, without its search and
// subtitles, which the caller adds.
func newItemView(it store.Item) itemView {
	season, episode := it.TVDB()
	iv := itemView{ID: it.ID, Season: season, Episode: episode, Title: it.Title, AirDate: it.AirDate, State: it.State, Path: it.Path}
	if season != it.Season || episode != it.Episode {
		iv.TMDB = fmt.Sprintf("S%02dE%02d", it.Season, it.Episode)
	}
	if it.State == store.Downloading {
		iv.DownloadID = it.Download.Int64
	}
	return iv
}

func (s *server) media(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	who := viewerOf(r)
	reqs, err := s.st.Requesters()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	names, err := s.requesterNames(who)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	v := newMediaView(m, items)
	v.Overview = m.Overview
	out := struct {
		mediaView
		yoursView
		Movie   *itemView    `json:"movie,omitempty"`
		Seasons []seasonView `json:"seasons"`
		// The latest search for its missing subtitles, while running and a
		// while after.
		SubtitleJob *subfinder.Job `json:"subtitleJob"`
		// Files in the library not in the resolution its profile prefers
		// most, which Upgrade would replace, by season (0 for a movie).
		Upgradable     map[int]int `json:"upgradable"`
		BestResolution string      `json:"bestResolution"`
	}{
		mediaView: v, yoursView: yoursOf(who, reqs, m, items, names),
		Seasons: []seasonView{}, SubtitleJob: s.subs.Job(id), Upgradable: map[int]int{},
	}
	if who.member() {
		out.SubtitleJob = redactJob(out.SubtitleJob)
	}
	cfg := s.conf.Get()
	if top := cfg.Profile(m.Profile).Resolutions; len(top) > 0 {
		out.BestResolution = top[0]
	}
	for _, it := range library.Upgradable(cfg, s.st, m, items) {
		out.Upgradable[it.Season]++
	}
	searches := s.run.Searches()
	for _, it := range items {
		iv := newItemView(it)
		season := iv.Season
		if search, ok := searches[it.ID]; ok && it.State == store.Wanted {
			iv.Search = &search
		}
		iv.Subtitles = s.subtitleView(it)
		if who.member() {
			redactItem(&iv)
		}
		if !m.IsShow() {
			out.Movie = &iv
			break
		}
		i := slices.IndexFunc(out.Seasons, func(sv seasonView) bool { return sv.Number == season })
		if i < 0 {
			i = len(out.Seasons)
			out.Seasons = append(out.Seasons, seasonView{Number: season})
		}
		out.Seasons[i].Episodes = append(out.Seasons[i].Episodes, iv)
	}
	// In order, should TVDB's numbering not follow TMDB's.
	sort.Slice(out.Seasons, func(i, j int) bool { return out.Seasons[i].Number < out.Seasons[j].Number })
	for _, sv := range out.Seasons {
		sort.SliceStable(sv.Episodes, func(i, j int) bool { return sv.Episodes[i].Episode < sv.Episodes[j].Episode })
	}
	writeJSON(w, out)
}

// addMedia adds a movie or show to the library, wanting all of it with
// wantAll. For members, adding is asking (memberAdd).
func (s *server) addMedia(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind    string `json:"kind"`
		TMDBID  int    `json:"tmdbId"`
		WantAll bool   `json:"wantAll"`
		// A quality profile id; "" keeps the default, or what it had.
		Profile string `json:"profile"`
		// For members, a show's seasons to ask for instead of all, as the
		// Seerr API numbers them.
		Seasons []int `json:"seasons"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Kind != "movie" && req.Kind != "show" {
		writeError(w, http.StatusBadRequest, errors.New(`kind must be "movie" or "show"`))
		return
	}
	who := viewerOf(r)
	if who.member() {
		s.memberAdd(w, who, req.Kind, req.TMDBID, req.WantAll, req.Seasons)
		return
	}
	existing := s.st.MediaByTMDB(req.Kind, req.TMDBID)
	cfg := s.conf.Get()
	pick, err := tmdb.New(cfg.TMDBKey).Details(req.Kind, req.TMDBID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if req.Profile != "" && cfg.Profile(req.Profile).ID != req.Profile {
		writeError(w, http.StatusBadRequest, fmt.Errorf("no quality profile %q", req.Profile))
		return
	}
	id, _, _, err := library.Add(cfg, s.st, req.Kind, pick, req.Profile, func(int, int) bool { return req.WantAll })
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	detail := ""
	if who.jellyfin() {
		// An admin signed in with Jellyfin adds it as their own, not the
		// owner's, which store.AddMedia makes every new title.
		if existing == 0 {
			if err := s.st.HandOver(id); err != nil {
				s.run.Warnf("could not record who added %s: %v", m.Title, err)
			}
		}
		detail = "added by " + who.Name
	}
	s.record(store.EventAdded, id, library.Describe(m, nil), detail)
	s.wantedBy(who, m, store.WholeTitle)
	s.run.Wake()
	writeJSON(w, map[string]int64{"id": id})
}

// memberAdd is a member adding a movie or show: asking for it as through
// the Seerr API (requestTitle), the movie, all of a show with wantAll, or
// the seasons listed, in the default quality profile and within their space.
func (s *server) memberAdd(w http.ResponseWriter, who viewer, kind string, tmdbID int, wantAll bool, list []int) {
	all := kind == "movie" || wantAll && len(list) == 0
	var seasons map[int]bool
	if !all {
		seasons = map[int]bool{}
		for _, n := range list {
			// unified leaves specials out of the library.
			if n > 0 {
				seasons[n] = true
			}
		}
		if len(seasons) == 0 {
			writeError(w, http.StatusBadRequest, errors.New("Choose the seasons you want."))
			return
		}
	}
	m, err := s.requestTitle(who.User, kind, tmdbID, all, seasons, "")
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]int64{"id": m.ID})
}

// removeMedia removes a movie or show from the library, and with ?files=1
// deletes its files too. Members may remove only what they alone asked
// for, and its files always go with it; what others want too they may
// withdraw from instead (withdrawTitle).
func (s *server) removeMedia(w http.ResponseWriter, r *http.Request) {
	if who := viewerOf(r); who.member() {
		m, items, reqs, err := s.titleFor(r)
		if err == nil {
			err = s.removeTitle(r.Context(), who.User, m, items, reqs, true)
		}
		if err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.remove(w, r, r.FormValue("files") == "1", true)
}

// removeSeasonOf takes a season of a show out of the library
// (removeSeason): what of it downloads stops, its files are
// deleted, and a show with nothing left goes. Members may remove only a
// season they alone asked for.
func (s *server) removeSeasonOf(w http.ResponseWriter, r *http.Request) {
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	who := viewerOf(r)
	m, items, reqs, err := s.titleFor(r)
	if err == nil {
		err = s.removeSeason(r.Context(), who.user(), m, items, reqs, int(season), who.member())
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// memberMaySeason refuses a member who may not stop wanting a season of a
// show: one someone else asked for too. Admins may.
func (s *server) memberMaySeason(r *http.Request, season int) error {
	who := viewerOf(r)
	if !who.member() {
		return nil
	}
	m, _, reqs, err := s.titleFor(r)
	if err != nil {
		return err
	}
	return s.maySeason(who.User, m, reqs, season, true)
}

// deleteFiles deletes the files of a movie or show but keeps it in the
// library, no longer wanted.
func (s *server) deleteFiles(w http.ResponseWriter, r *http.Request) {
	s.remove(w, r, true, false)
}

func (s *server) remove(w http.ResponseWriter, r *http.Request, deleteFiles, fromLibrary bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if _, err := s.st.Media(id); err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	if err := s.run.Remove(r.Context(), id, deleteFiles, fromLibrary); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteSeasonFiles deletes the files of a season's episodes and stops
// wanting them.
func (s *server) deleteSeasonFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var ids []int64
	for _, it := range items {
		if inSeason(it, int(season)) {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		writeError(w, http.StatusNotFound, errors.New("no such season"))
		return
	}
	if err := s.run.DeleteItems(r.Context(), id, ids); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cancelSeason stops the season's running downloads and stops wanting its
// missing episodes. Episodes in the library stay.
func (s *server) cancelSeason(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	if err := s.memberMaySeason(r, int(season)); err != nil {
		fail(w, err)
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var downloading []int64
	for _, it := range items {
		if inSeason(it, int(season)) && it.State == store.Downloading {
			downloading = append(downloading, it.ID)
		}
	}
	// First, so nothing new is grabbed for the season meanwhile.
	if err := s.setSeasonWanted(items, int(season), false); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.run.CancelItems(r.Context(), id, downloading); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteItemFiles deletes the file of one episode or movie and stops wanting
// it.
func (s *server) deleteItemFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	it, err := s.st.Item(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("no such episode"))
		return
	}
	if err := s.run.DeleteItems(r.Context(), it.MediaID, []int64{id}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type wantRequest struct {
	Want bool `json:"want"`
}

func (s *server) wantSeason(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	var req wantRequest
	if !readJSON(w, r, &req) {
		return
	}
	who := viewerOf(r)
	if who.member() && req.Want {
		// Asking, as through the Seerr API, within their space.
		m, items, _, err := s.titleFor(r)
		if err == nil {
			err = s.askForSeason(who.User, m, items, int(season))
		}
		if err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.memberMaySeason(r, int(season)); err != nil {
		fail(w, err)
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.setSeasonWanted(items, int(season), req.Want); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if req.Want {
		if m, err := s.st.Media(id); err == nil {
			s.wantedBy(who, m, int(season))
		}
		s.run.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) wantItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req wantRequest
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.st.SetItemWanted(id, req.Want); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if req.Want {
		if it, err := s.st.Item(id); err == nil {
			if m, err := s.st.Media(it.MediaID); err == nil {
				s.wantedBy(viewerOf(r), m, tvdbSeason(it))
			}
		}
		s.run.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

// Search.

func (s *server) find(w http.ResponseWriter, r *http.Request) {
	kind := r.FormValue("kind")
	if kind != "show" {
		kind = "movie"
	}
	results, err := tmdb.New(s.conf.Get().TMDBKey).Search(kind, r.FormValue("q"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, s.resultViews(kind, results[:min(len(results), 20)]))
}

type resultView struct {
	TMDBID    int    `json:"tmdbId"`
	Title     string `json:"title"`
	Year      int    `json:"year"`
	Poster    string `json:"poster"`
	Overview  string `json:"overview"`
	LibraryID int64  `json:"libraryId,omitempty"`
}

// resultViews shows TMDB results, with the library's id for those in it.
func (s *server) resultViews(kind string, results []tmdb.Result) []resultView {
	out := []resultView{}
	for _, res := range results {
		out = append(out, resultView{
			res.ID, res.Title, res.Year, tmdb.ImageURL(res.Poster, "w342"), res.Overview, s.st.MediaByTMDB(kind, res.ID),
		})
	}
	return out
}

func (s *server) releases(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.FormValue("media"), 10, 64)
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	season, _ := strconv.Atoi(r.FormValue("season"))
	episode, _ := strconv.Atoi(r.FormValue("episode"))
	want, err := library.WantFor(s.st, m, season, episode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	cfg := s.conf.Get()
	errs := []string{}
	collect := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }
	if len(cfg.Indexers) == 0 {
		collect("No indexers are configured.")
	}
	type candidateView struct {
		Title      string `json:"title"`
		Indexer    string `json:"indexer"`
		Size       int64  `json:"size"`
		Seeders    int    `json:"seeders"`
		Resolution string `json:"resolution"`
		Source     string `json:"source"`
		Codec      string `json:"codec"`
		Group      string `json:"group"`
		// "HDR", "DV HDR" or "DV"; "" for neither.
		HDR string `json:"hdr,omitempty"`
		// Languages it names, DUBBED and PROPER, for the list to show.
		Tags   []string `json:"tags"`
		Reject string   `json:"reject,omitempty"`
		Link   string   `json:"link"`
	}
	out := []candidateView{}
	rels, _ := library.Search(r.Context(), cfg, want, collect, nil)
	for _, c := range release.Rank(cfg.QualityFor(m.Profile), want, rels, s.st.Blocked) {
		hdr := strings.TrimSpace(map[bool]string{true: "DV"}[c.Info.DV] + " " + map[bool]string{true: "HDR"}[c.Info.HDR])
		tags := []string{}
		for _, l := range c.Info.Languages {
			tags = append(tags, strings.ToUpper(l))
		}
		if c.Info.Dubbed {
			tags = append(tags, "DUBBED")
		}
		if c.Info.Proper {
			tags = append(tags, "PROPER")
		}
		out = append(out, candidateView{
			c.Title, c.Indexer, c.Size, c.Seeders,
			c.Info.Resolution, c.Info.Source, c.Info.Codec, c.Info.Group, hdr, tags, c.Reject, c.Link,
		})
	}
	writeJSON(w, map[string]any{"query": want.Query(), "errors": errs, "candidates": out})
}

// grabRelease downloads a release picked on the releases page, even one the
// ranking rejected. It is for the same movie, episode or season (episode 0)
// the page searched for, and covers those items that are not downloading
// already. For a season, that is the episodes aired so far.
func (s *server) grabRelease(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Media   int64  `json:"media"`
		Season  int    `json:"season"`
		Episode int    `json:"episode"`
		Title   string `json:"title"`
		Link    string `json:"link"`
		// The indexer the release came from, if the page knows.
		Indexer string `json:"indexer"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Title == "" || req.Link == "" {
		writeError(w, http.StatusBadRequest, errors.New("title and link are required"))
		return
	}
	m, err := s.st.Media(req.Media)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	items, err := s.st.Items(m.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// The release is named in scene numbering, so it covers the items in
	// the scene season or episode the page searched for.
	want, err := library.WantFor(s.st, m, req.Season, req.Episode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	today := time.Now().Format("2006-01-02")
	var ids []int64
	for _, it := range items {
		season, episode := it.Scene()
		covered := !m.IsShow() ||
			season == want.Season && (episode == want.Episode ||
				want.Episode == 0 && it.AirDate != "" && it.AirDate <= today)
		if covered && it.State != store.Downloading {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		writeError(w, http.StatusConflict, errors.New("already downloading; mark that download as failed first"))
		return
	}
	if err := s.run.Grab(r.Context(), ids, req.Title, req.Link, req.Indexer); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Settings.

type indexerView struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
	// Seconds to wait for an answer; 0 is the default.
	TimeoutSeconds int `json:"timeoutSeconds"`
	// Seeding rules of its own; null uses the global settings.
	SeedRatio    *float64 `json:"seedRatio"`
	MinSeedHours *float64 `json:"minSeedHours"`
}

// transferView is how much bandwidth and how many connections torrents use.
type transferView struct {
	MaxDownloadKBps    int    `json:"maxDownloadKBps"`
	MaxUploadKBps      int    `json:"maxUploadKBps"`
	AltDownloadKBps    int    `json:"altDownloadKBps"`
	AltUploadKBps      int    `json:"altUploadKBps"`
	AltSchedule        string `json:"altSchedule"`
	MaxActiveDownloads int    `json:"maxActiveDownloads"`
	MaxActiveSeeds     int    `json:"maxActiveSeeds"`
	MaxConnections     int    `json:"maxConnections"`
}

type qualityView struct {
	Resolutions  []string `json:"resolutions"`
	PreferCodecs []string `json:"preferCodecs"`
	MaxMovieGB   float64  `json:"maxMovieGB"`
	MaxEpisodeGB float64  `json:"maxEpisodeGB"`
	MinSeeders   int      `json:"minSeeders"`
	// ISO 639-1 codes of languages releases naming them are preferred for.
	PreferLanguages []string `json:"preferLanguages"`
	AvoidDubbed     bool     `json:"avoidDubbed"`
	// Release groups never taken, such as those known for upscales.
	BlockedGroups     []string `json:"blockedGroups"`
	AllowUnverified4K bool     `json:"allowUnverified4K"`
}

func (s *server) settings(w http.ResponseWriter, r *http.Request) {
	c := s.conf.File()
	live := s.conf.Get()
	indexers := []indexerView{}
	for _, ix := range c.Indexers {
		indexers = append(indexers, indexerView{ix.Name, ix.URL, ix.APIKey, ix.TimeoutSeconds, ix.SeedRatio, ix.MinSeedHours})
	}
	lastBackup := ""
	if t := s.st.LastBackup(); !t.IsZero() {
		lastBackup = t.Format(time.RFC3339)
	}
	writeJSON(w, map[string]any{
		"tmdbKey":       c.TMDBKey,
		"traktClientId": c.TraktClientID,
		"indexers":      indexers,
		"quality": qualityView{
			Resolutions: nonNil(c.Quality.Resolutions), PreferCodecs: nonNil(c.Quality.PreferCodecs),
			MaxMovieGB: c.Quality.MaxMovieGB, MaxEpisodeGB: c.Quality.MaxEpisodeGB, MinSeeders: c.Quality.MinSeeders,
			PreferLanguages: nonNil(c.Quality.PreferLanguages), AvoidDubbed: c.Quality.AvoidDubbed,
			BlockedGroups: nonNil(c.Quality.BlockedGroups), AllowUnverified4K: c.Quality.AllowUnverified4K,
		},
		"profiles":           profileViews(c.Profiles),
		"seedRatio":          c.SeedRatio,
		"seedWhileInLibrary": c.SeedWhileInLibrary,
		"seedDays":           c.SeedDays,
		"minSeedHours":       c.MinSeedHours,
		"minFreeGB":          c.MinFreeGB,
		"downloadFolder":     downloadFolderView{c.MaxDownloadGB, c.WaitWhenDownloadsFull},
		"transfer": transferView{
			c.MaxDownloadKBps, c.MaxUploadKBps, c.AltDownloadKBps, c.AltUploadKBps, c.AltSchedule,
			c.MaxActiveDownloads, c.MaxActiveSeeds, c.MaxConnections,
		},
		"notifyURL":        c.NotifyURL,
		"onImportCommand":  c.OnImportCommand, // read-only: only the config file sets it
		"onImportUrl":      c.OnImportURL,
		"jellyfinUrl":      c.JellyfinURL,
		"jellyfinApiKey":   c.JellyfinAPIKey,
		"seerrOrigins":     nonNil(c.SeerrOrigins),
		"episodeNumbering": c.EpisodeNumbering,
		"strmUrl":          c.StrmURL,
		"naming":           namingView(c.Naming.Or(config.DefaultNaming)),
		"passwordSet":      s.passwordSet(),
		"jellyfinSignIn":   s.jellyfinSignIn(),
		"oidcIssuer":       oidcIssuer(live),
		"oidc": oidcView{
			Issuer: c.OIDC.Issuer, ClientID: c.OIDC.ClientID, ClientSecret: c.OIDC.ClientSecret,
			Users: nonNil(c.OIDC.Users), RedirectURL: c.OIDC.RedirectURL, Name: c.OIDC.Name,
			JellyfinNames: nameMatches(c.OIDC.JellyfinNames),
		},
		"subtitles": subtitleSettings{
			Languages: nonNil(c.Subtitles.Languages), OpenSubtitlesKey: c.Subtitles.OpenSubtitlesKey,
			OpenSubtitlesUser: c.Subtitles.OpenSubtitlesUser, OpenSubtitlesPassword: c.Subtitles.OpenSubtitlesPassword,
			SubdlKey: c.Subtitles.SubdlKey,
		},
		"passwordFromEnv": config.FromEnv("password"),
		// Shown for reference; these change in the config file and need a restart.
		"fixed": map[string]any{
			"backupKeep":      c.BackupKeep,
			"historyDays":     c.HistoryDays,
			"lastBackup":      lastBackup,
			"dataDir":         c.DataDir,
			"downloadDir":     c.DownloadDir,
			"moviesDir":       c.MoviesDir,
			"tvDir":           c.TVDir,
			"listenPort":      c.ListenPort,
			"vpnInterface":    live.VPNInterface,
			"vpnFromEnv":      config.FromEnv("vpn_interface"),
			"configPath":      config.DefaultPath(),
			"restartRequired": "Changes to these need an edit of the config file and a restart.",
		},
	})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TMDBKey  string        `json:"tmdbKey"`
		Indexers []indexerView `json:"indexers"`
		Quality  qualityView   `json:"quality"`
		// nil leaves these as they are.
		TraktClientID *string             `json:"traktClientId"`
		SeedRatio     *float64            `json:"seedRatio"`
		SeedInLibrary *bool               `json:"seedWhileInLibrary"`
		SeedDays      *float64            `json:"seedDays"`
		MinSeedHours  *float64            `json:"minSeedHours"`
		MinFreeGB     *float64            `json:"minFreeGB"`
		Folder        *downloadFolderView `json:"downloadFolder"`
		NotifyURL     *string             `json:"notifyURL"`
		OnImportURL   *string             `json:"onImportUrl"`
		JellyfinURL   *string             `json:"jellyfinUrl"`
		JellyfinKey   *string             `json:"jellyfinApiKey"`
		SeerrOrigins  *[]string           `json:"seerrOrigins"`
		Numbering     *string             `json:"episodeNumbering"`
		StrmURL       *string             `json:"strmUrl"`
		Naming        *namingView         `json:"naming"`
		Subtitles     *subtitleSettings   `json:"subtitles"`
		Transfer      *transferView       `json:"transfer"`
		// nil leaves the password as it is; "" removes it.
		Password *string `json:"password"`
		// nil leaves the OIDC sign-in as it is; an empty issuer and client
		// ID turn it off.
		OIDC *oidcView `json:"oidc"`
		// nil leaves the profiles as they are, but for the default one's
		// resolutions and sizes, which Quality then sets.
		Profiles []profileView `json:"profiles"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Profiles == nil && len(req.Quality.Resolutions) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("accept at least one resolution"))
		return
	}
	if req.Profiles != nil && len(req.Profiles) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("keep at least one quality profile"))
		return
	}
	// The password is checked first, so a save it fails changes nothing.
	if req.Password != nil {
		switch {
		case config.FromEnv("password"):
			writeError(w, http.StatusBadRequest, errors.New("UNIFIED_PASSWORD sets the password; change it there"))
			return
		case *req.Password != "" && len([]rune(*req.Password)) < password.MinLength:
			writeError(w, http.StatusBadRequest, fmt.Errorf("the password needs at least %d characters", password.MinLength))
			return
		}
	}
	// So is the OIDC sign-in, which may ask its provider.
	var oidcOld, oidcNew config.OIDC
	var provider *oidc.Provider
	if req.OIDC != nil {
		var err error
		if oidcNew, provider, err = checkOIDC(*req.OIDC, s.conf.File().OIDC); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	err := s.conf.Update(func(c *config.Config) error {
		c.TMDBKey = req.TMDBKey
		c.Indexers = nil
		for _, ix := range req.Indexers {
			if ix.URL == "" {
				return fmt.Errorf("indexer %q has no URL", ix.Name)
			}
			if ix.TimeoutSeconds < 0 {
				return fmt.Errorf("indexer %q: the timeout cannot be negative", ix.Name)
			}
			if ix.SeedRatio != nil && *ix.SeedRatio < 0 || ix.MinSeedHours != nil && *ix.MinSeedHours < 0 {
				return fmt.Errorf("indexer %q: the seed ratio and hours cannot be negative", ix.Name)
			}
			c.Indexers = append(c.Indexers, config.Indexer{Name: ix.Name, URL: ix.URL, APIKey: ix.APIKey, TimeoutSeconds: ix.TimeoutSeconds, SeedRatio: ix.SeedRatio, MinSeedHours: ix.MinSeedHours})
		}
		c.Quality = config.Quality{
			Resolutions: req.Quality.Resolutions, PreferCodecs: req.Quality.PreferCodecs,
			MaxMovieGB: req.Quality.MaxMovieGB, MaxEpisodeGB: req.Quality.MaxEpisodeGB, MinSeeders: req.Quality.MinSeeders,
			AvoidDubbed: req.Quality.AvoidDubbed, AllowUnverified4K: req.Quality.AllowUnverified4K,
		}
		for _, g := range req.Quality.BlockedGroups {
			if g = strings.TrimSpace(g); g != "" && !slices.ContainsFunc(c.Quality.BlockedGroups, func(b string) bool { return strings.EqualFold(b, g) }) {
				c.Quality.BlockedGroups = append(c.Quality.BlockedGroups, g)
			}
		}
		for _, l := range req.Quality.PreferLanguages {
			l = strings.ToLower(strings.TrimSpace(l))
			if l == "" || slices.Contains(c.Quality.PreferLanguages, l) {
				continue
			}
			if importer.LanguageCode(l) != l {
				return fmt.Errorf("%q is not a two-letter language code, such as sv", l)
			}
			c.Quality.PreferLanguages = append(c.Quality.PreferLanguages, l)
		}
		if req.Profiles != nil {
			c.Profiles = nil
			for _, p := range req.Profiles {
				c.Profiles = append(c.Profiles, config.Profile{
					ID: p.ID, Name: p.Name, Resolutions: p.Resolutions, MaxMovieGB: p.MaxMovieGB, MaxEpisodeGB: p.MaxEpisodeGB,
					MaxMovieMBPerMinute: p.MaxMovieMBPerMinute, MaxEpisodeMBPerMinute: p.MaxEpisodeMBPerMinute,
					UpgradeUntil: p.UpgradeUntil, UpgradeToBluRay: p.UpgradeToBluRay, UpgradeToHDR: p.UpgradeToHDR,
				})
			}
		} else if len(c.Profiles) > 0 {
			d := &c.Profiles[0]
			d.Resolutions, d.MaxMovieGB, d.MaxEpisodeGB = req.Quality.Resolutions, req.Quality.MaxMovieGB, req.Quality.MaxEpisodeGB
		}
		if req.SeedRatio != nil {
			c.SeedRatio = *req.SeedRatio
		}
		if req.SeedInLibrary != nil {
			c.SeedWhileInLibrary = *req.SeedInLibrary
		}
		if req.SeedDays != nil {
			c.SeedDays = *req.SeedDays
		}
		if req.MinSeedHours != nil {
			c.MinSeedHours = *req.MinSeedHours
		}
		if req.MinFreeGB != nil {
			c.MinFreeGB = *req.MinFreeGB
		}
		if f := req.Folder; f != nil {
			c.MaxDownloadGB, c.WaitWhenDownloadsFull = f.MaxGB, f.Wait
		}
		if req.NotifyURL != nil {
			c.NotifyURL = *req.NotifyURL
		}
		if req.OnImportURL != nil {
			u := strings.TrimSpace(*req.OnImportURL)
			if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
				return fmt.Errorf("the address to tell about imports must start with http:// or https://")
			}
			c.OnImportURL = u
		}
		if sub := req.Subtitles; sub != nil {
			var langs []string
			for _, l := range sub.Languages {
				l = strings.ToLower(strings.TrimSpace(l))
				if l == "" || slices.Contains(langs, l) {
					continue
				}
				if importer.LanguageCode(l) != l {
					return fmt.Errorf("%q is not a two-letter language code, such as sv or en", l)
				}
				langs = append(langs, l)
			}
			c.Subtitles = config.Subtitles{
				Languages: langs, OpenSubtitlesKey: strings.TrimSpace(sub.OpenSubtitlesKey),
				OpenSubtitlesUser: strings.TrimSpace(sub.OpenSubtitlesUser), OpenSubtitlesPassword: sub.OpenSubtitlesPassword,
				SubdlKey: strings.TrimSpace(sub.SubdlKey),
			}
		}
		if n := req.Naming; n != nil {
			c.Naming = config.Naming(*n)
		}
		if req.Numbering != nil {
			c.EpisodeNumbering = *req.Numbering
		}
		if req.JellyfinKey != nil {
			c.JellyfinAPIKey = strings.TrimSpace(*req.JellyfinKey)
		}
		if req.StrmURL != nil {
			// Checked, and trimmed of a trailing /, with the rest of the config.
			c.StrmURL = *req.StrmURL
		}
		if req.JellyfinURL != nil {
			u := strings.TrimRight(strings.TrimSpace(*req.JellyfinURL), "/")
			if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
				return fmt.Errorf("the Jellyfin address must start with http:// or https://")
			}
			c.JellyfinURL = u
		}
		if (c.JellyfinURL == "" || c.JellyfinAPIKey == "") && s.jellyfinSignIn() {
			return errors.New("people sign in with Jellyfin, which needs its address and API key: turn that off under Login first")
		}
		if req.SeerrOrigins != nil {
			c.SeerrOrigins = nil
			for _, o := range *req.SeerrOrigins {
				if o = strings.TrimSpace(o); o != "" {
					c.SeerrOrigins = append(c.SeerrOrigins, o)
				}
			}
		}
		if req.TraktClientID != nil {
			c.TraktClientID = strings.TrimSpace(*req.TraktClientID)
		}
		if t := req.Transfer; t != nil {
			c.MaxDownloadKBps, c.MaxUploadKBps = t.MaxDownloadKBps, t.MaxUploadKBps
			c.AltDownloadKBps, c.AltUploadKBps, c.AltSchedule = t.AltDownloadKBps, t.AltUploadKBps, strings.TrimSpace(t.AltSchedule)
			c.MaxActiveDownloads, c.MaxActiveSeeds, c.MaxConnections = t.MaxActiveDownloads, t.MaxActiveSeeds, t.MaxConnections
		}
		if req.OIDC != nil {
			oidcOld, c.OIDC = c.OIDC, oidcNew
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// Before the password, whose change signs this browser in afresh.
	if req.OIDC != nil {
		s.oidcSaved(w, r, oidcOld, oidcNew, provider)
	}
	if req.Password != nil {
		// Kept as a hash in the database, never in the config file.
		if err := s.setPassword(*req.Password); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if *req.Password == "" {
			s.run.Warnf("the web UI's password was removed: anyone who reaches it by a local name can use it")
		} else {
			s.run.Logf("the web UI's password was changed")
			// The change signed out every browser; this one stays in.
			if err := s.startWebSession(w, r, store.PasswordSession); err != nil {
				s.run.Warnf("could not keep this browser signed in: %v", err)
			}
		}
	}
	s.run.Logf("settings saved")
	s.run.Wake()
	go art.Fill(context.Background(), s.conf.Get, s.st, s.run.Warnf)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) testIndexer(w http.ResponseWriter, r *http.Request) {
	var ix indexerView
	if !readJSON(w, r, &ix) {
		return
	}
	// As long as the indexer may take, which behind FlareSolverr is long.
	test := config.Indexer{Name: ix.Name, URL: ix.URL, APIKey: ix.APIKey, TimeoutSeconds: ix.TimeoutSeconds}
	ctx, cancel := context.WithTimeout(r.Context(), test.Timeout()+5*time.Second)
	defer cancel()
	if err := torznab.Test(ctx, test); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *server) testNotify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := notify.Send(r.Context(), req.URL, "unified", "Notifications work."); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// Storage.

type folderView struct {
	Label string `json:"label"`
	Path  string `json:"path"`
	disk.Folder
	// The filesystem the folder is on, and the other folders on it.
	Free       uint64   `json:"free"`
	Total      uint64   `json:"total"`
	SameDiskAs []string `json:"sameDiskAs"`
	Error      string   `json:"error,omitempty"`
}

// storageCache is how long a storage report is reused.
const storageCache = 30 * time.Second

// storage reports what each of the download, movie and TV folders takes,
// with their largest entries, and the free space on their disks.
func (s *server) storage(w http.ResponseWriter, r *http.Request) {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	if time.Since(s.storageAt) > storageCache || r.URL.Query().Has("fresh") {
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		folders, err := measureFolders(ctx, s.conf.Get())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		s.storageAt, s.storageLast = time.Now(), folders
	}
	writeJSON(w, map[string]any{
		"folders":    s.storageLast,
		"disk":       s.run.Snapshot().Disk,
		"measuredAt": s.storageAt,
	})
}

func measureFolders(ctx context.Context, c *config.Config) ([]folderView, error) {
	dirs := []disk.Dir{{Label: "Downloads", Path: c.DownloadDir}, {Label: "Movies", Path: c.MoviesDir}, {Label: "TV", Path: c.TVDir}}
	volumes := disk.Volumes(dirs)
	var out []folderView
	for _, d := range dirs {
		f := folderView{Label: d.Label, Path: d.Path, SameDiskAs: []string{}}
		for _, v := range volumes {
			if slices.Contains(v.Labels, d.Label) {
				f.Free, f.Total, f.Error = v.Free, v.Total, v.Error
				for _, l := range v.Labels {
					if l != d.Label {
						f.SameDiskAs = append(f.SameDiskAs, l)
					}
				}
			}
		}
		folder, err := disk.Measure(ctx, d.Path)
		if ctx.Err() != nil {
			return nil, fmt.Errorf("measuring %s took too long", d.Path)
		}
		if err != nil && f.Error == "" {
			f.Error = err.Error()
		}
		f.Folder = folder
		f.Entries = f.Entries[:min(len(f.Entries), 100)]
		out = append(out, f)
	}
	return out, nil
}

// debugPeers is the torrent client's own report on every torrent and peer,
// as plain text: for telling a dead swarm from a problem in unified.
func (s *server) debugPeers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, `Each peer's "flags: A:B:C" (on its reqq line):
  A is us:   i = we want data from them, c = we choke them
  B is how:  U = uTP (else TCP), E/e = encrypted
  C is them: i = they want data from us, c = they choke us, so they send nothing
"last helpful" is when they last sent us useful data.

`)
	s.run.Engine().WriteStatus(w)
}

// putJellyfinSignIn turns signing in with Jellyfin accounts on or off.
func (s *server) putJellyfinSignIn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On bool `json:"on"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.setJellyfinSignIn(req.On); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.On {
		s.run.Logf("the web UI now signs in with Jellyfin accounts: its admins get everything, everyone else what members may")
	} else {
		s.run.Logf("the web UI no longer signs in with Jellyfin accounts")
	}
	w.WriteHeader(http.StatusNoContent)
}

// signedInAs is who a browser is signed in to the web UI as: with Jellyfin,
// or OIDC; "" with the password or none.
func (s *server) signedInAs(r *http.Request) string {
	if s.jellyfinSignIn() {
		if c, err := r.Cookie(seerrCookie); err == nil {
			if u, err := s.st.SessionUser(c.Value); err == nil {
				return u.Name
			}
		}
		return ""
	}
	if name := s.webUser(r); name != store.PasswordSession {
		return name
	}
	return ""
}

// oidcIssuer is the provider the web UI signs in with, "" without OIDC.
func oidcIssuer(c *config.Config) string {
	if c.OIDC.Enabled() {
		return c.OIDC.Issuer
	}
	return ""
}

// userView is a person who requests through the Seerr API, with their
// space limit and how much of it they use.
type userView struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
	// GB the files of what they asked for may take; null for no limit.
	// Admins have none, whatever is set.
	SpaceGB *int `json:"spaceGB"`
	// Bytes the files of what they asked for take; see space.go.
	SpaceUsed uint64 `json:"spaceUsed"`
}

// users lists the people who signed in through the Seerr API.
func (s *server) users(w http.ResponseWriter, r *http.Request) {
	users, err := s.st.Users()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	use, _, err := s.space.Of()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	out := []userView{}
	for _, u := range users {
		l, err := s.st.UserLimits(u.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		out = append(out, userView{ID: u.ID, Name: u.Name, Admin: u.Admin, SpaceGB: l.SpaceGB, SpaceUsed: use[u.ID].Used})
	}
	writeJSON(w, out)
}

// saveUser sets a person's space limit; null, or 0, is no limit.
func (s *server) saveUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var l store.Limits
	if !readJSON(w, r, &l) {
		return
	}
	if l.SpaceGB != nil && *l.SpaceGB < 0 {
		writeError(w, http.StatusBadRequest, errors.New("a space limit cannot be negative"))
		return
	}
	if err := s.st.SetUserLimits(id, l); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, errors.New("no such user"))
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.space.Changed()
	s.run.Wake()
	w.WriteHeader(http.StatusNoContent)
}

type subtitleSettings struct {
	Languages             []string `json:"languages"`
	OpenSubtitlesKey      string   `json:"openSubtitlesKey"`
	OpenSubtitlesUser     string   `json:"openSubtitlesUser"`
	OpenSubtitlesPassword string   `json:"openSubtitlesPassword"`
	SubdlKey              string   `json:"subdlKey"`
}

// testJellyfin checks a Jellyfin address and API key, as entered in the
// settings, and says where Jellyfin has unified's folders.
func (s *server) testJellyfin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL    string `json:"url"`
		APIKey string `json:"apiKey"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.URL) == "" || strings.TrimSpace(req.APIKey) == "" {
		writeError(w, http.StatusBadRequest, errors.New("enter the Jellyfin address and an API key"))
		return
	}
	writeJSON(w, jellysync.Check(s.conf.Get(), strings.TrimRight(strings.TrimSpace(req.URL), "/"), strings.TrimSpace(req.APIKey)))
}

// profileView is a quality profile as the web UI and the Seerr API show it.
type profileView struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Resolutions  []string `json:"resolutions"`
	MaxMovieGB   float64  `json:"maxMovieGB"`
	MaxEpisodeGB float64  `json:"maxEpisodeGB"`
	// The largest release per minute of runtime, in MB, for a movie and for
	// an episode; 0 for none. Used instead of the sizes in GB where the
	// runtime is known.
	MaxMovieMBPerMinute   float64 `json:"maxMovieMBPerMinute"`
	MaxEpisodeMBPerMinute float64 `json:"maxEpisodeMBPerMinute"`
	UpgradeUntil          string  `json:"upgradeUntil"`
	// Whether a file in a profile's resolution is still replaced by a
	// BluRay release of it when from WEB, or by an HDR one when without.
	UpgradeToBluRay bool `json:"upgradeToBluRay"`
	UpgradeToHDR    bool `json:"upgradeToHDR"`
}

func profileViews(ps []config.Profile) []profileView {
	out := []profileView{}
	for _, p := range ps {
		out = append(out, profileView{
			ID: p.ID, Name: p.Name, Resolutions: nonNil(p.Resolutions), MaxMovieGB: p.MaxMovieGB, MaxEpisodeGB: p.MaxEpisodeGB,
			MaxMovieMBPerMinute: p.MaxMovieMBPerMinute, MaxEpisodeMBPerMinute: p.MaxEpisodeMBPerMinute,
			UpgradeUntil: p.UpgradeUntil, UpgradeToBluRay: p.UpgradeToBluRay, UpgradeToHDR: p.UpgradeToHDR,
		})
	}
	return out
}

func (s *server) profiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, profileViews(s.conf.Get().Profiles))
}

// setProfile gives a movie or show another quality profile, for what it
// downloads from now on; files it has stay.
func (s *server) setProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Profile string `json:"profile"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if s.conf.Get().Profile(req.Profile).ID != req.Profile {
		writeError(w, http.StatusBadRequest, fmt.Errorf("no quality profile %q", req.Profile))
		return
	}
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	if err := s.st.SetProfile(id, req.Profile); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.run.Logf("%s now uses the %s quality profile", m.Title, s.conf.Get().Profile(req.Profile).Name)
	s.run.Wake()
	w.WriteHeader(http.StatusNoContent)
}

// upgradeMedia wants the movie, or a show's episodes (?season=2 for one
// season), again where their files are not in the resolution the profile
// prefers most. Their files stay until better ones are imported.
func (s *server) upgradeMedia(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	season := r.FormValue("season")
	var ids []int64
	for _, it := range library.Upgradable(s.conf.Get(), s.st, m, items) {
		if n, err := strconv.Atoi(season); season == "" || err == nil && inSeason(it, n) {
			ids = append(ids, it.ID)
		}
	}
	if err := s.st.WantUpgrade(ids); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(ids) > 0 {
		s.run.Logf("%s: looking for better quality for %d files", m.Title, len(ids))
		s.run.Wake()
	}
	writeJSON(w, map[string]int{"items": len(ids)})
}

// debugMemory tells where unified's memory goes: the Go heap, the process
// as the kernel counts it (anonymous memory, and files mapped such as the
// program itself), and the container's file cache, which docker stats
// partly counts though the kernel frees it when memory runs short.
func (s *server) debugMemory(w http.ResponseWriter, r *http.Request) {
	const mb = 1 << 20
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	st := s.run.Snapshot()
	peers := 0
	for _, p := range slices.Concat(st.Active, st.Seeding) {
		peers += p.Peers
	}
	limit := debug.SetMemoryLimit(-1)
	if limit == math.MaxInt64 {
		limit = 0
	}
	out := map[string]any{
		"goHeapInUseMB":       ms.HeapInuse / mb,
		"goHeapIdleMB":        (ms.HeapIdle - ms.HeapReleased) / mb,
		"goStacksMB":          ms.StackInuse / mb,
		"goTotalFromOSMB":     ms.Sys / mb,
		"goMemoryLimitMB":     limit / mb,
		"goroutines":          runtime.NumGoroutine(),
		"torrentsDownloading": len(st.Active),
		"torrentsSeeding":     len(st.Seeding),
		"peerConnections":     peers,
	}
	// Linux only; elsewhere these are left out.
	if b, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			if kb, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64); err == nil {
				switch k {
				case "VmRSS":
					out["processRSSMB"] = kb / 1024
				case "RssAnon":
					out["processAnonMB"] = kb / 1024
				case "RssFile":
					out["processMappedFilesMB"] = kb / 1024
				}
			}
		}
	}
	// The memory group unified runs in: its container, or outside one its
	// service, not the whole machine.
	group := ""
	if b, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if p, ok := strings.CutPrefix(line, "0::"); ok {
				group = strings.TrimSpace(p)
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", group, "memory.stat")); err == nil && group != "" {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, _ := strings.Cut(line, " ")
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				switch k {
				case "anon":
					out["groupAnonMB"] = n / mb
				case "file":
					out["groupFileCacheMB"] = n / mb
				}
			}
		}
	}
	writeJSON(w, out)
}

// downloadFolderView is the limit on the download folder, for a download
// folder on its own disk.
type downloadFolderView struct {
	MaxGB float64 `json:"maxGB"` // 0 is no limit
	// Let new downloads wait for room rather than stop seeding early.
	Wait bool `json:"wait"`
}

// inSeason reports whether an item is in a season as the web UI shows
// seasons: by TheTVDB's numbering, which splits what TMDB keeps in one.
func inSeason(it store.Item, season int) bool {
	s, _ := it.TVDB()
	return s == season
}

// setSeasonWanted wants the ignored episodes of a season as the web UI shows
// it, or with want false, stops wanting those not yet grabbed.
func (s *server) setSeasonWanted(items []store.Item, season int, want bool) error {
	for _, it := range items {
		if inSeason(it, season) {
			if err := s.st.SetItemWanted(it.ID, want); err != nil {
				return err
			}
		}
	}
	return nil
}

// namingView is how library folders and files are named; see config.Naming.
type namingView struct {
	ShowFolder   string `json:"showFolder"`
	SeasonFolder string `json:"seasonFolder"`
	EpisodeFile  string `json:"episodeFile"`
	MovieFolder  string `json:"movieFolder"`
	MovieFile    string `json:"movieFile"`
}

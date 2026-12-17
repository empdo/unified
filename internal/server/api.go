// Package server is unified's web side: the API the web UI uses, the part
// of Seerr's API that request apps use, and signing in. It translates HTTP
// and holds nothing else. What runs beside the download loop (list syncs,
// subtitles, Jellyfin updates, poster art, space) lives in its own packages,
// which Serve wires together.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"unified/internal/art"
	"unified/internal/config"
	"unified/internal/jellysync"
	"unified/internal/lists"
	"unified/internal/prowlarr"
	"unified/internal/runner"
	"unified/internal/space"
	"unified/internal/store"
	"unified/internal/subfinder"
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
	// Keeps the indexers in step with Prowlarr's.
	prowlarr *prowlarr.Syncer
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
	s.prowlarr = prowlarr.NewSyncer(s.conf, s.st, s.run)
	s.space = space.New(s.st, s.downloads, s.run.Warnf)
	s.subs.Changed = s.jelly.Changed
}

// settingsReload is how often Serve looks for settings another process
// saved in the database.
const settingsReload = 2 * time.Second

// Serve runs unified as a service until ctx ends: the download loop, the
// web UI (its files in ui) and API at addr, and what runs beside them.
func Serve(ctx context.Context, conf *config.Live, st *store.Store, addr string, ui fs.FS) error {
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
	// Settings saved by another process, as `unified password` turning OIDC
	// off, apply within seconds.
	go conf.Watch(ctx, settingsReload)
	go s.listSync.Every(ctx, lists.Interval)
	go s.prowlarr.Every(ctx, prowlarr.Interval)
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
		{"POST /api/prowlarr/test", f(s.testProwlarr), forAdmins},
		{"POST /api/prowlarr/sync", f(s.syncProwlarr), forAdmins},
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

func (e *refusal) Error() string { return e.msg }

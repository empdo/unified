package server

// Who may do what in the web UI. With Jellyfin accounts signing in,
// Jellyfin's admins get all of it, and so does whoever signs in with the
// password or basic auth; without them, everyone let in does. Everyone
// else Jellyfin signs in is a member: they may look around the library, ask
// for movies and shows within their space limit, remove what only they
// asked for, withdraw from what others want too and add subtitles, and
// nothing else. Without Jellyfin accounts signing in, people who sign in
// with Jellyfin on the sign-in page are members too (asMember).
// Every endpoint of the API is for admins alone unless apiRoutes says
// members may use it too, and the handlers of those keep members to their
// rules: hiding a button is no right.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"unified/internal/disk"
	"unified/internal/runner"
	"unified/internal/space"
	"unified/internal/store"
	"unified/internal/subfinder"
)

// How someone signed in to the web UI.
const (
	viaJellyfin = "jellyfin" // with their Jellyfin account
	viaPassword = "password" // with the password, or basic auth
	viaOIDC     = "oidc"     // with OIDC, without Jellyfin accounts
	viaNone     = ""         // no sign-in needed
)

// viewer is whoever a request to the web UI's API comes from.
type viewer struct {
	// The Jellyfin account signed in. Signed in otherwise, it is the owner:
	// store.Owner, an admin, named only by OIDC.
	store.User
	// How they signed in; see viaJellyfin and the others.
	Via string
}

func ownerViewer(via, name string) viewer {
	return viewer{User: store.User{ID: store.Owner, Name: name, Admin: true}, Via: via}
}

// member reports whether the viewer is one of Jellyfin's people who is not
// its admin, held to members' rights.
func (v viewer) member() bool { return !v.Admin }

// jellyfin reports whether the viewer signed in with a Jellyfin account,
// so that what they ask for is recorded as theirs rather than the owner's.
func (v viewer) jellyfin() bool { return v.Via == viaJellyfin }

// user is the viewer as the code for members' requests takes people, named
// for the log and the history.
func (v viewer) user() store.User {
	u := v.User
	if u.Name == "" {
		u.Name = "the owner"
	}
	return u
}

type viewerKey struct{}

// withViewer passes on whom a request comes from, as requireLogin found.
func withViewer(r *http.Request, v viewer) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), viewerKey{}, v))
}

// viewerOf is whom a request comes from. Every request to the API has
// passed requireLogin, which says; anything else is taken as the owner's,
// as from the tests of handlers alone.
func viewerOf(r *http.Request) viewer {
	if v, ok := r.Context().Value(viewerKey{}).(viewer); ok {
		return v
	}
	return ownerViewer(viaNone, "")
}

// access is who may use an endpoint of the web UI's API.
type access int

const (
	// forAdmins: Jellyfin's admins and the owner.
	forAdmins access = iota + 1
	// forMembers: members too, whom the handler keeps to their rules.
	forMembers
)

// apiRoute is an endpoint of the web UI's API, and who may use it.
type apiRoute struct {
	pattern string
	handler http.Handler
	access  access
}

// errAdminsOnly answers a member asking for what only admins may do.
var errAdminsOnly = errors.New("Only Jellyfin's admins may do this.")

// rights lets members use only the endpoints for them, by the pattern the
// API's mux would serve a request with. A pattern not in the routes, as for
// a method an endpoint lacks, is for admins alone.
func rights(mux *http.ServeMux, routes []apiRoute) http.Handler {
	who := map[string]access{}
	for _, rt := range routes {
		who[rt.pattern] = rt.access
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, ok := r.Context().Value(viewerKey{}).(viewer)
		if !ok {
			writeError(w, http.StatusInternalServerError, errors.New("unified could not tell who is signed in"))
			return
		}
		if v.member() {
			if _, pattern := mux.Handler(r); who[pattern] != forMembers {
				writeError(w, http.StatusForbidden, errAdminsOnly)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// meView is who is signed in to the web UI, for it to show them what they
// may use.
type meView struct {
	// Their users.id, as the users' list and season_requests have it; 0 for
	// the owner (the password, basic auth, OIDC without Jellyfin accounts,
	// or no sign-in).
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Everything is theirs to use; members only what apiRoutes lets them.
	Admin bool `json:"admin"`
	// How they signed in: "jellyfin", "password", "oidc", or "" for none.
	Via string `json:"via" ts:"SignedInVia"`
	// For those signed in with Jellyfin, the space the files of what they
	// asked for take, and their limit, in bytes (0 for none, as for
	// admins); null for the owner.
	Space *space.Use `json:"space"`
}

// me says who is signed in to the web UI.
func (s *server) me(w http.ResponseWriter, r *http.Request) {
	v := viewerOf(r)
	out := meView{ID: v.ID, Name: v.Name, Admin: v.Admin, Via: v.Via}
	if v.jellyfin() {
		use, _, err := s.space.Of()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		sp := use[v.ID]
		out.Space = &sp
	}
	writeJSON(w, out)
}

// Members see what the library holds, but not where on disk, which
// addresses unified reaches, which may carry API keys, or its log.

var (
	addressPattern = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)
	pathPattern    = regexp.MustCompile(`(^|[\s(:="'])/[^\s"'():,;]+`)
)

// redact takes out of a text for members what only admins see: addresses
// become "(address)", and paths on disk their last part.
func redact(s string) string {
	s = addressPattern.ReplaceAllString(s, "(address)")
	return pathPattern.ReplaceAllStringFunc(s, func(m string) string {
		lead := ""
		if !strings.HasPrefix(m, "/") {
			lead, m = m[:1], m[1:]
		}
		return lead + filepath.Base(m)
	})
}

// redactError is an error as whoever made a request may see it: for
// members, redacted.
func redactError(r *http.Request, err error) error {
	if viewerOf(r).member() {
		return errors.New(redact(err.Error()))
	}
	return err
}

// redactStatus is the runner's status as members see it: without the log,
// with no more of the VPN than whether it is there, and without paths.
func redactStatus(st runner.Status) runner.Status {
	st.Log = []string{}
	if st.VPN != "" {
		st.VPN = "a VPN"
	}
	st.VPNErr = redact(st.VPNErr)
	st.DBErr = redact(st.DBErr)
	st.Disk.Error = redact(st.Disk.Error)
	vols := make([]disk.Volume, 0, len(st.Disk.Volumes))
	for _, v := range st.Disk.Volumes {
		v.Error = redact(v.Error)
		vols = append(vols, v)
	}
	st.Disk.Volumes = vols
	return st
}

// redactItem is a movie or episode as members see it: its file by name
// alone, and why it was not found without addresses or paths.
func redactItem(iv *itemView) {
	if iv.Path != "" {
		iv.Path = filepath.Base(iv.Path)
	}
	if iv.Search != nil {
		search := *iv.Search
		search.Note = redact(search.Note)
		iv.Search = &search
	}
}

// redactJob is a search for subtitles as members see it, its errors
// without addresses or paths.
func redactJob(j *subfinder.Job) *subfinder.Job {
	if j == nil {
		return nil
	}
	c := *j
	c.Now, c.LastError = redact(c.Now), redact(c.LastError)
	return &c
}

// redactEvent is an event of the history as members see it: who asked for
// what, and where files are, are not theirs to see.
func redactEvent(e store.Event) store.Event {
	switch e.Event {
	case store.EventAdded, store.EventScanned, store.EventWithdrawn:
		e.Detail = ""
	case store.EventImported:
		if e.Detail != "" {
			e.Detail = filepath.Base(e.Detail)
		}
	default:
		e.Detail = redact(e.Detail)
	}
	return e
}

// yoursView is what of a movie or show is the viewer's: what they asked
// for, and what they may remove.
type yoursView struct {
	// They asked for some or all of it: someone signed in with Jellyfin,
	// admins too, under their own account; the owner, what was added with
	// the password, from lists, or before Jellyfin accounts signed in.
	Mine bool `json:"mine"`
	// The seasons of a show they asked for, of those wanted or in the
	// library, numbered as GET /api/media/{id} numbers them.
	MySeasons []int `json:"mySeasons"`
	// They may remove it: admins anything, members what only they asked
	// for.
	CanRemove bool `json:"canRemove"`
	// The seasons of a show, of those wanted or in the library, they may
	// remove, or stop wanting: for admins all, for members those only they
	// asked for.
	RemovableSeasons []int `json:"removableSeasons"`
	// The seasons of a show they asked for that someone else wants too,
	// which they may withdraw from: their request goes, the files stay for
	// the others (DELETE /api/media/{id}/seasons/{season}/request).
	WithdrawableSeasons []int `json:"withdrawableSeasons"`
	// They asked for some of it, and everything of it they asked for
	// someone else wants too, so they may withdraw from all of it at once
	// (DELETE /api/media/{id}/request). Never with CanRemove for members:
	// what only they asked for is removed instead, files and all.
	CanWithdraw bool `json:"canWithdraw"`
	// For admins alone, who asked for any of it: the owner as id 0, with
	// no name.
	RequestedBy []requesterView `json:"requestedBy,omitempty"`
}

// requesterView is someone who asked for a movie or show.
type requesterView struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// yoursOf is what of a title is the viewer's; names are those of everyone
// who may have asked, by id, which only admins are shown.
func yoursOf(v viewer, reqs store.Requesters, m store.Media, items []store.Item, names map[int64]string) yoursView {
	y := yoursView{
		Mine:      reqs.Asked(m.ID, v.ID),
		MySeasons: []int{}, RemovableSeasons: []int{}, WithdrawableSeasons: []int{},
		CanRemove: v.Admin || onlyBy(reqs, m, items, v.ID),
	}
	// Whether they asked for any of it, and whether only they want any of
	// what they asked for, season by season (a movie's is 0).
	asked, alone := false, false
	for _, n := range seasonsWithSomething(items) {
		if !slices.Contains(reqs.Of(m.ID, n), v.ID) {
			if m.IsShow() && v.Admin {
				y.RemovableSeasons = append(y.RemovableSeasons, n)
			}
			continue
		}
		asked = true
		only := reqs.OnlyBy(m.ID, n, v.ID)
		alone = alone || only
		if !m.IsShow() {
			continue
		}
		y.MySeasons = append(y.MySeasons, n)
		if v.Admin || only {
			y.RemovableSeasons = append(y.RemovableSeasons, n)
		}
		if !only {
			y.WithdrawableSeasons = append(y.WithdrawableSeasons, n)
		}
	}
	y.CanWithdraw = asked && !alone
	if v.Admin {
		var ids []int64
		for _, users := range reqs[m.ID] {
			for _, u := range users {
				if !slices.Contains(ids, u) {
					ids = append(ids, u)
				}
			}
		}
		slices.Sort(ids)
		y.RequestedBy = []requesterView{}
		for _, id := range ids {
			y.RequestedBy = append(y.RequestedBy, requesterView{id, names[id]})
		}
	}
	return y
}

// requesterNames names, for admins, everyone who may have asked for
// anything, by id; members are not told who else asked.
func (s *server) requesterNames(v viewer) (map[int64]string, error) {
	names := map[int64]string{}
	if v.member() {
		return names, nil
	}
	users, err := s.st.Users()
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		names[u.ID] = u.Name
	}
	return names, nil
}

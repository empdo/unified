package server

// The simple page for people who request (requests/ in the web UI): they
// sign in with Jellyfin through the Seerr API, search and request with it,
// and see here what they asked for, season by season, the rest of the
// library, and how much of their space it takes. They may remove a title,
// or a season of a show, that only they asked for (see store.Requesters).
// Everything sits behind the Seerr API's sign-in (signedIn), not the web
// UI's password, so it gives them nothing of the owner's API.

import (
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"unified/internal/jellyfin"
	"unified/internal/library"
	"unified/internal/runner"
	"unified/internal/store"
	"unified/internal/tmdb"
)

// memberProgress is where a movie, a show or a season stands for someone
// waiting to watch it.
type memberProgress struct {
	// ready: all of it that is out can be watched; partly: some can, more
	// is on its way; downloading; queued: waiting for a download slot;
	// looking: wanted, with no download yet; coming: wanted, not out yet.
	State string `json:"state"`
	// How far its running downloads are, 0 to 100, while downloading.
	Percent float64 `json:"percent,omitempty"`
	// Episodes that can be watched, of those it has or wants.
	Have  int `json:"have"`
	Total int `json:"total"`
	// What it still wants waits: everyone who asked for it is out of space.
	Paused bool `json:"paused,omitempty"`
}

// memberSeason is a season of a show, numbered as the web UI numbers it.
type memberSeason struct {
	Number int `json:"number"`
	memberProgress
	// This person asked for it.
	Asked     bool `json:"asked"`
	CanRemove bool `json:"canRemove"`
	// Episodes of it neither wanted nor in the library, which asking for
	// the season gets.
	NotWanted int `json:"notWanted"`
}

// memberTitle is a movie or show as the requests page shows it.
type memberTitle struct {
	ID     int64  `json:"id"`
	TMDBID int    `json:"tmdbId"`
	Kind   string `json:"kind"` // movie or show
	Title  string `json:"title"`
	Year   int    `json:"year"`
	Poster string `json:"poster"`
	memberProgress
	// When this person last asked for it.
	RequestedAt time.Time `json:"requestedAt,omitzero"`
	CanRemove   bool      `json:"canRemove"`
	// A show's seasons that are wanted or in the library.
	Seasons []memberSeason `json:"seasons,omitempty"`
}

// progressOf is where some items of a title stand, given the downloads
// running for them, and which wanted items wait for space.
func progressOf(m store.Media, items []store.Item, running []runner.Progress, held func(store.Item) bool) memberProgress {
	today := time.Now().Format("2006-01-02")
	var p memberProgress
	var missing, coming, waiting int
	for _, it := range items {
		if it.State == store.Imported || it.Path != "" {
			p.Have++
			p.Total++
			continue
		}
		switch it.State {
		case store.Wanted, store.Downloading:
			p.Total++
			if it.State == store.Wanted && held(it) {
				waiting++
			}
			if !m.IsShow() || (it.AirDate != "" && it.AirDate <= today) {
				missing++
			} else {
				coming++
			}
		}
	}
	var done, size int64
	active := false
	for _, d := range running {
		if d.Position == 0 {
			active = true
			if d.HasInfo {
				done += d.Done
				size += d.Total
			}
		}
	}
	if size > 0 {
		p.Percent = min(100, float64(done)*100/float64(size))
	}
	p.Paused = waiting > 0 && !active
	switch {
	case active:
		p.State = "downloading"
	case len(running) > 0:
		p.State = "queued"
	case p.Have > 0 && missing > 0:
		p.State = "partly"
	case p.Have > 0:
		p.State = "ready"
	case missing > 0:
		p.State = "looking"
	case coming > 0:
		p.State = "coming"
	}
	return p
}

// onlyBy reports whether every season of a title that has anything wanted
// or in the library was asked for by a user and nobody else.
func onlyBy(reqs store.Requesters, m store.Media, items []store.Item, userID int64) bool {
	some := false
	for _, it := range items {
		if it.State == store.Ignored && it.Path == "" {
			continue
		}
		some = true
		if !reqs.OnlyBy(m.ID, tvdbSeason(it), userID) {
			return false
		}
	}
	return some
}

// memberLibrary lists what someone asked for, newest first, and the rest of
// the library, what can be watched first, with how much space theirs takes.
func (s *server) memberLibrary(w http.ResponseWriter, r *http.Request, u store.User) {
	media, err := s.st.AllMedia()
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	use, reqs, err := s.spaceOf()
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	last, err := s.st.LastRequests(u.ID)
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	isHeld := func(it store.Item) bool { return held(use, reqs, it) }
	running := s.downloads()
	mine, others := []memberTitle{}, []memberTitle{}
	for _, m := range media {
		items, err := s.st.Items(m.ID)
		if err != nil {
			seerrError(w, http.StatusInternalServerError, err.Error())
			return
		}
		t := memberTitle{
			ID: m.ID, TMDBID: m.TMDBID, Kind: m.Kind, Title: m.Title, Year: m.Year,
			Poster:         tmdb.ImageURL(m.Poster, "w342"),
			memberProgress: progressOf(m, items, running[m.ID], isHeld),
			RequestedAt:    last[m.ID],
			CanRemove:      u.Admin || onlyBy(reqs, m, items, u.ID),
		}
		if m.IsShow() {
			t.Seasons = s.memberSeasons(m, items, running[m.ID], reqs, u, isHeld)
		}
		switch {
		case reqs.Asked(m.ID, u.ID):
			mine = append(mine, t)
		case t.State != "":
			others = append(others, t)
		}
	}
	sort.SliceStable(mine, func(i, j int) bool { return mine[i].RequestedAt.After(mine[j].RequestedAt) })
	rank := map[string]int{"ready": 0, "partly": 1, "downloading": 2, "queued": 3, "looking": 4, "coming": 5}
	sort.SliceStable(others, func(i, j int) bool {
		a, b := others[i], others[j]
		if rank[a.State] != rank[b.State] {
			return rank[a.State] < rank[b.State]
		}
		return strings.ToLower(a.Title) < strings.ToLower(b.Title)
	})
	writeJSON(w, map[string]any{"mine": mine, "others": others, "space": use[u.ID]})
}

// memberSeasons is where each season of a show stands, also those nobody
// asked for.
func (s *server) memberSeasons(m store.Media, items []store.Item, running []runner.Progress, reqs store.Requesters, u store.User, isHeld func(store.Item) bool) []memberSeason {
	bySeason := map[int][]store.Item{}
	var numbers []int
	notWanted := map[int]int{}
	for _, it := range items {
		n := tvdbSeason(it)
		if _, ok := bySeason[n]; !ok {
			numbers = append(numbers, n)
			bySeason[n] = nil
		}
		if it.State == store.Ignored && it.Path == "" {
			notWanted[n]++
			continue
		}
		bySeason[n] = append(bySeason[n], it)
	}
	// A download goes with every season it brings episodes of.
	downloads := map[int][]runner.Progress{}
	for _, d := range running {
		dl, _ := s.st.DownloadItems(d.ID)
		var seasons []int
		for _, it := range dl {
			if n := tvdbSeason(it); !slices.Contains(seasons, n) {
				seasons = append(seasons, n)
				downloads[n] = append(downloads[n], d)
			}
		}
	}
	sort.Ints(numbers)
	out := []memberSeason{}
	for _, n := range numbers {
		some := len(bySeason[n]) > 0
		out = append(out, memberSeason{
			Number:         n,
			memberProgress: progressOf(m, bySeason[n], downloads[n], isHeld),
			Asked:          some && slices.Contains(reqs.Of(m.ID, n), u.ID),
			CanRemove:      some && (u.Admin || reqs.OnlyBy(m.ID, n, u.ID)),
			NotWanted:      notWanted[n],
		})
	}
	return out
}

// memberWantSeason asks for a season of a show in the library, as the web
// UI numbers it: what of it is neither wanted nor in the library is wanted
// from now on, and the season is the requester's too.
func (s *server) memberWantSeason(w http.ResponseWriter, r *http.Request, u store.User) {
	m, items, _, ok := s.memberTitleFor(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("season"))
	if err != nil {
		seerrError(w, http.StatusBadRequest, "invalid season")
		return
	}
	var get []store.Item
	known := false
	for _, it := range items {
		if tvdbSeason(it) != n {
			continue
		}
		known = true
		if it.State == store.Ignored && it.Path == "" {
			get = append(get, it)
		}
	}
	switch {
	case !m.IsShow() || !known:
		seerrError(w, http.StatusNotFound, "The show has no such season.")
		return
	case len(get) == 0:
		seerrError(w, http.StatusConflict, "Request for this media already exists.")
		return
	}
	if s.outOfSpace(w, u) {
		return
	}
	for _, it := range get {
		if err := s.st.SetItemWanted(it.ID, true); err != nil {
			seerrError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.st.AddSeasonRequests(m.ID, u.ID, []int{n}); err != nil {
		s.run.Warnf("could not record that %s asked for season %d of %s: %v", u.Name, n, m.Title, err)
	}
	if err := s.st.LogRequest(u.ID, m.ID, m.Kind, 1, time.Now()); err != nil {
		s.run.Warnf("could not log the request of %s: %v", m.Title, err)
	}
	s.record(store.EventAdded, m.ID, library.Describe(m, get), "requested by "+u.Name)
	s.run.Logf("%s requested %s", u.Name, library.Describe(m, get))
	s.spaceChanged()
	s.run.Wake()
	w.WriteHeader(http.StatusNoContent)
}

// memberSignInOptions tells the requests page how people sign in: whether
// it is the way in to all of unified, so that admins go on to the web UI,
// and whether OIDC and the password sign in too.
func (s *server) memberSignInOptions(w http.ResponseWriter, r *http.Request) {
	login, err := s.st.WebLogin()
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	front := login.Mode == store.LoginJellyfin
	writeJSON(w, map[string]bool{
		"front":    front,
		"oidc":     front && s.conf.Get().OIDC.Enabled(),
		"password": front && login.Hash != "",
	})
}

// memberUsers lists the people Jellyfin shows on its login screen, for the
// requests page to sign in by picking one, as Jellyfin's own page does. It
// needs no sign-in, and lists no one Jellyfin hides from its login screen.
func (s *server) memberUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.jellyfin().PublicUsers()
	if err != nil {
		s.jellyfinError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, users)
}

// memberUserImage passes on the profile picture of someone Jellyfin shows on
// its login screen; the browser can't reach Jellyfin at jellyfin_url itself.
func (s *server) memberUserImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c := s.jellyfin()
	users, err := c.PublicUsers()
	if err != nil {
		s.jellyfinError(w, err)
		return
	}
	if !slices.ContainsFunc(users, func(u jellyfin.PublicUser) bool { return u.ID == id && u.HasImage }) {
		seerrError(w, http.StatusNotFound, "No such picture.")
		return
	}
	img, kind, err := c.UserImage(id, 192)
	if err != nil {
		s.jellyfinError(w, err)
		return
	}
	if !strings.HasPrefix(kind, "image/") {
		kind = "application/octet-stream"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(img)
}

// memberChecked asks Jellyfin again whether someone may still sign in, and
// as what, before they delete anything: deleted files are gone for good.
// It answers the request itself when they may not, or Jellyfin can't say.
func (s *server) memberChecked(w http.ResponseWriter, u store.User) (store.User, bool) {
	u, err := s.checkUser(u)
	switch {
	case errors.Is(err, errUserGone):
		seerrError(w, http.StatusUnauthorized, "Your Jellyfin account may no longer sign in here.")
		return u, false
	case errors.Is(err, errCannotCheck):
		seerrError(w, http.StatusForbidden, "Sign out and in again before removing anything, so that unified can check your Jellyfin account.")
		return u, false
	case err != nil:
		s.run.Warnf("could not check with Jellyfin whether %s may still sign in: %v", u.Name, err)
		seerrError(w, http.StatusServiceUnavailable, "unified could not reach Jellyfin to check your account, so it removed nothing. Try again in a moment.")
		return u, false
	}
	return u, true
}

// memberTitleFor is the title in the request's path, with its items and who
// asked for what, or answers the request when there is none.
func (s *server) memberTitleFor(w http.ResponseWriter, r *http.Request) (store.Media, []store.Item, store.Requesters, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		seerrError(w, http.StatusBadRequest, "invalid id")
		return store.Media{}, nil, nil, false
	}
	m, err := s.st.Media(id)
	if err != nil {
		seerrError(w, http.StatusNotFound, "It is no longer in the library.")
		return store.Media{}, nil, nil, false
	}
	items, err := s.st.Items(id)
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return store.Media{}, nil, nil, false
	}
	reqs, err := s.st.Requesters()
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return store.Media{}, nil, nil, false
	}
	return m, items, reqs, true
}

// memberRemove takes a title out of the library: its downloads stop and its
// files are deleted. Anyone may remove what only they asked for; Jellyfin
// admins may remove anything.
func (s *server) memberRemove(w http.ResponseWriter, r *http.Request, u store.User) {
	m, items, reqs, ok := s.memberTitleFor(w, r)
	if !ok {
		return
	}
	if u, ok = s.memberChecked(w, u); !ok {
		return
	}
	if !u.Admin && !onlyBy(reqs, m, items, u.ID) {
		seerrError(w, http.StatusForbidden, "Only what you asked for, and nobody else wants, can be removed here. Ask the owner to remove "+m.Title+".")
		return
	}
	if err := s.run.Remove(r.Context(), m.ID, true, true); err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.spaceChanged()
	s.run.Logf("%s removed %s from the library, with its files", u.Name, m.Title)
	w.WriteHeader(http.StatusNoContent)
}

// memberRemoveSeason takes a season of a show out of the library: what of
// it is downloading stops, its files are deleted, and nothing of it is
// wanted any more. A show with nothing left goes from the library.
func (s *server) memberRemoveSeason(w http.ResponseWriter, r *http.Request, u store.User) {
	m, items, reqs, ok := s.memberTitleFor(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("season"))
	if err != nil {
		seerrError(w, http.StatusBadRequest, "invalid season")
		return
	}
	var wanted []store.Item
	var gone []int64
	for _, it := range items {
		if tvdbSeason(it) != n {
			continue
		}
		switch {
		case it.State == store.Wanted && it.Path == "":
			wanted = append(wanted, it)
		case it.State != store.Ignored || it.Path != "":
			gone = append(gone, it.ID)
		}
	}
	if !m.IsShow() || len(wanted)+len(gone) == 0 {
		seerrError(w, http.StatusNotFound, "Nothing of that season is in the library.")
		return
	}
	if u, ok = s.memberChecked(w, u); !ok {
		return
	}
	if !u.Admin && !reqs.OnlyBy(m.ID, n, u.ID) {
		seerrError(w, http.StatusForbidden, "Only seasons you asked for, and nobody else wants, can be removed here. Ask the owner to remove it.")
		return
	}
	// What is not grabbed yet first, so nothing new is grabbed meanwhile.
	for _, it := range wanted {
		if err := s.st.SetItemWanted(it.ID, false); err != nil {
			seerrError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.run.DeleteItems(r.Context(), m.ID, gone); err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.st.ForgetSeason(m.ID, n); err != nil {
		s.run.Warnf("could not forget who asked for season %d of %s: %v", n, m.Title, err)
	}
	// With nothing of it left, the show goes from the library, as though
	// never asked for.
	left, err := s.st.Items(m.ID)
	if err == nil && !slices.ContainsFunc(left, func(it store.Item) bool { return it.State != store.Ignored || it.Path != "" }) {
		if err := s.run.Remove(r.Context(), m.ID, false, true); err != nil {
			s.run.Warnf("could not remove %s, with nothing left of it, from the library: %v", m.Title, err)
		}
	}
	s.spaceChanged()
	s.run.Logf("%s removed season %d of %s, with its files", u.Name, n, m.Title)
	w.WriteHeader(http.StatusNoContent)
}

// ownerWants records that the owner wants a season of a title, or with
// store.WholeTitle all of it, in the web UI: no longer one requester's.
func (s *server) ownerWants(mediaID int64, season int) {
	if err := s.st.AddSeasonRequests(mediaID, store.Owner, []int{season}); err != nil {
		s.run.Warnf("could not record that the owner wants title %d: %v", mediaID, err)
	}
	s.spaceChanged()
}

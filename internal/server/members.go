package server

// The simple page for people who request (requests/ in the web UI): they
// sign in with Jellyfin through the Seerr API, search and request with it,
// and see here what they asked for, season by season, the rest of the
// library, and how much of their space it takes. They may remove a title,
// or a season of a show, that only they asked for (see store.Requesters).
// Everything sits behind the Seerr API's sign-in (signedIn), not the web
// UI's password, so it gives them nothing of the owner's API.

import (
	"context"
	"errors"
	"fmt"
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
// UI numbers it (askForSeason).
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
	if err := s.askForSeason(u, m, items, n); err != nil {
		seerrFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// askForSeason asks, for someone, for a season of a show in the library, as
// the web UI numbers it: what of it is neither wanted nor in the library is
// wanted from now on, and the season is theirs too. At their space limit
// they are refused. The requests page asks with it, and so do members in
// the web UI.
func (s *server) askForSeason(u store.User, m store.Media, items []store.Item, n int) error {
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
		return refuse(http.StatusNotFound, "The show has no such season.")
	case len(get) == 0:
		return refuse(http.StatusConflict, requestExists)
	}
	if err := s.spaceLeft(u); err != nil {
		return err
	}
	for _, it := range get {
		if err := s.st.SetItemWanted(it.ID, true); err != nil {
			return err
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
	return nil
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

// checkedMember asks Jellyfin again whether someone may still sign in, and
// as what, before they delete anything: deleted files are gone for good.
// It refuses them when they may not, or Jellyfin can't say.
func (s *server) checkedMember(u store.User) (store.User, error) {
	u, err := s.checkUser(u)
	switch {
	case errors.Is(err, errUserGone):
		return u, refuse(http.StatusUnauthorized, "Your Jellyfin account may no longer sign in here.")
	case errors.Is(err, errCannotCheck):
		return u, refuse(http.StatusForbidden, "Sign out and in again before removing anything, so that unified can check your Jellyfin account.")
	case err != nil:
		s.run.Warnf("could not check with Jellyfin whether %s may still sign in: %v", u.Name, err)
		return u, refuse(http.StatusServiceUnavailable, "unified could not reach Jellyfin to check your account, so it removed nothing. Try again in a moment.")
	}
	return u, nil
}

// memberTitleFor is the title in the request's path, with its items and who
// asked for what, or answers the request when there is none.
func (s *server) memberTitleFor(w http.ResponseWriter, r *http.Request) (store.Media, []store.Item, store.Requesters, bool) {
	m, items, reqs, err := s.titleFor(r)
	if err != nil {
		seerrFail(w, err)
		return m, nil, nil, false
	}
	return m, items, reqs, true
}

// titleFor is the title in the request's path, with its items and who
// asked for what.
func (s *server) titleFor(r *http.Request) (store.Media, []store.Item, store.Requesters, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return store.Media{}, nil, nil, refuse(http.StatusBadRequest, "invalid id")
	}
	m, err := s.st.Media(id)
	if err != nil {
		return store.Media{}, nil, nil, refuse(http.StatusNotFound, "It is no longer in the library.")
	}
	items, err := s.st.Items(id)
	if err != nil {
		return store.Media{}, nil, nil, err
	}
	reqs, err := s.st.Requesters()
	if err != nil {
		return store.Media{}, nil, nil, err
	}
	return m, items, reqs, nil
}

// memberRemove takes a title out of the library, for the requests page
// (removeTitle), asking Jellyfin first whether whoever asks still may.
func (s *server) memberRemove(w http.ResponseWriter, r *http.Request, u store.User) {
	m, items, reqs, ok := s.memberTitleFor(w, r)
	if !ok {
		return
	}
	if err := s.removeTitle(r.Context(), u, m, items, reqs, true); err != nil {
		seerrFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// removeTitle takes a title out of the library for someone: its downloads
// stop and its files are deleted. Anyone may remove what only they asked
// for; admins may remove anything. With recheck, Jellyfin is asked first
// whether they still may sign in, and as what.
func (s *server) removeTitle(ctx context.Context, u store.User, m store.Media, items []store.Item, reqs store.Requesters, recheck bool) error {
	if recheck {
		var err error
		if u, err = s.checkedMember(u); err != nil {
			return err
		}
	}
	if !u.Admin && !onlyBy(reqs, m, items, u.ID) {
		return refuse(http.StatusForbidden, "Someone else wants "+m.Title+" too, so you can't remove it. You can withdraw your request instead: it stays for them, and no longer counts towards your space.")
	}
	if err := s.run.Remove(ctx, m.ID, true, true); err != nil {
		return err
	}
	s.spaceChanged()
	s.run.Logf("%s removed %s from the library, with its files", u.Name, m.Title)
	return nil
}

// memberRemoveSeason takes a season of a show out of the library, for the
// requests page (removeSeason), asking Jellyfin first whether whoever asks
// still may.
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
	if err := s.removeSeason(r.Context(), u, m, items, reqs, n, true); err != nil {
		seerrFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// removeSeason takes a season of a show out of the library for someone:
// what of it is downloading stops, its files are deleted, and nothing of it
// is wanted any more. A show with nothing left goes from the library.
// Anyone may remove a season only they asked for; admins any. With
// recheck, Jellyfin is asked first whether they still may sign in, and as
// what.
func (s *server) removeSeason(ctx context.Context, u store.User, m store.Media, items []store.Item, reqs store.Requesters, n int, recheck bool) error {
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
		return refuse(http.StatusNotFound, "Nothing of that season is in the library.")
	}
	if err := s.maySeason(u, m, reqs, n, recheck); err != nil {
		return err
	}
	// What is not grabbed yet first, so nothing new is grabbed meanwhile.
	for _, it := range wanted {
		if err := s.st.SetItemWanted(it.ID, false); err != nil {
			return err
		}
	}
	if err := s.run.DeleteItems(ctx, m.ID, gone); err != nil {
		return err
	}
	if err := s.st.ForgetSeason(m.ID, n); err != nil {
		s.run.Warnf("could not forget who asked for season %d of %s: %v", n, m.Title, err)
	}
	// With nothing of it left, the show goes from the library, as though
	// never asked for.
	left, err := s.st.Items(m.ID)
	if err == nil && !slices.ContainsFunc(left, func(it store.Item) bool { return it.State != store.Ignored || it.Path != "" }) {
		if err := s.run.Remove(ctx, m.ID, false, true); err != nil {
			s.run.Warnf("could not remove %s, with nothing left of it, from the library: %v", m.Title, err)
		}
	}
	s.spaceChanged()
	s.run.Logf("%s removed season %d of %s, with its files", u.Name, n, m.Title)
	return nil
}

// maySeason refuses someone who may not remove a season of a show, or stop
// wanting it: anyone may what only they asked for, admins anything. With
// recheck, Jellyfin is asked first whether they still may sign in, and as
// what.
func (s *server) maySeason(u store.User, m store.Media, reqs store.Requesters, n int, recheck bool) error {
	if recheck {
		var err error
		if u, err = s.checkedMember(u); err != nil {
			return err
		}
	}
	if !u.Admin && !reqs.OnlyBy(m.ID, n, u.ID) {
		return refuse(http.StatusForbidden, "Someone else wants this season too, so you can't remove it. You can withdraw your request instead: it stays for them, and no longer counts towards your space.")
	}
	return nil
}

// wantedBy records that whoever is signed in to the web UI wants a season
// of a title, or with store.WholeTitle all of it: a Jellyfin admin as
// themselves, with the request logged, and the owner as store.Owner.
// Members ask with askForSeason and requestTitle instead.
func (s *server) wantedBy(v viewer, m store.Media, season int) {
	if err := s.st.AddSeasonRequests(m.ID, v.ID, []int{season}); err != nil {
		s.run.Warnf("could not record that %s wants %s: %v", v.user().Name, m.Title, err)
	}
	if v.jellyfin() {
		if err := s.st.LogRequest(v.ID, m.ID, m.Kind, 1, time.Now()); err != nil {
			s.run.Warnf("could not log the request of %s: %v", m.Title, err)
		}
	}
	s.spaceChanged()
}

// seasonsWithSomething are the seasons of a title, as season_requests
// numbers them, with anything wanted or in the library; a movie's is 0.
func seasonsWithSomething(items []store.Item) []int {
	var out []int
	for _, it := range items {
		if n := tvdbSeason(it); (it.State != store.Ignored || it.Path != "") && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// withdraw takes back someone's request for a season of a show, or with
// store.WholeTitle for all they asked for of a title, where someone else
// wants it too. Nothing is deleted and nothing stops: it stays for the
// others, and no longer counts towards their space. What only they asked
// for is not withdrawn but removed (removeSeason, removeTitle), which
// deletes its files, so withdrawing refuses it: the others may have
// withdrawn meanwhile, and nothing should be left that nobody asked for.
func (s *server) withdraw(u store.User, m store.Media, items []store.Item, reqs store.Requesters, n int) error {
	seasons := seasonsWithSomething(items)
	var mine []int
	if n == store.WholeTitle {
		for _, k := range seasons {
			if slices.Contains(reqs.Of(m.ID, k), u.ID) {
				mine = append(mine, k)
			}
		}
	} else {
		if !m.IsShow() || !slices.Contains(seasons, n) {
			return refuse(http.StatusNotFound, "Nothing of that season is in the library.")
		}
		if slices.Contains(reqs.Of(m.ID, n), u.ID) {
			mine = []int{n}
		}
	}
	what := m.Title
	if n != store.WholeTitle {
		what = fmt.Sprintf("season %d of %s", n, m.Title)
	}
	if len(mine) == 0 {
		return refuse(http.StatusConflict, "You haven't asked for "+what+", so there is nothing to withdraw.")
	}
	for _, k := range mine {
		if !reqs.OnlyBy(m.ID, k, u.ID) {
			continue
		}
		if n == store.WholeTitle && m.IsShow() {
			return refuse(http.StatusConflict, fmt.Sprintf("Nobody else wants season %d of %s, so you can't withdraw from all of it. Remove that season first, which deletes its files, then withdraw from the rest.", k, m.Title))
		}
		return refuse(http.StatusConflict, "Nobody else wants "+what+" any more, so withdrawing would leave it with no one. Remove it instead, which deletes its files.")
	}
	if err := s.st.Withdraw(m.ID, u.ID, n, seasons); err != nil {
		return err
	}
	s.spaceChanged()
	title := library.Describe(m, nil)
	if n != store.WholeTitle {
		title = fmt.Sprintf("%s season %d", m.Title, n)
	}
	s.record(store.EventWithdrawn, m.ID, title, u.Name+" no longer asks for it; it stays for the others who want it")
	s.run.Logf("%s withdrew their request for %s, which stays for the others who want it", u.Name, what)
	return nil
}

// withdrawTitle takes back the viewer's request for all they asked for of
// a title, which others want too (withdraw).
func (s *server) withdrawTitle(w http.ResponseWriter, r *http.Request) {
	s.withdrawFrom(w, r, store.WholeTitle)
}

// withdrawSeason takes back the viewer's request for a season of a show,
// which others want too (withdraw).
func (s *server) withdrawSeason(w http.ResponseWriter, r *http.Request) {
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	s.withdrawFrom(w, r, int(season))
}

// withdrawnView answers a withdrawal, which never removes anything:
// removing is a request of its own (DELETE /api/media/{id}, and of a
// season), so the UI can't mistake one for the other.
type withdrawnView struct {
	// Always "withdrawn": the request went, the files stay for the others.
	Done string `json:"done"`
}

func (s *server) withdrawFrom(w http.ResponseWriter, r *http.Request, n int) {
	m, items, reqs, err := s.titleFor(r)
	if err == nil {
		err = s.withdraw(viewerOf(r).user(), m, items, reqs, n)
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, withdrawnView{Done: "withdrawn"})
}

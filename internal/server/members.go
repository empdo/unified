package server

// People who sign in with Jellyfin rather than as the owner, the members
// (roles.go): the sign-in page's part of the Seerr API (who Jellyfin lists,
// and how one signs in here), and what they do in the web UI: ask for
// seasons, remove what only they asked for, which deletes its files, and
// withdraw from what others want too, which deletes nothing. Who asked for
// what is store.Requesters.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"unified/internal/jellyfin"
	"unified/internal/library"
	"unified/internal/store"
)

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

// askForSeason asks, for someone, for a season of a show in the library, as
// the web UI numbers it: what of it is neither wanted nor in the library is
// wanted from now on, and the season is theirs too. At their space limit
// they are refused. Members ask with it in the web UI.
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
	s.space.Changed()
	s.run.Wake()
	return nil
}

// signInOptionsView is how people sign in here, for the sign-in page.
type signInOptionsView struct {
	// Jellyfin accounts are the way in to all of unified.
	Front bool `json:"front"`
	// Single sign-on, as the Jellyfin account of the same user name.
	OIDC bool `json:"oidc"`
	// unified's own password, for whoever runs it.
	Password bool `json:"password"`
	// Single sign-on for whoever runs it, while it signs in only them.
	OwnerSSO bool `json:"ownerSSO"`
	// The single sign-on provider's name for its button, such as Pocket ID;
	// empty for "single sign-on".
	OIDCName string `json:"oidcName"`
}

// memberSignInOptions tells the sign-in page how people sign in: whether
// Jellyfin accounts are the way in to all of unified (front), whether OIDC
// signs in as the Jellyfin account of the same name, and the owner's own
// ways in, to link to for whoever runs the server: the password, or OIDC
// while it signs in only the owner.
func (s *server) memberSignInOptions(w http.ResponseWriter, r *http.Request) {
	login, err := s.st.WebLogin()
	if err != nil {
		seerrError(w, http.StatusInternalServerError, err.Error())
		return
	}
	front := login.Mode == store.LoginJellyfin
	c := s.conf.Get().OIDC
	oidc := c.Enabled()
	name := ""
	if oidc {
		name = c.Name
	}
	writeJSON(w, signInOptionsView{
		Front:    front,
		OIDC:     front && oidc,
		Password: s.passwordUsable(login),
		OwnerSSO: !front && oidc,
		OIDCName: name,
	})
}

// memberUsers lists the people Jellyfin shows on its login screen, for the
// sign-in page to sign in by picking one, as Jellyfin's own page does. It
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
	s.space.Changed()
	s.run.Logf("%s removed %s from the library, with its files", u.Name, m.Title)
	return nil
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
	s.space.Changed()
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
	s.space.Changed()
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
		return refuse(http.StatusConflict, "Nobody else wants "+what+", so withdrawing would leave it with no one. Remove it instead, which deletes its files.")
	}
	if err := s.st.Withdraw(m.ID, u.ID, n, seasons); err != nil {
		return err
	}
	s.space.Changed()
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
	Done string `json:"done" ts:"'withdrawn'"`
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

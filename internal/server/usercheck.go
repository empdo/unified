package server

// People signed in through the Seerr API stay signed in for a month, and
// meanwhile their Jellyfin account may be deleted or disabled, or lose its
// admin rights. So unified asks Jellyfin about them again once an hour, and
// always before they delete files.
//
// It asks with jellyfin_api_key when there is one. Without it, unified
// keeps the Jellyfin session a sign-in opened, rather than end it at once,
// and asks with its token; that also tells when someone signed it out in
// Jellyfin. The token is as good as the user's password in Jellyfin, so it
// is only kept while there is no API key and the user has a session, is
// never sent back to anyone, and is dropped, and its Jellyfin session
// ended, when they sign out.

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"unified/internal/jellyfin"
	"unified/internal/store"
)

const (
	// How long Jellyfin's word on a user holds before it is asked again.
	userCheckLife = time.Hour
	// How long to wait after a check that got no answer before trying
	// again, so that while Jellyfin is down not every request waits on it.
	userCheckRetry = time.Minute
	// A check holds up a request, so it waits less long than a sign-in.
	userCheckTimeout = 5 * time.Second
)

var (
	// errUserGone is a user whose Jellyfin account is gone or disabled, or
	// whose session in Jellyfin was signed out: they may not stay signed in.
	errUserGone = errors.New("the Jellyfin account is gone, disabled or signed out")
	// errCannotCheck is a user unified has no way to ask Jellyfin about: there
	// is no API key, and no token was kept when they signed in.
	errCannotCheck = errors.New("there is no jellyfin_api_key to check users with, and no token from their sign-in")
)

// userChecks keeps track of when users were last tried, so that the many
// requests an app sends at once don't each ask Jellyfin about them.
type userChecks struct {
	mu    sync.Mutex
	tried map[int64]time.Time
}

// due reports whether to ask about a user now, and if so notes the try.
func (c *userChecks) due(userID int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.tried[userID]; ok && time.Since(t) < userCheckRetry {
		return false
	}
	if c.tried == nil {
		c.tried = map[int64]time.Time{}
	}
	c.tried[userID] = time.Now()
	return true
}

// checkUser asks Jellyfin whether a signed-in user may still sign in, and
// whether as an admin, and saves the answer: their name and rights, or, if
// they may not, the end of their sessions, with errUserGone. Any other
// error means no answer, and u is as last known.
func (s *server) checkUser(u store.User) (store.User, error) {
	ju, err := s.lookUpUser(u)
	if err == nil && ju.Disabled {
		err = errUserGone
	}
	if errors.Is(err, errUserGone) {
		if err := s.st.EndUserSessions(u.ID); err != nil {
			return u, err
		}
		s.run.Logf("%s was signed out of requests: %v", u.Name, err)
		return u, err
	}
	if err != nil {
		return u, err
	}
	wasAdmin := u.Admin
	u.Name, u.Admin, u.CheckedAt = ju.Name, ju.Admin, time.Now()
	if u, err = s.st.SaveUser(u); err != nil {
		return u, err
	}
	if wasAdmin && !u.Admin {
		s.run.Logf("%s is no longer an admin in Jellyfin, so not here either", u.Name)
	}
	return u, nil
}

// lookUpUser asks Jellyfin about a user: with the API key when there is
// one, and with the token kept from their sign-in when there is none, or
// Jellyfin refuses the key. It returns errUserGone when Jellyfin says
// there is no such user, or refuses the token.
func (s *server) lookUpUser(u store.User) (jellyfin.User, error) {
	c := s.conf.Get()
	jf := jellyfin.New(c.JellyfinURL)
	jf.HTTP.Timeout = userCheckTimeout
	noWay := errCannotCheck
	if c.JellyfinAPIKey != "" {
		ju, err := jf.UserByID(c.JellyfinAPIKey, u.JellyfinID)
		switch {
		case err == nil:
			return ju, nil
		case errors.Is(err, jellyfin.ErrNotFound):
			// Only Jellyfin's own word that the account is gone counts,
			// not that of a proxy in front of it that lost its way, so the
			// key must work for something else.
			if _, _, err := jf.ServerInfo(c.JellyfinAPIKey); err != nil {
				return ju, err
			}
			return ju, errUserGone
		case !errors.Is(err, jellyfin.ErrDenied):
			return ju, err
		}
		noWay = fmt.Errorf("jellyfin refused jellyfin_api_key, and no token was kept from %s's sign-in", u.Name)
	}
	token, err := s.st.JellyfinToken(u.ID)
	if err != nil {
		return jellyfin.User{}, err
	}
	if token == "" {
		return jellyfin.User{}, noWay
	}
	ju, err := jf.Me(token)
	if errors.Is(err, jellyfin.ErrDenied) {
		// A sign-in meanwhile ends the session of the one before, so a
		// refused token only counts if it is still the one kept.
		now, err := s.st.JellyfinToken(u.ID)
		if err != nil {
			return ju, err
		}
		if now != token {
			return ju, errors.New("they signed in again meanwhile")
		}
		return ju, errUserGone
	}
	return ju, err
}

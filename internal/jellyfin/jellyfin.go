// Package jellyfin signs users in against a Jellyfin server, as Seerr does:
// with a user name and password, or with Quick Connect. It also looks them
// up again, to tell whether they may still sign in.
package jellyfin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrDenied is a sign-in Jellyfin refused: a wrong password, or a Quick
// Connect code nobody approved. It is also a token or API key it refused.
var ErrDenied = errors.New("jellyfin refused the sign-in")

// ErrNotFound is what Jellyfin answers for something it does not have, such
// as a user who was deleted.
var ErrNotFound = errors.New("jellyfin: not found")

type Client struct {
	Base string
	HTTP *http.Client
}

func New(base string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 15 * time.Second}}
}

// User is who signed in, or was looked up.
type User struct {
	ID       string
	Name     string
	Admin    bool
	Disabled bool
	// Token is the session a sign-in opened in Jellyfin, which SignOut
	// ends; "" for a user looked up.
	Token string
}

// authHeader identifies unified to Jellyfin as a client device, with the
// user's token once there is one.
func authHeader(token string) string {
	h := `MediaBrowser Client="unified", Device="unified", DeviceId="unified-requests", Version="1"`
	if token != "" {
		h += `, Token="` + token + `"`
	}
	return h
}

func (c *Client) post(path, token string, body, out any) error {
	return c.do("POST", path, token, body, out)
}

func (c *Client) do(method, path, token string, body, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequest(method, c.Base+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", authHeader(token))
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// Errors name the path without its query, which may hold a secret.
	where, _, _ := strings.Cut(path, "?")
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrDenied
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: %s", ErrNotFound, where)
	case resp.StatusCode >= 300:
		return fmt.Errorf("jellyfin: %s for %s", resp.Status, where)
	case out == nil:
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// PublicUser is someone Jellyfin shows on its login screen: every user not
// hidden from it ("Hide this user from login screens").
type PublicUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// They have a profile picture.
	HasImage bool `json:"hasImage"`
}

// PublicUsers lists the users Jellyfin shows on its login screen, which
// needs no sign-in.
func (c *Client) PublicUsers() ([]PublicUser, error) {
	var list []struct {
		ID              string `json:"Id"`
		Name            string `json:"Name"`
		PrimaryImageTag string `json:"PrimaryImageTag"`
	}
	if err := c.do("GET", "/Users/Public", "", nil, &list); err != nil {
		return nil, err
	}
	out := []PublicUser{}
	for _, u := range list {
		out = append(out, PublicUser{ID: u.ID, Name: u.Name, HasImage: u.PrimaryImageTag != ""})
	}
	return out, nil
}

// UserImage fetches a user's profile picture, at most size pixels wide, as
// its bytes and media type.
func (c *Client) UserImage(id string, size int) ([]byte, string, error) {
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/Users/%s/Images/Primary?fillWidth=%d&fillHeight=%d&quality=90", c.Base, url.PathEscape(id), size, size), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", authHeader(""))
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, "", fmt.Errorf("%w: picture of %s", ErrNotFound, id)
	case resp.StatusCode >= 300:
		return nil, "", fmt.Errorf("jellyfin: %s for the picture of %s", resp.Status, id)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return b, resp.Header.Get("Content-Type"), err
}

// userDTO is a user as Jellyfin's API gives one.
type userDTO struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Policy struct {
		IsAdministrator bool `json:"IsAdministrator"`
		IsDisabled      bool `json:"IsDisabled"`
	} `json:"Policy"`
}

func (d userDTO) user() User {
	return User{ID: d.ID, Name: d.Name, Admin: d.Policy.IsAdministrator, Disabled: d.Policy.IsDisabled}
}

type authResult struct {
	User        userDTO `json:"User"`
	AccessToken string  `json:"AccessToken"`
}

// finish turns a sign-in into its user, with the token of the session it
// opened. Every sign-in comes from the same device, and Jellyfin ends the
// session a user's last sign-in from it opened, so unified never has more
// than one per user in Jellyfin's list of devices.
func (c *Client) finish(r authResult) User {
	u := r.User.user()
	u.Token = r.AccessToken
	return u
}

// SignOut ends the session a sign-in opened.
func (c *Client) SignOut(token string) error {
	return c.post("/Sessions/Logout", token, nil, nil)
}

// Me looks up whose session a token is. It returns ErrDenied when the
// session was signed out, or its user deleted or disabled.
func (c *Client) Me(token string) (User, error) {
	var d userDTO
	if err := c.do("GET", "/Users/Me", token, nil, &d); err != nil {
		return User{}, err
	}
	return d.user(), nil
}

// UserByID looks up a user with an API key. It returns ErrNotFound when
// there is no such user, and ErrDenied when Jellyfin refuses the key.
func (c *Client) UserByID(apiKey, id string) (User, error) {
	var d userDTO
	if err := c.do("GET", "/Users/"+url.PathEscape(id), apiKey, nil, &d); err != nil {
		return User{}, err
	}
	return d.user(), nil
}

// UserByName looks up a user by name, as Jellyfin compares names: without
// regard to case. It returns ErrNotFound when there is no such user, and
// ErrDenied when Jellyfin refuses the key.
func (c *Client) UserByName(apiKey, name string) (User, error) {
	var list []userDTO
	if err := c.do("GET", "/Users", apiKey, nil, &list); err != nil {
		return User{}, err
	}
	for _, d := range list {
		if strings.EqualFold(d.Name, name) {
			return d.user(), nil
		}
	}
	return User{}, fmt.Errorf("%w: no user named %s", ErrNotFound, name)
}

// SignIn checks a user name and password.
func (c *Client) SignIn(name, password string) (User, error) {
	var r authResult
	if err := c.post("/Users/AuthenticateByName", "", map[string]string{"Username": name, "Pw": password}, &r); err != nil {
		return User{}, err
	}
	return c.finish(r), nil
}

// QuickConnect starts a Quick Connect sign-in. The user approves the code
// in a Jellyfin app they are signed in to; then QuickConnectUser with the
// secret tells who they are.
func (c *Client) QuickConnect() (code, secret string, err error) {
	var r struct {
		Code   string `json:"Code"`
		Secret string `json:"Secret"`
	}
	if err := c.post("/QuickConnect/Initiate", "", nil, &r); err != nil {
		return "", "", err
	}
	return r.Code, r.Secret, nil
}

// QuickConnectUser finishes a Quick Connect sign-in once its code is
// approved; before that it returns ErrDenied, and for a code Jellyfin no
// longer knows (it keeps them for minutes) ErrNotFound. It asks first, as
// Jellyfin's own apps do: signing in with a code not yet approved is "not
// found" too in newer versions of Jellyfin.
func (c *Client) QuickConnectUser(secret string) (User, error) {
	var state struct {
		Authenticated bool `json:"Authenticated"`
	}
	if err := c.do("GET", "/QuickConnect/Connect?Secret="+url.QueryEscape(secret), "", nil, &state); err != nil {
		return User{}, err
	}
	if !state.Authenticated {
		return User{}, ErrDenied
	}
	var r authResult
	if err := c.post("/Users/AuthenticateWithQuickConnect", "", map[string]string{"Secret": secret}, &r); err != nil {
		return User{}, err
	}
	return c.finish(r), nil
}

// With an API key (Dashboard → API Keys), unified tells Jellyfin about files
// it adds, changes and deletes, so they show up without waiting for a scan.

// ServerInfo checks an API key, and names the server and its version.
func (c *Client) ServerInfo(apiKey string) (name, version string, err error) {
	var info struct {
		ServerName string `json:"ServerName"`
		Version    string `json:"Version"`
	}
	err = c.do("GET", "/System/Info", apiKey, nil, &info)
	return info.ServerName, info.Version, err
}

// Library is one of Jellyfin's libraries, with its folders as Jellyfin sees
// them. CollectionType is "movies", "tvshows", ... or "" for mixed content.
type Library struct {
	Name           string   `json:"Name"`
	CollectionType string   `json:"CollectionType"`
	Locations      []string `json:"Locations"`
}

func (c *Client) Libraries(apiKey string) ([]Library, error) {
	var libs []Library
	err := c.do("GET", "/Library/VirtualFolders", apiKey, nil, &libs)
	return libs, err
}

// MediaUpdated tells Jellyfin that files changed in these folders, given as
// Jellyfin sees them, so it scans just those.
func (c *Client) MediaUpdated(apiKey string, paths []string) error {
	type update struct {
		Path       string `json:"Path"`
		UpdateType string `json:"UpdateType"`
	}
	var updates []update
	for _, p := range paths {
		updates = append(updates, update{p, "Modified"})
	}
	return c.do("POST", "/Library/Media/Updated", apiKey, map[string]any{"Updates": updates}, nil)
}

// RefreshLibrary has Jellyfin scan every library, for when it is not known
// where in them a change is.
func (c *Client) RefreshLibrary(apiKey string) error {
	return c.do("POST", "/Library/Refresh", apiKey, nil, nil)
}

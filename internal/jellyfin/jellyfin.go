// Package jellyfin signs users in against a Jellyfin server, as Seerr does:
// with a user name and password, or with Quick Connect.
package jellyfin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ErrDenied is a sign-in Jellyfin refused: a wrong password, or a Quick
// Connect code nobody approved.
var ErrDenied = errors.New("jellyfin refused the sign-in")

type Client struct {
	Base string
	HTTP *http.Client
}

func New(base string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 15 * time.Second}}
}

// User is who signed in.
type User struct {
	ID    string
	Name  string
	Admin bool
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
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequest("POST", c.Base+path, &buf)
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
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrDenied
	case resp.StatusCode >= 300:
		return fmt.Errorf("jellyfin: %s for %s", resp.Status, path)
	case out == nil:
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type authResult struct {
	User struct {
		ID     string `json:"Id"`
		Name   string `json:"Name"`
		Policy struct {
			IsAdministrator bool `json:"IsAdministrator"`
		} `json:"Policy"`
	} `json:"User"`
	AccessToken string `json:"AccessToken"`
}

// finish turns a sign-in into its user, and signs the session it opened
// out again: unified only needs to know who it is, and this keeps a stale
// "unified" device from piling up in Jellyfin's list of sessions.
func (c *Client) finish(r authResult) User {
	if r.AccessToken != "" {
		c.post("/Sessions/Logout", r.AccessToken, nil, nil)
	}
	return User{ID: r.User.ID, Name: r.User.Name, Admin: r.User.Policy.IsAdministrator}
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
// approved; before that it returns ErrDenied.
func (c *Client) QuickConnectUser(secret string) (User, error) {
	var r authResult
	if err := c.post("/Users/AuthenticateWithQuickConnect", "", map[string]string{"Secret": secret}, &r); err != nil {
		return User{}, err
	}
	return c.finish(r), nil
}

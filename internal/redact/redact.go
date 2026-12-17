// Package redact keeps secrets that travel in URLs out of error messages,
// which end up in the log and the web UI's Activity list. Go's HTTP client
// repeats the whole URL it asked in its errors ("Get \"…?apikey=…\": …"),
// and indexers, trackers and webhooks put their keys there.
package redact

import (
	"errors"
	"net/url"
	"strings"
)

// secretParams are query parameters that carry a key, a passkey or a token,
// by their name in lower case: Prowlarr and Jackett's apikey, TMDB's and
// Subdl's api_key, private trackers' passkey and torrent_pass.
var secretParams = map[string]bool{
	"apikey": true, "api_key": true, "key": true,
	"passkey": true, "pass_key": true, "torrent_pass": true, "authkey": true, "rsskey": true,
	"token": true, "access_token": true, "auth": true,
	"secret": true, "password": true, "pass": true, "sig": true, "signature": true,
}

// Hidden stands in for a secret taken out.
const Hidden = "REDACTED"

// URL returns raw with the values of its secret query parameters, and any
// user name and password in it, replaced by Hidden. Anything that does not
// parse as a URL is returned as it is.
func URL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.RawQuery == "" && u.User == nil) {
		return raw
	}
	if u.User != nil {
		u.User = url.User(Hidden)
	}
	if u.RawQuery != "" {
		// Only the values change, so the rest of the query keeps its order
		// and its spelling, as the message is read by people.
		parts := strings.Split(u.RawQuery, "&")
		for i, p := range parts {
			name, _, found := strings.Cut(p, "=")
			if n, err := url.QueryUnescape(name); err == nil && found && secretParams[strings.ToLower(n)] {
				parts[i] = name + "=" + Hidden
			}
		}
		u.RawQuery = strings.Join(parts, "&")
	}
	return u.String()
}

// Err hides the secrets in the URL that an error from Go's HTTP client
// names, as URL does. Call it on the client's error itself, before wrapping
// it, since a wrapping message is made from the error's text at once.
func Err(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = URL(ue.URL)
	}
	return err
}

// Whole replaces the URL that an error from Go's HTTP client names with its
// scheme and host alone: for webhooks, whose path is the secret itself, as
// in Discord's and Home Assistant's.
func Whole(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, perr := url.Parse(ue.URL); perr == nil && u.Host != "" {
			ue.URL = u.Scheme + "://" + u.Host + "/…"
		} else {
			ue.URL = "…"
		}
	}
	return err
}

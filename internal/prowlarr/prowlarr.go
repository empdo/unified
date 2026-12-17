// Package prowlarr reads the list of indexers from a Prowlarr server, so
// that unified can search the ones Prowlarr has instead of each being added
// by hand. Prowlarr's API (v1) is documented at https://prowlarr.com/docs/api/.
package prowlarr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"unified/internal/redact"
)

// Indexer is one of Prowlarr's, as GET /api/v1/indexer lists it; only what
// unified uses.
type Indexer struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Enable bool   `json:"enable"`
	// "torrent" or "usenet" ("unknown" for a few).
	Protocol string `json:"protocol"`
}

// Torrent reports whether unified can search the indexer.
func (i Indexer) Torrent() bool { return strings.EqualFold(i.Protocol, "torrent") }

// Client asks one Prowlarr server.
type Client struct {
	base   string
	key    string
	client *http.Client
}

// New returns a client for the server at address, such as
// "http://prowlarr:9696", with its API key.
func New(address, apiKey string) *Client {
	return &Client{base: Normalize(address), key: strings.TrimSpace(apiKey), client: &http.Client{Timeout: 30 * time.Second}}
}

// Normalize trims an address of spaces and trailing slashes.
func Normalize(address string) string { return strings.TrimRight(strings.TrimSpace(address), "/") }

// FeedURL is the Torznab address of Prowlarr's indexer id.
func FeedURL(address string, id int) string { return fmt.Sprintf("%s/%d/api", Normalize(address), id) }

// SameURL reports whether two addresses are the same place: same scheme,
// host and port (a default port is the same as none), and path, but for a
// trailing slash. The query, such as an apikey, is not compared.
func SameURL(a, b string) bool {
	ua, ea := url.Parse(strings.TrimSpace(a))
	ub, eb := url.Parse(strings.TrimSpace(b))
	if ea != nil || eb != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(hostPort(ua), hostPort(ub)) &&
		strings.TrimRight(ua.Path, "/") == strings.TrimRight(ub.Path, "/")
}

func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	return strings.ToLower(u.Hostname()) + ":" + port
}

// Indexers lists the indexers Prowlarr has.
func (c *Client) Indexers(ctx context.Context) ([]Indexer, error) {
	var out []Indexer
	if err := c.get(ctx, "/api/v1/indexer", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Paused returns, by indexer id, until when Prowlarr has paused the indexers
// that it did after failures; those that are not paused are left out.
func (c *Client) Paused(ctx context.Context) (map[int]time.Time, error) {
	var status []struct {
		IndexerID    int        `json:"indexerId"`
		DisabledTill *time.Time `json:"disabledTill"`
	}
	if err := c.get(ctx, "/api/v1/indexerstatus", &status); err != nil {
		return nil, err
	}
	out := map[int]time.Time{}
	for _, s := range status {
		if s.DisabledTill != nil && s.DisabledTill.After(time.Now()) {
			out[s.IndexerID] = *s.DisabledTill
		}
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, path string, into any) error {
	if c.base == "" {
		return errors.New("Prowlarr's address is empty")
	}
	if !strings.HasPrefix(c.base, "http://") && !strings.HasPrefix(c.base, "https://") {
		return errors.New("Prowlarr's address must start with http:// or https://")
	}
	if c.key == "" {
		return errors.New("Prowlarr's API key is empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return fmt.Errorf("Prowlarr's address is not valid: %w", redact.Err(err))
	}
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach Prowlarr: %w", redact.Err(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("could not read Prowlarr's answer: %w", redact.Err(err))
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errors.New("Prowlarr did not accept the API key; copy it from Prowlarr under Settings → General")
	case resp.StatusCode == http.StatusNotFound:
		return errors.New("Prowlarr's API was not found at that address; check it, and any URL base Prowlarr runs under")
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("Prowlarr answered %s", resp.Status)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return errors.New("that address answered, but not as Prowlarr's API does; is it Prowlarr's?")
	}
	return nil
}

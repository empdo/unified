// Package torznab searches Torznab indexers (Prowlarr, Jackett, or trackers
// that speak the protocol themselves).
package torznab

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"unified/internal/config"
)

// Standard Torznab category ids.
const (
	Movies = 2000
	TV     = 5000
)

type Release struct {
	Indexer string
	Title   string
	// Link is a magnet URI or a URL that serves a .torrent file.
	Link    string
	Size    int64
	Seeders int // -1 when the indexer does not report it
}

type feed struct {
	Items []struct {
		Title     string `xml:"title"`
		Link      string `xml:"link"`
		Size      int64  `xml:"size"`
		Enclosure struct {
			URL    string `xml:"url,attr"`
			Length int64  `xml:"length,attr"`
		} `xml:"enclosure"`
		Attrs []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:"value,attr"`
		} `xml:"attr"`
	} `xml:"channel>item"`
}

// Each request has its indexer's own timeout; see config.Indexer.Timeout.
var client = &http.Client{}

func Search(ctx context.Context, ix config.Indexer, query string, category int) ([]Release, error) {
	body, err := get(ctx, ix, url.Values{
		"t":     {"search"},
		"q":     {query},
		"cat":   {strconv.Itoa(category)},
		"limit": {"100"},
	})
	if err != nil {
		return nil, err
	}
	return parse(ix, body)
}

// IDs are what an ID search looks for: a movie or show by its ids, and for
// a show a season, or one episode of it. Zero fields are left out.
type IDs struct {
	TMDB, TVDB int
	IMDB       string // "tt0133093"
	Season     int
	Episode    int
}

// SearchByID searches an indexer for a movie (category Movies) or show
// (TV) by its ids, as a tvsearch or movie search. It reports false, and
// searches nothing, when the indexer can't be searched by any of the ids
// given: the caller searches by text instead.
func SearchByID(ctx context.Context, ix config.Indexer, ids IDs, category int) ([]Release, bool, error) {
	caps, err := capsOf(ctx, ix)
	if err != nil {
		return nil, true, err
	}
	q := url.Values{"cat": {strconv.Itoa(category)}, "limit": {"100"}}
	var params map[string]bool
	if category == TV {
		q.Set("t", "tvsearch")
		params = caps.tv
		// Without a season, a search by id is for every episode of the show.
		if !params["season"] || ids.Season == 0 {
			return nil, false, nil
		}
		q.Set("season", strconv.Itoa(ids.Season))
		if ids.Episode > 0 && params["ep"] {
			q.Set("ep", strconv.Itoa(ids.Episode))
		}
	} else {
		q.Set("t", "movie")
		params = caps.movie
	}
	// One id is enough; Sonarr and Radarr send these first, so indexers
	// know them best.
	switch {
	case ids.TVDB > 0 && params["tvdbid"]:
		q.Set("tvdbid", strconv.Itoa(ids.TVDB))
	case strings.HasPrefix(ids.IMDB, "tt") && params["imdbid"]:
		// Torznab's imdbid is the number alone.
		q.Set("imdbid", strings.TrimPrefix(ids.IMDB, "tt"))
	case ids.TMDB > 0 && params["tmdbid"]:
		q.Set("tmdbid", strconv.Itoa(ids.TMDB))
	default:
		return nil, false, nil
	}
	body, err := get(ctx, ix, q)
	if err != nil {
		return nil, true, err
	}
	rels, err := parse(ix, body)
	return rels, true, err
}

// caps is what an indexer can be searched by: the parameters of its
// tvsearch and movie searches, as it lists them in its capabilities, with
// none for a search it doesn't have.
type caps struct {
	tv, movie map[string]bool
}

// How long an indexer's capabilities are kept before asking again.
const capsTTL = 12 * time.Hour

var capsCache = struct {
	sync.Mutex
	m map[string]cachedCaps
}{m: map[string]cachedCaps{}}

type cachedCaps struct {
	caps caps
	at   time.Time
}

func capsKey(ix config.Indexer) string { return ix.URL + "\x00" + ix.APIKey }

// capsOf returns an indexer's capabilities, asking it only now and then.
// One that doesn't list them is searched by text alone.
func capsOf(ctx context.Context, ix config.Indexer) (caps, error) {
	capsCache.Lock()
	c, ok := capsCache.m[capsKey(ix)]
	capsCache.Unlock()
	if ok && time.Since(c.at) < capsTTL {
		return c.caps, nil
	}
	body, err := get(ctx, ix, url.Values{"t": {"caps"}})
	if err != nil {
		return caps{}, err
	}
	got, _ := parseCaps(body)
	keepCaps(ix, got)
	return got, nil
}

func keepCaps(ix config.Indexer, c caps) {
	capsCache.Lock()
	capsCache.m[capsKey(ix)] = cachedCaps{c, time.Now()}
	capsCache.Unlock()
}

func parseCaps(body []byte) (caps, error) {
	type search struct {
		Available string `xml:"available,attr"`
		Params    string `xml:"supportedParams,attr"`
	}
	var doc struct {
		XMLName   xml.Name
		Searching struct {
			TV    search `xml:"tv-search"`
			Movie search `xml:"movie-search"`
		} `xml:"searching"`
	}
	if err := xml.Unmarshal(body, &doc); err != nil || doc.XMLName.Local != "caps" {
		return caps{}, errors.New("not a Torznab response, check the url (for Prowlarr it ends in /<id>/api)")
	}
	params := func(s search) map[string]bool {
		out := map[string]bool{}
		if s.Available != "yes" {
			return out
		}
		for _, p := range strings.Split(s.Params, ",") {
			if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
				out[p] = true
			}
		}
		return out
	}
	return caps{tv: params(doc.Searching.TV), movie: params(doc.Searching.Movie)}, nil
}

// Recent lists an indexer's newest movie and TV releases, as its RSS feed
// does: a search without words.
func Recent(ctx context.Context, ix config.Indexer) ([]Release, error) {
	body, err := get(ctx, ix, url.Values{
		"t":     {"search"},
		"cat":   {strconv.Itoa(Movies) + "," + strconv.Itoa(TV)},
		"limit": {"100"},
	})
	if err != nil {
		return nil, err
	}
	return parse(ix, body)
}

func parse(ix config.Indexer, body []byte) ([]Release, error) {
	var f feed
	if err := xml.Unmarshal(body, &f); err != nil {
		return nil, fmt.Errorf("%s: not a Torznab response, check the url (for Prowlarr it ends in /<id>/api)", ix.Name)
	}

	var out []Release
	for _, it := range f.Items {
		r := Release{Indexer: ix.Name, Title: cleanTitle(it.Title), Size: it.Size, Seeders: -1}
		r.Link = it.Enclosure.URL
		if r.Link == "" {
			r.Link = it.Link
		}
		if r.Size == 0 {
			r.Size = it.Enclosure.Length
		}
		for _, a := range it.Attrs {
			switch a.Name {
			case "seeders":
				if n, err := strconv.Atoi(a.Value); err == nil {
					r.Seeders = n
				}
			case "size":
				if n, err := strconv.ParseInt(a.Value, 10, 64); err == nil && r.Size == 0 {
					r.Size = n
				}
			case "magneturl":
				if a.Value != "" {
					r.Link = a.Value
				}
			}
		}
		if r.Title != "" && r.Link != "" {
			out = append(out, r)
		}
	}
	return out, nil
}

// cleanTitle decodes the HTML entities some indexers leave in a release's
// title ("Subs KINGDOM&nbsp;") and collapses its runs of white space.
func cleanTitle(title string) string {
	return strings.Join(strings.Fields(html.UnescapeString(title)), " ")
}

// Test checks that the indexer answers Torznab requests with this API key,
// and takes in what it can be searched by anew.
func Test(ctx context.Context, ix config.Indexer) error {
	body, err := get(ctx, ix, url.Values{"t": {"caps"}})
	if err != nil {
		return err
	}
	c, err := parseCaps(body)
	if err != nil {
		return fmt.Errorf("%s: %w", ix.Name, err)
	}
	keepCaps(ix, c)
	return nil
}

// get sends a Torznab request and returns the XML body, turning HTTP and
// Torznab errors into readable ones.
func get(ctx context.Context, ix config.Indexer, q url.Values) ([]byte, error) {
	u, err := url.Parse(ix.URL)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid url: %w", ix.Name, err)
	}
	query := u.Query()
	for k, v := range q {
		query[k] = v
	}
	if ix.APIKey != "" {
		query.Set("apikey", ix.APIKey)
	}
	u.RawQuery = query.Encode()

	ctx, cancel := context.WithTimeout(ctx, ix.Timeout())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s: no answer within %s", ix.Name, ix.Timeout())
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ix.Name, redact(err, ix.APIKey))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ix.Name, err)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%s: %s, check the API key", ix.Name, resp.Status)
	}
	var e struct {
		XMLName     xml.Name
		Description string `xml:"description,attr"`
	}
	if xml.Unmarshal(body, &e) == nil && e.XMLName.Local == "error" {
		return nil, fmt.Errorf("%s: %s", ix.Name, e.Description)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", ix.Name, resp.Status)
	}
	return body, nil
}

// redact keeps the API key out of error messages, which include the URL.
func redact(err error, key string) error {
	if uerr, ok := err.(*url.Error); ok && key != "" {
		if u, perr := url.Parse(uerr.URL); perr == nil {
			q := u.Query()
			q.Set("apikey", "REDACTED")
			u.RawQuery = q.Encode()
			uerr.URL = u.String()
		}
	}
	return err
}

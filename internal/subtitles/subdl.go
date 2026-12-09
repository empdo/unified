package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"unified/internal/importer"
)

// Subdl is subdl.com's API. It needs a free API key.
type Subdl struct {
	Key string
	// Where the API and its downloads are; tests point them elsewhere.
	Base, Downloads string
	HTTP            *http.Client
}

func NewSubdl(key string) *Subdl {
	return &Subdl{Key: key, Base: SubdlBase, Downloads: SubdlDownloads, HTTP: Client}
}

func (s *Subdl) Name() string { return "Subdl" }

func (s *Subdl) Search(ctx context.Context, q Query) ([]Result, error) {
	if s.Key == "" {
		return nil, ErrNotConfigured
	}
	params := url.Values{"subs_per_page": {"30"}, "releases": {"1"}}
	var langs []string
	for _, l := range q.Languages {
		langs = append(langs, strings.ToUpper(l))
	}
	params.Set("languages", strings.Join(langs, ","))
	switch {
	case q.IMDBID != "":
		params.Set("imdb_id", q.IMDBID)
	case q.TMDBID != 0:
		params.Set("tmdb_id", strconv.Itoa(q.TMDBID))
	default:
		params.Set("film_name", q.Title)
		if q.Year > 0 {
			params.Set("year", strconv.Itoa(q.Year))
		}
	}
	if q.Episode {
		params.Set("type", "tv")
		params.Set("season_number", strconv.Itoa(q.Season))
		params.Set("episode_number", strconv.Itoa(q.Number))
	} else {
		params.Set("type", "movie")
	}
	params.Set("api_key", s.Key)
	req, err := http.NewRequestWithContext(ctx, "GET", s.Base+"/api/v1/subtitles?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.HTTP.Do(req)
	if err != nil {
		// The key is in the URL, which the error repeats.
		return nil, errors.New("Subdl: could not reach the API")
	}
	defer resp.Body.Close()
	var body struct {
		Status    bool   `json:"status"`
		Error     string `json:"error"`
		Subtitles []struct {
			ReleaseName string   `json:"release_name"`
			Name        string   `json:"name"`
			Lang        string   `json:"lang"`
			Language    string   `json:"language"`
			URL         string   `json:"url"`
			Season      *int     `json:"season"`
			Episode     *int     `json:"episode"`
			HI          bool     `json:"hi"`
			FullSeason  bool     `json:"full_season"`
			Releases    []string `json:"releases"`
		} `json:"subtitles"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, fmt.Errorf("Subdl: %s", resp.Status)
	}
	if !body.Status {
		// Finding nothing is an error to Subdl.
		if strings.Contains(strings.ToLower(body.Error), "can't find") || strings.Contains(strings.ToLower(body.Error), "not found") {
			return nil, nil
		}
		return nil, fmt.Errorf("Subdl: %s", cmp(body.Error, resp.Status))
	}
	var out []Result
	for _, sub := range body.Subtitles {
		lang := importer.LanguageCode(sub.Language)
		if lang == "" {
			lang = importer.LanguageCode(sub.Lang)
		}
		if lang == "" || !strings.HasPrefix(sub.URL, "/") {
			continue
		}
		r := Result{
			Provider: s.Name(), ID: sub.URL, Language: lang, Release: cmp(sub.ReleaseName, sub.Name), HI: sub.HI,
		}
		if q.Episode {
			// A season pack holds the episode; it is picked out of the archive.
			r.Season = q.Season
			if sub.Season != nil && *sub.Season > 0 {
				r.Season = *sub.Season
			}
			if !sub.FullSeason && sub.Episode != nil && *sub.Episode > 0 {
				r.Episode = *sub.Episode
			}
			// The archive needs to know which episode to pick.
			r.ID += "#" + strconv.Itoa(q.Season) + "x" + strconv.Itoa(q.Number)
		}
		out = append(out, r)
	}
	return out, nil
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Subdl) Download(ctx context.Context, r Result) (string, []byte, error) {
	path, ep, _ := strings.Cut(r.ID, "#")
	// Only a path on Subdl's download server, never another address.
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "?@\\") {
		return "", nil, fmt.Errorf("Subdl: invalid subtitle id %q", r.ID)
	}
	var season, episode int
	if ep != "" {
		a, b, _ := strings.Cut(ep, "x")
		season, episode = atoi(a), atoi(b)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", s.Downloads+path, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("Subdl: %s downloading the subtitle", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if err != nil {
		return "", nil, err
	}
	return fromZip(data, season, episode)
}

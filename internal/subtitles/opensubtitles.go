package subtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OpenSubtitles is the OpenSubtitles.com REST API. It needs an API key
// (a "consumer" made at opensubtitles.com) and an account to download.
type OpenSubtitles struct {
	Key, Username, Password string
	// Where the API is; tests point it elsewhere.
	Base string
	HTTP *http.Client

	mu      sync.Mutex
	token   string
	host    string // from the login: VIP accounts get their own server
	tokenAt time.Time
}

const userAgent = "unified v1.0"

// Where the sites are, and the client that reaches them; tests change these.
var (
	OpenSubtitlesBase = "https://api.opensubtitles.com"
	SubdlBase         = "https://api.subdl.com"
	SubdlDownloads    = "https://dl.subdl.com"
	Client            = &http.Client{Timeout: 30 * time.Second}
)

func NewOpenSubtitles(key, username, password string) *OpenSubtitles {
	return &OpenSubtitles{Key: key, Username: username, Password: password, Base: OpenSubtitlesBase, HTTP: Client}
}

func (o *OpenSubtitles) Name() string { return "OpenSubtitles" }

// apiURL is where to send a request: the server the login named, if any.
func (o *OpenSubtitles) apiURL(path string) string {
	o.mu.Lock()
	host := o.host
	o.mu.Unlock()
	if host != "" && o.Base == "https://api.opensubtitles.com" {
		return "https://" + host + "/api/v1/" + path
	}
	return o.Base + "/api/v1/" + path
}

type osError struct {
	status int
	body   []byte
}

func (e *osError) Error() string {
	var b struct {
		Message string   `json:"message"`
		Errors  []string `json:"errors"`
	}
	json.Unmarshal(e.body, &b)
	msg := b.Message
	if msg == "" && len(b.Errors) > 0 {
		msg = strings.Join(b.Errors, "; ")
	}
	if msg == "" {
		msg = http.StatusText(e.status)
	}
	return fmt.Sprintf("OpenSubtitles: %d %s", e.status, msg)
}

func (o *OpenSubtitles) do(ctx context.Context, method, path string, query url.Values, body any, auth bool, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	u := o.apiURL(path)
	if len(query) > 0 {
		u += "?" + sortedQuery(query)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Api-Key", o.Key)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		o.mu.Lock()
		req.Header.Set("Authorization", "Bearer "+o.token)
		o.mu.Unlock()
	}
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return &osError{resp.StatusCode, data}
	}
	return json.Unmarshal(data, out)
}

// sortedQuery writes parameters sorted and in lower case, as the API wants;
// otherwise it answers with a redirect.
func sortedQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		for _, v := range q[k] {
			if b.Len() > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(strings.ToLower(k)) + "=" + url.QueryEscape(strings.ToLower(v)))
		}
	}
	return b.String()
}

// login gets a token for downloads, kept for a day.
func (o *OpenSubtitles) login(ctx context.Context, force bool) error {
	o.mu.Lock()
	fresh := o.token != "" && time.Since(o.tokenAt) < 23*time.Hour
	o.mu.Unlock()
	if fresh && !force {
		return nil
	}
	if o.Username == "" || o.Password == "" {
		return fmt.Errorf("OpenSubtitles: an account is needed to download; set the user name and password")
	}
	var r struct {
		Token   string `json:"token"`
		BaseURL string `json:"base_url"`
	}
	o.mu.Lock()
	o.host = ""
	o.mu.Unlock()
	if err := o.do(ctx, "POST", "login", nil, map[string]string{"username": o.Username, "password": o.Password}, false, &r); err != nil {
		return err
	}
	if r.Token == "" {
		return errors.New("OpenSubtitles: the login gave no token")
	}
	o.mu.Lock()
	o.token, o.tokenAt = r.Token, time.Now()
	// A host name, such as "vip-api.opensubtitles.com".
	if h := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(r.BaseURL, "https://"), "http://"), "/"); h != "" && !strings.ContainsAny(h, "/?#@") {
		o.host = h
	}
	o.mu.Unlock()
	return nil
}

// osLanguage is a language as the API writes it.
func osLanguage(lang string) string {
	switch lang {
	case "pt":
		return "pt-pt"
	case "zh":
		return "zh-cn"
	}
	return lang
}

func fromOSLanguage(lang string) string {
	lang, _, _ = strings.Cut(strings.ToLower(lang), "-")
	return lang
}

// imdbNumber is an IMDb id as the API takes it: the number without "tt"
// and leading zeros.
func imdbNumber(id string) string {
	n, err := strconv.Atoi(strings.TrimLeft(strings.TrimPrefix(strings.ToLower(id), "tt"), "0"))
	if err != nil || n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func (o *OpenSubtitles) Search(ctx context.Context, q Query) ([]Result, error) {
	if o.Key == "" {
		return nil, ErrNotConfigured
	}
	params := url.Values{"ai_translated": {"exclude"}, "machine_translated": {"exclude"}}
	var langs []string
	for _, l := range q.Languages {
		langs = append(langs, osLanguage(l))
	}
	sort.Strings(langs)
	params.Set("languages", strings.Join(langs, ","))
	if q.Hash != "" {
		params.Set("moviehash", q.Hash)
	}
	imdb := imdbNumber(q.IMDBID)
	switch {
	case q.Episode && imdb != "":
		params.Set("parent_imdb_id", imdb)
	case q.Episode && q.TMDBID != 0:
		params.Set("parent_tmdb_id", strconv.Itoa(q.TMDBID))
	case imdb != "":
		params.Set("imdb_id", imdb)
	case q.TMDBID != 0:
		params.Set("tmdb_id", strconv.Itoa(q.TMDBID))
	default:
		params.Set("query", q.Title)
		if q.Year > 0 {
			params.Set("year", strconv.Itoa(q.Year))
		}
	}
	if q.Episode {
		params.Set("season_number", strconv.Itoa(q.Season))
		params.Set("episode_number", strconv.Itoa(q.Number))
	}
	var body struct {
		Data []struct {
			ID         string `json:"id"`
			Attributes struct {
				Language         string `json:"language"`
				DownloadCount    int    `json:"download_count"`
				HearingImpaired  bool   `json:"hearing_impaired"`
				ForeignPartsOnly bool   `json:"foreign_parts_only"`
				Release          string `json:"release"`
				MoviehashMatch   bool   `json:"moviehash_match"`
				AITranslated     bool   `json:"ai_translated"`
				MachineTrans     bool   `json:"machine_translated"`
				Files            []struct {
					FileID   int    `json:"file_id"`
					FileName string `json:"file_name"`
				} `json:"files"`
				FeatureDetails struct {
					Season  int `json:"season_number"`
					Episode int `json:"episode_number"`
				} `json:"feature_details"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := o.do(ctx, "GET", "subtitles", params, nil, false, &body); err != nil {
		return nil, err
	}
	var out []Result
	for _, d := range body.Data {
		a := d.Attributes
		if len(a.Files) == 0 || a.AITranslated || a.MachineTrans {
			continue
		}
		out = append(out, Result{
			Provider: o.Name(), ID: strconv.Itoa(a.Files[0].FileID), Language: fromOSLanguage(a.Language),
			Release: a.Release, HI: a.HearingImpaired, Forced: a.ForeignPartsOnly && !a.HearingImpaired,
			HashMatch: a.MoviehashMatch, Downloads: a.DownloadCount,
			Season: a.FeatureDetails.Season, Episode: a.FeatureDetails.Episode,
		})
	}
	return out, nil
}

func (o *OpenSubtitles) Download(ctx context.Context, r Result) (string, []byte, error) {
	if o.Key == "" {
		return "", nil, ErrNotConfigured
	}
	fileID, err := strconv.Atoi(r.ID)
	if err != nil {
		return "", nil, fmt.Errorf("OpenSubtitles: invalid file id %q", r.ID)
	}
	var link struct {
		Link     string `json:"link"`
		FileName string `json:"file_name"`
	}
	for attempt := 0; ; attempt++ {
		if err := o.login(ctx, attempt > 0); err != nil {
			return "", nil, err
		}
		err = o.do(ctx, "POST", "download", nil, map[string]any{"file_id": fileID, "sub_format": "srt"}, true, &link)
		var oe *osError
		if errors.As(err, &oe) && oe.status == http.StatusUnauthorized && attempt == 0 {
			continue // the token ran out; log in again
		}
		if errors.As(err, &oe) && oe.status == http.StatusNotAcceptable {
			return "", nil, &QuotaError{Provider: o.Name(), Until: quotaReset(oe.body)}
		}
		if err != nil {
			return "", nil, err
		}
		break
	}
	if !strings.HasPrefix(link.Link, "https://") {
		return "", nil, errors.New("OpenSubtitles: no download link")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", link.Link, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("OpenSubtitles: %s downloading the file", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	name := link.FileName
	if name == "" || !strings.Contains(name, ".") {
		name = "subtitle.srt"
	}
	return name, data, err
}

// quotaReset is when the download quota renews, from the API's answer;
// without it, in twelve hours.
func quotaReset(body []byte) time.Time {
	var b struct {
		ResetUTC string `json:"reset_time_utc"`
	}
	json.Unmarshal(body, &b)
	if t, err := time.Parse(time.RFC3339, b.ResetUTC); err == nil && t.After(time.Now()) {
		return t
	}
	return time.Now().Add(12 * time.Hour)
}

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"unified/internal/redact"
	"unified/internal/store"
	"unified/internal/tmdb"
)

// How long an after-import command, and a call to the URL, may take before
// it is given up on.
var (
	hookCommandTimeout = 10 * time.Minute
	hookURLTimeout     = 30 * time.Second
)

// importEvent is what is told to the after-import hooks about one file: the
// command gets it in UNIFIED_* environment variables, the URL as JSON.
type importEvent struct {
	// "import", or "upgrade" when the item had a file this one replaces.
	Event            string `json:"event"`
	Path             string `json:"path"`
	PreviousPath     string `json:"previousPath"`
	MediaType        string `json:"mediaType"`
	Title            string `json:"title"`
	Year             int    `json:"year"`
	TMDBID           int    `json:"tmdbId"`
	Season           int    `json:"season"`
	Episode          int    `json:"episode"`
	TVDBSeason       int    `json:"tvdbSeason"`
	TVDBEpisode      int    `json:"tvdbEpisode"`
	EpisodeTitle     string `json:"episodeTitle"`
	Release          string `json:"release"`
	OriginalLanguage string `json:"originalLanguage"`
	Profile          string `json:"profile"`
}

// newImportEvent describes the file dest imported for item it of media m
// from the release named release. The item is as it was before the import,
// so its path is the file this one replaces.
func newImportEvent(release string, m store.Media, it store.Item, dest, language string) importEvent {
	e := importEvent{
		Event: "import", Path: dest, MediaType: m.Kind, Title: m.Title, Year: m.Year, TMDBID: m.TMDBID,
		Release: release, OriginalLanguage: language, Profile: m.Profile,
	}
	if it.Path != "" {
		e.Event, e.PreviousPath = "upgrade", it.Path
	}
	if m.IsShow() {
		e.Season, e.Episode = it.Season, it.Episode
		e.TVDBSeason, e.TVDBEpisode = it.TVDB()
		e.EpisodeTitle = it.Title
	}
	return e
}

// env returns the event as UNIFIED_* environment variables.
func (e importEvent) env() []string {
	n := strconv.Itoa
	return []string{
		"UNIFIED_EVENT=" + e.Event,
		"UNIFIED_PATH=" + e.Path,
		"UNIFIED_PREVIOUS_PATH=" + e.PreviousPath,
		"UNIFIED_MEDIA_TYPE=" + e.MediaType,
		"UNIFIED_TITLE=" + e.Title,
		"UNIFIED_YEAR=" + n(e.Year),
		"UNIFIED_TMDB_ID=" + n(e.TMDBID),
		"UNIFIED_SEASON=" + n(e.Season),
		"UNIFIED_EPISODE=" + n(e.Episode),
		"UNIFIED_TVDB_SEASON=" + n(e.TVDBSeason),
		"UNIFIED_TVDB_EPISODE=" + n(e.TVDBEpisode),
		"UNIFIED_EPISODE_TITLE=" + e.EpisodeTitle,
		"UNIFIED_RELEASE=" + e.Release,
		"UNIFIED_ORIGINAL_LANGUAGE=" + e.OriginalLanguage,
		"UNIFIED_PROFILE=" + e.Profile,
	}
}

// runImportHooks tells the after-import command and URL, when set, about a
// file just imported. It returns at once: the hooks, and the look-up of the
// title's original language, run in the background so the loop never waits
// for them.
func (r *Runner) runImportHooks(release string, m store.Media, it store.Item, dest string) {
	cfg := r.cfg()
	command, url := cfg.OnImportCommand, cfg.OnImportURL
	if command == "" && url == "" {
		return
	}
	key := cfg.TMDBKey
	go func() {
		e := newImportEvent(release, m, it, dest, r.originalLanguage(m, key))
		if command != "" {
			r.runHookCommand(command, e)
		}
		if url != "" {
			r.callHookURL(url, e)
		}
	}()
}

// originalLanguage returns the language a movie or show was made in, as
// TMDB's code such as "ja", or "" when it can't be found. It is kept in
// memory per media, so a season of episodes asks TMDB once.
func (r *Runner) originalLanguage(m store.Media, key string) string {
	r.langMu.Lock()
	lang, ok := r.langs[m.ID]
	r.langMu.Unlock()
	if ok || key == "" {
		return lang
	}
	t, err := tmdb.New(key).Title(m.Kind, m.TMDBID)
	if err != nil {
		r.Warnf("could not look up the original language of %s: %v", m.Title, err)
		return ""
	}
	r.langMu.Lock()
	if r.langs == nil {
		r.langs = map[int64]string{}
	}
	r.langs[m.ID] = t.Language
	r.langMu.Unlock()
	return t.Language
}

// runHookCommand runs the after-import command with the event in its
// environment, and logs it when it fails.
func (r *Runner) runHookCommand(command string, e importEvent) {
	ctx, cancel := context.WithTimeout(r.ctx, hookCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Env = append(os.Environ(), e.env()...)
	// A command that leaves children holding its output open must not hang us.
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err == nil {
		return
	}
	if ctx.Err() != nil && r.ctx.Err() == nil {
		err = fmt.Errorf("gave up after %s", hookCommandTimeout)
	}
	r.Warnf("the after-import command failed for %s: %v%s", e.Path, err, lastLines(out.String(), 5))
}

// callHookURL POSTs the event as JSON to url, and logs it when that fails.
func (r *Runner) callHookURL(url string, e importEvent) {
	ctx, cancel := context.WithTimeout(r.ctx, hookURLTimeout)
	defer cancel()
	body, _ := json.Marshal(e)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		r.Warnf("the after-import URL is not usable: %v", redact.Whole(err))
		return
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		// A webhook's address is its secret, so the error names its host alone.
		r.Warnf("could not tell the after-import URL about %s: %v", e.Path, redact.Whole(err))
		return
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		r.Warnf("the after-import URL answered %s for %s", res.Status, e.Path)
	}
}

// lastLines returns the last n lines of a command's output, each indented
// on a line of its own to follow a log message, or "" when it printed none.
func lastLines(out string, n int) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return "\n    " + strings.Join(lines, "\n    ")
}

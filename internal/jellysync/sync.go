// Package jellysync tells Jellyfin about files unified adds, changes and
// deletes (imports, subtitles, deletions), as Radarr and Sonarr do, so they
// show up at once instead of at Jellyfin's next scan.
//
// Jellyfin must be given paths as it sees them, which inside its container
// often differ from unified's. Unified asks Jellyfin for its movie and TV
// library folders and matches them to its own movies_dir and tv_dir; when it
// can't tell where a change is, Jellyfin scans all its libraries instead.
package jellysync

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"unified/internal/config"
	"unified/internal/jellyfin"
)

// How long Jellyfin's library folders are trusted before being asked again.
const mapLife = 10 * time.Minute

// pathMap turns one of unified's folders into the same folder in Jellyfin.
type pathMap struct{ from, to string }

// Sync reports changed files to Jellyfin, in the background.
type Sync struct {
	cfg   func() *config.Config
	warnf func(format string, args ...any)

	mu      sync.Mutex
	maps    []pathMap
	mapsFor string // the settings the maps were made for
	mapsAt  time.Time
	// The last error logged, to not repeat it for every file.
	lastErr   string
	lastErrAt time.Time
}

func New(cfg func() *config.Config, warnf func(string, ...any)) *Sync {
	return &Sync{cfg: cfg, warnf: warnf}
}

// Changed tells Jellyfin, in the background, that files changed: added,
// replaced or deleted. It does nothing without an API key.
func (j *Sync) Changed(paths []string) {
	if j == nil {
		return
	}
	c := j.cfg()
	if c.JellyfinURL == "" || c.JellyfinAPIKey == "" || len(paths) == 0 {
		return
	}
	go func() {
		if err := j.send(c, paths); err != nil {
			j.logError(err)
		}
	}()
}

func (j *Sync) logError(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	msg := err.Error()
	if msg == j.lastErr && time.Since(j.lastErrAt) < time.Hour {
		return
	}
	j.lastErr, j.lastErrAt = msg, time.Now()
	j.warnf("jellyfin: could not report changed files: %s", msg)
}

func (j *Sync) send(c *config.Config, paths []string) error {
	client := jellyfin.New(c.JellyfinURL)
	maps, err := j.mappings(c, client)
	if err != nil {
		return err
	}
	// The folders that changed, as Jellyfin sees them: a movie's folder, or
	// a show's season folder.
	var folders []string
	for _, p := range paths {
		to, ok := translate(maps, filepath.Dir(p))
		if !ok {
			// Somewhere unified can't place in Jellyfin: scan it all.
			return client.RefreshLibrary(c.JellyfinAPIKey)
		}
		if !slices.Contains(folders, to) {
			folders = append(folders, to)
		}
	}
	return client.MediaUpdated(c.JellyfinAPIKey, folders)
}

// mappings matches unified's movie and TV folders to Jellyfin's, asking
// Jellyfin now and then.
func (j *Sync) mappings(c *config.Config, client *jellyfin.Client) ([]pathMap, error) {
	key := strings.Join([]string{c.JellyfinURL, c.JellyfinAPIKey, c.MoviesDir, c.TVDir}, "\x00")
	j.mu.Lock()
	if j.mapsFor == key && time.Since(j.mapsAt) < mapLife {
		defer j.mu.Unlock()
		return j.maps, nil
	}
	j.mu.Unlock()
	libs, err := client.Libraries(c.JellyfinAPIKey)
	if errors.Is(err, jellyfin.ErrDenied) {
		return nil, errors.New("Jellyfin did not accept the API key")
	}
	if err != nil {
		return nil, err
	}
	maps := matchLibraries(c, libs)
	j.mu.Lock()
	j.maps, j.mapsFor, j.mapsAt = maps, key, time.Now()
	j.mu.Unlock()
	return maps, nil
}

// matchLibraries finds the Jellyfin folders that hold unified's movies and
// shows.
func matchLibraries(c *config.Config, libs []jellyfin.Library) []pathMap {
	var maps []pathMap
	for _, d := range []struct{ dir, kind string }{{c.MoviesDir, "movies"}, {c.TVDir, "tvshows"}} {
		if d.dir == "" {
			continue
		}
		if to := matchFolder(d.dir, d.kind, libs); to != "" {
			maps = append(maps, pathMap{from: filepath.Clean(d.dir), to: to})
		}
	}
	return maps
}

// matchFolder picks the Jellyfin folder that is unified's dir: the same
// path, else the only folder of libraries of that kind, else the only one
// of them with the same name ("movies"). "" when it can't tell.
func matchFolder(dir, kind string, libs []jellyfin.Library) string {
	var typed, untyped []string
	for _, l := range libs {
		switch strings.ToLower(l.CollectionType) {
		case kind:
			typed = append(typed, l.Locations...)
		case "", "mixed":
			untyped = append(untyped, l.Locations...)
		}
	}
	clean := func(p string) string { return strings.TrimRight(p, `/\`) }
	for _, loc := range append(typed, untyped...) {
		if clean(loc) == clean(dir) {
			return clean(loc)
		}
	}
	candidates := typed
	if len(candidates) == 0 {
		candidates = untyped
	}
	if len(candidates) == 1 {
		return clean(candidates[0])
	}
	var named []string
	for _, loc := range candidates {
		if strings.EqualFold(lastElem(loc), filepath.Base(dir)) {
			named = append(named, loc)
		}
	}
	if len(named) == 1 {
		return clean(named[0])
	}
	return ""
}

// lastElem is the last part of a Jellyfin path, which may be a Windows one.
func lastElem(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// translate turns one of unified's paths into Jellyfin's.
func translate(maps []pathMap, p string) (string, bool) {
	p = filepath.Clean(p)
	for _, m := range maps {
		if p == m.from {
			return m.to, true
		}
		if rest, ok := strings.CutPrefix(p, m.from+string(filepath.Separator)); ok {
			sep := "/"
			if strings.Contains(m.to, `\`) && !strings.Contains(m.to, "/") {
				sep = `\`
				rest = strings.ReplaceAll(rest, "/", `\`)
			}
			return m.to + sep + rest, true
		}
	}
	return "", false
}

// CheckResult is what the settings page shows about a Jellyfin server and
// API key: whether they work, and where Jellyfin has unified's folders.
type CheckResult struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Server  string `json:"server,omitempty"`
	Version string `json:"version,omitempty"`
	// Jellyfin's folders for unified's movies and shows; "" when unknown.
	Movies string `json:"movies"`
	TV     string `json:"tv"`
}

// Check asks the Jellyfin server at url, with apiKey, what the settings page
// shows.
func Check(c *config.Config, url, apiKey string) CheckResult {
	client := jellyfin.New(url)
	name, version, err := client.ServerInfo(apiKey)
	if errors.Is(err, jellyfin.ErrDenied) {
		return CheckResult{Error: "Jellyfin did not accept the API key"}
	}
	if err != nil {
		return CheckResult{Error: "could not reach Jellyfin at " + url + ": " + err.Error()}
	}
	out := CheckResult{OK: true, Server: name, Version: version}
	libs, err := client.Libraries(apiKey)
	if err != nil {
		return CheckResult{Error: "could not list Jellyfin's libraries: " + err.Error()}
	}
	for _, m := range matchLibraries(c, libs) {
		switch m.from {
		case filepath.Clean(c.MoviesDir):
			out.Movies = m.to
		case filepath.Clean(c.TVDir):
			out.TV = m.to
		}
	}
	return out
}

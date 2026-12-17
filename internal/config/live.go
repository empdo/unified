package config

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BurntSushi/toml"
)

// The Settings, kept in the database as one TOML document. TOML, not JSON,
// because the settings had their names in TOML already: the document reads
// like the config file did, an earlier version's file moves over as it is,
// and a setting added later gets its default when an older document lacks
// it, by the same rule as for a file (settingsDefaults).

// DB is where the settings are kept: unified's database (store.Store).
type DB interface {
	// Settings returns the settings document and its version; "" and 0
	// while none was saved.
	Settings() (doc string, version int64, err error)
	// SaveSettings saves doc as the version after prev, if the one saved
	// is still prev (0: none yet), and reports whether it did.
	SaveSettings(doc string, prev int64) (bool, error)
	// Created reports whether the database is new, as on a new install.
	Created() bool
}

// Live is the config of a running unified: the config file's settings, as
// read at start, and those in the database, which can change while it runs.
// Readers see each version whole.
type Live struct {
	path    string
	startup Startup
	db      DB

	mu       sync.Mutex // serializes Update and Reload
	settings *Settings  // as in the database
	version  int64      // of the settings document read
	cur      atomic.Pointer[Config]
}

// Load reads the config file at path, then opens the settings in db, as
// Open does.
func Load(path string, db DB) (*Live, error) {
	f, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Open(f, db)
}

// Open adds the settings in the database to those of the config file.
//
// The first time, on a database without settings, they come from the file,
// where an earlier version kept them, as that version read them; on a new
// install, whose file has none, they are those of freshSettings. Settings
// still in the file are ignored from then on, which is logged at each start
// until they are deleted from it. The file itself is never changed.
func Open(f *File, db DB) (*Live, error) {
	doc, version, err := db.Settings()
	if err != nil {
		return nil, fmt.Errorf("reading the settings from the database: %w", err)
	}
	moved := false
	if version == 0 {
		text := f.text
		if len(f.Leftover) == 0 && db.Created() {
			text = freshSettings
		}
		s, err := decodeSettings(text)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		doc, err := encodeSettings(s)
		if err != nil {
			return nil, err
		}
		// Of two processes starting at once, one moves them, and the other
		// reads what it moved.
		if moved, err = db.SaveSettings(doc, 0); err != nil {
			return nil, fmt.Errorf("saving the settings in the database: %w", err)
		}
	}
	if doc, version, err = db.Settings(); err != nil {
		return nil, fmt.Errorf("reading the settings from the database: %w", err)
	}
	s, err := decodeSettings(doc)
	if err != nil {
		return nil, fmt.Errorf("the settings in the database: %w", err)
	}
	l := &Live{path: f.Path, startup: f.Startup, db: db, settings: s, version: version}
	l.publish()
	if keys := strings.Join(f.Leftover, ", "); moved && keys != "" {
		slog.Warn(fmt.Sprintf("the settings in %s that the web UI changes moved into unified's database, which keeps them from now on: %s. "+
			"The file's values are ignored from now on; delete them from the file.", f.Path, keys))
	} else if keys != "" {
		slog.Warn(fmt.Sprintf("%s still holds settings that unified's database keeps, and Settings in the web UI changes: %s. "+
			"These are ignored; delete them from the file.", f.Path, keys))
	}
	return l, nil
}

func (l *Live) publish() {
	c := &Config{Startup: l.startup, Settings: *l.settings.clone()}
	// An indexer from Prowlarr searches with the connection's key, so that
	// changing the key is one change. It is resolved here, not copied into
	// each indexer's settings, so that the searching code reads the key
	// where it always did and a changed key applies at once, without
	// waiting for a sync.
	for i := range c.Indexers {
		if c.Indexers[i].ProwlarrID != 0 {
			c.Indexers[i].APIKey = c.ProwlarrAPIKey
		}
	}
	l.cur.Store(c)
}

// Get returns the current config, including environment overrides. Callers
// must not modify it.
func (l *Live) Get() *Config { return l.cur.Load() }

// Path is the config file's.
func (l *Live) Path() string { return l.path }

// Update applies change to a copy of the settings, then saves them in the
// database and publishes them. Nothing changes if change or saving fails.
// When another process saved the settings meanwhile, change is applied
// again to what it saved, so neither change is lost; change must therefore
// only change the settings it is given.
func (l *Live) Update(change func(*Settings) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for range 10 {
		next := l.settings.clone()
		if err := change(next); err != nil {
			return err
		}
		if err := next.normalize(); err != nil {
			return err
		}
		doc, err := encodeSettings(next)
		if err != nil {
			return err
		}
		// What is published is what a later start reads.
		saved, err := decodeSettings(doc)
		if err != nil {
			return err
		}
		ok, err := l.db.SaveSettings(doc, l.version)
		if err != nil {
			return fmt.Errorf("saving the settings: %w", err)
		}
		if ok {
			l.settings, l.version = saved, l.version+1
			l.publish()
			return nil
		}
		if err := l.reload(); err != nil {
			return err
		}
	}
	return fmt.Errorf("saving the settings: they keep changing in the database")
}

// Reload takes the settings another process saved in the database, such as
// `unified password` turning OIDC off, if there are new ones.
func (l *Live) Reload() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reload()
}

func (l *Live) reload() error {
	doc, version, err := l.db.Settings()
	if err != nil {
		return fmt.Errorf("reading the settings from the database: %w", err)
	}
	if version == l.version {
		return nil
	}
	s, err := decodeSettings(doc)
	if err != nil {
		return fmt.Errorf("the settings in the database: %w", err)
	}
	l.settings, l.version = s, version
	l.publish()
	return nil
}

// Watch reloads the settings every so often until ctx ends, so that a
// change saved by another process applies at once.
func (l *Live) Watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		err := l.Reload()
		if err != nil && !failing {
			slog.Warn(err.Error())
		}
		failing = err != nil
	}
}

// decodeSettings reads a settings document, gives what it leaves out its
// default, and checks it.
func decodeSettings(doc string) (*Settings, error) {
	var s Settings
	md, err := toml.Decode(doc, &s)
	if err != nil {
		return nil, err
	}
	for key, set := range settingsDefaults {
		if !md.IsDefined(strings.Split(key, ".")...) {
			set(&s)
		}
	}
	if err := s.normalize(); err != nil {
		return nil, err
	}
	return &s, nil
}

// encodeSettings writes the settings as a document.
func encodeSettings(s *Settings) (string, error) {
	s = s.clone()
	// The encoder leaves out an empty list that is nil, which would then
	// read back as its default.
	if s.Subtitles.Languages == nil {
		s.Subtitles.Languages = []string{}
	}
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(s); err != nil {
		return "", err
	}
	return b.String(), nil
}

func (c *Settings) normalize() error {
	if c.SeedRatio < 0 {
		return fmt.Errorf("seed_ratio cannot be negative")
	}
	if c.SeedDays < 0 {
		return fmt.Errorf("seed_days cannot be negative")
	}
	if c.MinSeedHours < 0 {
		return fmt.Errorf("min_seed_hours cannot be negative")
	}
	for _, ix := range c.Indexers {
		if ix.SeedRatio != nil && *ix.SeedRatio < 0 {
			return fmt.Errorf("indexer %q: seed_ratio cannot be negative", ix.Name)
		}
		if ix.MinSeedHours != nil && *ix.MinSeedHours < 0 {
			return fmt.Errorf("indexer %q: min_seed_hours cannot be negative", ix.Name)
		}
	}
	if c.MinFreeGB < 0 {
		return fmt.Errorf("min_free_gb cannot be negative")
	}
	if c.MaxDownloadGB < 0 {
		return fmt.Errorf("max_download_gb cannot be negative")
	}
	for name, p := range map[string]string{
		"show_folder": c.Naming.ShowFolder, "season_folder": c.Naming.SeasonFolder, "episode_file": c.Naming.EpisodeFile,
		"movie_folder": c.Naming.MovieFolder, "movie_file": c.Naming.MovieFile,
	} {
		if strings.ContainsAny(p, `/\`) || strings.Contains(p, "..") {
			return fmt.Errorf("naming.%s is a name, without / or ..", name)
		}
	}
	c.ProwlarrURL = strings.TrimRight(strings.TrimSpace(c.ProwlarrURL), "/")
	c.ProwlarrAPIKey = strings.TrimSpace(c.ProwlarrAPIKey)
	if c.ProwlarrURL != "" && !strings.HasPrefix(c.ProwlarrURL, "http://") && !strings.HasPrefix(c.ProwlarrURL, "https://") {
		return fmt.Errorf("prowlarr_url must start with http:// or https://")
	}
	c.StrmURL = strings.TrimRight(strings.TrimSpace(c.StrmURL), "/")
	if c.StrmURL != "" && !strings.HasPrefix(c.StrmURL, "http://") && !strings.HasPrefix(c.StrmURL, "https://") {
		return fmt.Errorf("strm_url must start with http:// or https://")
	}
	switch c.EpisodeNumbering {
	case "":
		c.EpisodeNumbering = "tmdb"
	case "tmdb", "tvdb":
	default:
		return fmt.Errorf("episode_numbering must be \"tmdb\" or \"tvdb\"")
	}
	for name, v := range map[string]int{
		"max_download_kbps": c.MaxDownloadKBps, "max_upload_kbps": c.MaxUploadKBps,
		"alt_download_kbps": c.AltDownloadKBps, "alt_upload_kbps": c.AltUploadKBps,
		"max_active_downloads": c.MaxActiveDownloads, "max_active_seeds": c.MaxActiveSeeds,
		"max_connections": c.MaxConnections,
	} {
		if v < 0 {
			return fmt.Errorf("%s cannot be negative", name)
		}
	}
	if _, _, err := ParseWindow(c.AltSchedule); err != nil {
		return fmt.Errorf("alt_schedule: %w", err)
	}
	for i, o := range c.SeerrOrigins {
		canon, err := Origin(o)
		if err != nil {
			return fmt.Errorf("seerr_origins: %w", err)
		}
		c.SeerrOrigins[i] = canon
	}
	// Matched regardless of case, so one name listed twice would match by chance.
	names := map[string]bool{}
	for from, to := range c.OIDC.JellyfinNames {
		key := strings.ToLower(strings.TrimSpace(from))
		switch {
		case key == "" || strings.TrimSpace(to) == "":
			return fmt.Errorf("[oidc.jellyfin_names]: every line needs a user name and a Jellyfin account")
		case names[key]:
			return fmt.Errorf("[oidc.jellyfin_names]: %q is listed twice", from)
		}
		names[key] = true
	}
	if len(c.Quality.Resolutions) == 0 {
		c.Quality.Resolutions = []string{"1080p", "720p"}
	}
	if len(c.Profiles) == 0 {
		c.Profiles = DefaultProfiles(c.Quality)
	}
	seen := map[string]bool{}
	for i := range c.Profiles {
		p := &c.Profiles[i]
		p.Name = strings.TrimSpace(p.Name)
		if p.ID == "" {
			p.ID = slug(p.Name)
		}
		switch {
		case p.Name == "" || p.ID == "":
			return fmt.Errorf("every quality profile needs a name")
		case seen[p.ID]:
			return fmt.Errorf("two quality profiles are called %q", p.Name)
		case len(p.Resolutions) == 0:
			return fmt.Errorf("quality profile %q accepts no resolution", p.Name)
		case p.MaxMovieGB < 0 || p.MaxEpisodeGB < 0 || p.MaxMovieMBPerMinute < 0 || p.MaxEpisodeMBPerMinute < 0:
			return fmt.Errorf("quality profile %q: sizes cannot be negative", p.Name)
		case p.UpgradeUntil != "" && !slices.ContainsFunc(p.Resolutions, func(r string) bool { return strings.EqualFold(r, p.UpgradeUntil) }):
			return fmt.Errorf("quality profile %q upgrades until %s, which it does not accept", p.Name, p.UpgradeUntil)
		}
		seen[p.ID] = true
	}
	// Kept as the default profile, for versions without profiles.
	first := c.Profiles[0]
	c.Quality.Resolutions = slices.Clone(first.Resolutions)
	c.Quality.MaxMovieGB, c.Quality.MaxEpisodeGB = first.MaxMovieGB, first.MaxEpisodeGB
	// Drop indexer blocks that were left as the empty example.
	var ix []Indexer
	for _, i := range c.Indexers {
		if i.URL != "" {
			ix = append(ix, i)
		}
	}
	c.Indexers = ix
	return nil
}

func (c *Settings) clone() *Settings {
	n := *c
	n.Indexers = slices.Clone(c.Indexers)
	n.Quality.PreferLanguages = slices.Clone(c.Quality.PreferLanguages)
	n.OIDC.Users = slices.Clone(c.OIDC.Users)
	n.OIDC.JellyfinNames = maps.Clone(c.OIDC.JellyfinNames)
	n.SeerrOrigins = slices.Clone(c.SeerrOrigins)
	n.Profiles = slices.Clone(c.Profiles)
	for i := range n.Profiles {
		n.Profiles[i].Resolutions = slices.Clone(c.Profiles[i].Resolutions)
	}
	n.Subtitles.Languages = slices.Clone(c.Subtitles.Languages)
	n.Quality.Resolutions = slices.Clone(c.Quality.Resolutions)
	n.Quality.PreferCodecs = slices.Clone(c.Quality.PreferCodecs)
	n.Quality.BlockedGroups = slices.Clone(c.Quality.BlockedGroups)
	return &n
}

// freshSettings are the settings of a new install, as the starter config
// file of earlier versions wrote them. Settings in the web UI changes them.
const freshSettings = `
seed_ratio = 1.0
seed_while_in_library = false
seed_days = 0
min_seed_hours = 0
min_free_gb = 20.0
max_download_gb = 0.0
wait_when_downloads_full = false
max_download_kbps = 0
max_upload_kbps = 0
alt_download_kbps = 0
alt_upload_kbps = 0
alt_schedule = ""
max_active_downloads = 3
max_active_seeds = 3
max_connections = 200
notify_url = ""
on_import_url = ""
jellyfin_url = "http://jellyfin:8096"
seerr_origins = []
jellyfin_api_key = ""
episode_numbering = "tmdb"
strm_url = ""

[naming]
show_folder   = "{Title} ({Year})"
season_folder = "Season {Season:00}"
episode_file  = "{Title} - S{Season:00}E{Episode:00} - {EpisodeTitle}"
movie_folder  = "{Title} ({Year})"
movie_file    = "{Title} ({Year})"

[subtitles]
languages = ["sv", "en"]

[quality]
resolutions = ["1080p", "720p"]
prefer_codecs = ["x265", "HEVC", "H.265"]
prefer_languages = []
avoid_dubbed = true
max_movie_gb = 15.0
max_episode_gb = 4.0
min_seeders = 2
blocked_groups = []
allow_unverified_4k = false

[[profile]]
id = "1080p"
name = "1080p"
resolutions = ["1080p", "720p"]
max_movie_gb = 15.0
max_episode_gb = 4.0

[[profile]]
id = "4k"
name = "4K HDR"
resolutions = ["2160p", "1080p"]
max_movie_gb = 60.0
max_episode_gb = 15.0
upgrade_until = "2160p"
upgrade_to_hdr = true
`

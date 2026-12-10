// Package config loads the TOML configuration file.
package config

import (
	"bytes"
	"cmp"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
)

type Config struct {
	DataDir     string `toml:"data_dir"`
	DownloadDir string `toml:"download_dir"`
	MoviesDir   string `toml:"movies_dir"`
	TVDir       string `toml:"tv_dir"`
	TMDBKey     string `toml:"tmdb_api_key"`
	// Client ID of a Trakt API app, needed to import Trakt watchlists and
	// lists.
	TraktClientID string `toml:"trakt_client_id"`
	ListenPort    int    `toml:"listen_port"`
	// Finished downloads stop seeding once they have uploaded this many times
	// their size; 0 seeds for as long as unified runs.
	SeedRatio float64 `toml:"seed_ratio"`
	// While a seed's data is the same file as a library file, a hardlink that
	// costs no extra space, it keeps seeding without limit.
	SeedWhileInLibrary bool `toml:"seed_while_in_library"`
	// Other seeds also stop after this many days of seeding; 0 sets no such
	// limit.
	SeedDays float64 `toml:"seed_days"`
	// A seed is never stopped, by ratio or days, before it has seeded for this
	// many hours; 0 sets no minimum.
	MinSeedHours float64 `toml:"min_seed_hours"`
	// Nothing new is downloaded when it would leave less than this much free
	// space for downloads; 0 turns the check off.
	MinFreeGB float64 `toml:"min_free_gb"`
	// The most the download folder may hold, in GB; 0 is no limit. Meant for
	// downloads on an SSD and the library on an HDD: unified makes room by
	// stopping seeding early, with the most uploaded first, and deletes a
	// download's copy once it no longer seeds. With WaitWhenDownloadsFull,
	// new downloads wait for room instead.
	MaxDownloadGB         float64 `toml:"max_download_gb"`
	WaitWhenDownloadsFull bool    `toml:"wait_when_downloads_full"`
	// Where to send notifications: an ntfy topic URL, a Discord webhook, or
	// any URL that takes a plain text POST. Empty sends none.
	NotifyURL string `toml:"notify_url"`
	// A shell command run for each file after it is imported, with what is
	// known about it in UNIFIED_* environment variables, so other tools can
	// act on it, for instance by setting default audio and subtitle tracks.
	// Only the config file sets it, never the web UI or its API, since it
	// runs with unified's rights. Empty runs nothing.
	OnImportCommand string `toml:"on_import_command"`
	// A URL that gets the same information as JSON in a POST for each file
	// imported. Empty sends nothing.
	OnImportURL string `toml:"on_import_url"`
	// Speed limits for all torrents, in KiB/s; 0 is no limit. During
	// AltSchedule ("08:00-23:00"), the alt limits apply instead.
	MaxDownloadKBps int    `toml:"max_download_kbps"`
	MaxUploadKBps   int    `toml:"max_upload_kbps"`
	AltDownloadKBps int    `toml:"alt_download_kbps"`
	AltUploadKBps   int    `toml:"alt_upload_kbps"`
	AltSchedule     string `toml:"alt_schedule"`
	// How many torrents download, and seed, at once; the rest wait their
	// turn. 0 is no limit.
	MaxActiveDownloads int `toml:"max_active_downloads"`
	MaxActiveSeeds     int `toml:"max_active_seeds"`
	// Peer connections across all running torrents; 0 leaves only the
	// limit per torrent.
	MaxConnections int `toml:"max_connections"`
	// Network interface all torrent traffic is bound to, e.g. "wg0-mullvad".
	VPNInterface string `toml:"vpn_interface"`
	// How many daily backups of the database are kept in the backups folder
	// of the data directory; 0 turns backups off, including the one made
	// before a migration.
	BackupKeep int `toml:"backup_keep"`
	// Events in the history older than this many days are deleted, once a
	// day; 0 keeps them all. At least MinHistoryDays, since the web UI
	// shows what arrived in the last week.
	HistoryDays int `toml:"history_days"`
	// A password for the web UI as earlier versions kept it, in plain text,
	// or from UNIFIED_PASSWORD. serve takes it over into the database as a
	// hash, and takes one from the file out of it.
	Password string `toml:"password"`
	// Serve the web UI without a password or OIDC even where it can be
	// reached from the network, for when something in front of unified,
	// such as a proxy that signs people in, decides who gets in. Without it,
	// unified does not serve an open web UI to the network.
	AllowNoPassword bool `toml:"allow_no_password"`
	// What is logged: "debug", "info" (the default), "warn" or "error";
	// and how: "plain" lines (the default) or "json", for log collectors.
	LogLevel  string `toml:"log_level"`
	LogFormat string `toml:"log_format"`
	// Address of a Jellyfin server, e.g. "http://jellyfin:8096". When set,
	// apps made for Seerr (mako, Streamyfin) can request movies and shows
	// from unified, signing in with their Jellyfin account.
	JellyfinURL string `toml:"jellyfin_url"`
	// Web apps on other sites that may call the Seerr API from a browser,
	// such as "https://mako.example.com". Browsers only let a page on another
	// site read unified's answers, and send it the session cookie, when its
	// origin is listed. Apps on phones and TVs don't need to be.
	SeerrOrigins []string `toml:"seerr_origins"`
	// An API key from Jellyfin (Dashboard → API Keys), so unified can tell it
	// about new and deleted files and subtitles. Empty leaves Jellyfin to
	// find them by its own scans.
	JellyfinAPIKey string `toml:"jellyfin_api_key"`
	// How episode files are numbered: "tmdb", as Jellyfin does by default,
	// or "tvdb", as with Jellyfin's TheTVDB plugin. They differ for much
	// anime, which TMDB keeps in one long season and TVDB splits.
	EpisodeNumbering string `toml:"episode_numbering"`
	// unified's address as Jellyfin and its apps reach it, such as
	// "http://192.168.1.10:8080". When set, a movie or episode that is
	// downloading shows in Jellyfin at once, as a .strm file with a link to
	// play it while it downloads, until the real file takes its place.
	// Empty: no .strm files.
	StrmURL string `toml:"strm_url"`
	// How folders and files in the library are named; see Naming.
	Naming Naming `toml:"naming"`
	// Sign in to the web UI with an OpenID Connect provider; when set up,
	// it replaces the password.
	OIDC      OIDC      `toml:"oidc"`
	Requests  Requests  `toml:"requests"`
	Subtitles Subtitles `toml:"subtitles"`
	Quality   Quality   `toml:"quality"`
	// Quality profiles a movie or show can have, the first the default.
	// Each has its own resolutions and sizes; the codecs and seeders in
	// Quality apply to all.
	Profiles []Profile `toml:"profile"`
	Indexers []Indexer `toml:"indexer"`
}

// Defaults for settings a config file leaves out, as files written before
// the setting existed do.
const (
	DefaultMinFreeGB   = 20
	DefaultBackupKeep  = 7
	DefaultHistoryDays = 365
	MinHistoryDays     = 30
)

var defaults = map[string]func(*Config){
	"min_free_gb":          func(c *Config) { c.MinFreeGB = DefaultMinFreeGB },
	"backup_keep":          func(c *Config) { c.BackupKeep = DefaultBackupKeep },
	"history_days":         func(c *Config) { c.HistoryDays = DefaultHistoryDays },
	"max_active_downloads": func(c *Config) { c.MaxActiveDownloads = 3 },
	"max_active_seeds":     func(c *Config) { c.MaxActiveSeeds = 3 },
	"max_connections":      func(c *Config) { c.MaxConnections = 200 },
	"jellyfin_url":         func(c *Config) { c.JellyfinURL = DefaultJellyfinURL },
	"requests.movie_days":  func(c *Config) { c.Requests.MovieDays = DefaultQuotaDays },
	"requests.season_days": func(c *Config) { c.Requests.SeasonDays = DefaultQuotaDays },
	"subtitles.languages":  func(c *Config) { c.Subtitles.Languages = []string{"sv", "en"} },
	"quality.avoid_dubbed": func(c *Config) { c.Quality.AvoidDubbed = true },
}

// DefaultJellyfinURL is Jellyfin's address in a Docker network where it runs
// as a container named jellyfin.
const DefaultJellyfinURL = "http://jellyfin:8096"

// DefaultQuotaDays is how many days back a request quota counts requests.
const DefaultQuotaDays = 7

// Requests is how much each person who requests through the Seerr API may
// request, as Seerr's request limits. They apply to everyone without limits
// of their own, but never to Jellyfin admins.
type Requests struct {
	// Movies a person may request within MovieDays days; 0 is no limit.
	MovieLimit int `toml:"movie_limit"`
	MovieDays  int `toml:"movie_days"`
	// Seasons of shows a person may request within SeasonDays days; 0 is no
	// limit.
	SeasonLimit int `toml:"season_limit"`
	SeasonDays  int `toml:"season_days"`
}

// OIDC is an OpenID Connect provider for signing in to the web UI, such as
// Pocket ID, Authelia, Authentik or Keycloak.
type OIDC struct {
	// The provider's issuer URL, where /.well-known/openid-configuration is.
	Issuer       string `toml:"issuer"`
	ClientID     string `toml:"client_id"`
	ClientSecret string `toml:"client_secret"`
	// Where the provider sends people back after signing in. Empty: the
	// address unified is opened at, plus /auth/callback.
	RedirectURL string `toml:"redirect_url"`
	// Who may sign in, by email or user name. Empty: anyone the provider
	// signs in for this client.
	Users []string `toml:"users"`
}

// Subtitles is which subtitles to find for what is in the library, and the
// sites to find them on: OpenSubtitles.com, then Subdl when it has none.
type Subtitles struct {
	// ISO 639-1 codes, such as ["sv", "en"]. Empty finds none.
	Languages []string `toml:"languages"`
	// An API key from opensubtitles.com (a "consumer"), and an account
	// there, which downloads need.
	OpenSubtitlesKey      string `toml:"opensubtitles_api_key"`
	OpenSubtitlesUser     string `toml:"opensubtitles_username"`
	OpenSubtitlesPassword string `toml:"opensubtitles_password"`
	// A free API key from subdl.com.
	SubdlKey string `toml:"subdl_api_key"`
}

// Enabled reports whether the web UI signs in with OIDC.
func (o OIDC) Enabled() bool { return o.Issuer != "" && o.ClientID != "" }

// Profile is a set of resolutions, most preferred first, and the largest
// releases accepted, for the movies and shows given it.
type Profile struct {
	ID           string   `toml:"id"`
	Name         string   `toml:"name"`
	Resolutions  []string `toml:"resolutions"`
	MaxMovieGB   float64  `toml:"max_movie_gb"`
	MaxEpisodeGB float64  `toml:"max_episode_gb"`
	// The largest release in MB per minute of runtime, for a movie and for
	// an episode (a pack is as long as its episodes together); 0 for none.
	// Where the runtime is known this is used instead of the sizes in GB,
	// which are for when it is not.
	MaxMovieMBPerMinute   float64 `toml:"max_movie_mb_per_minute"`
	MaxEpisodeMBPerMinute float64 `toml:"max_episode_mb_per_minute"`
	// A resolution of Resolutions to keep looking for after something was
	// downloaded in a less preferred one, replacing it; "" looks no more.
	UpgradeUntil string `toml:"upgrade_until"`
	// Replace a WEB file with a BluRay release of the same resolution, and a
	// file without HDR with an HDR release of it.
	UpgradeToBluRay bool `toml:"upgrade_to_bluray"`
	UpgradeToHDR    bool `toml:"upgrade_to_hdr"`
}

// DefaultProfiles are the profiles of a config without any: 1080p, as the
// quality settings were before profiles, and 4K HDR, which takes 1080p when
// there is no 2160p.
func DefaultProfiles(q Quality) []Profile {
	res := q.Resolutions
	if len(res) == 0 {
		res = []string{"1080p", "720p"}
	}
	big := func(gb, atLeast float64) float64 {
		if gb == 0 {
			return 0 // no limit stays none
		}
		return max(gb*3, atLeast)
	}
	return []Profile{
		{ID: "1080p", Name: "1080p", Resolutions: slices.Clone(res), MaxMovieGB: q.MaxMovieGB, MaxEpisodeGB: q.MaxEpisodeGB},
		{ID: "4k", Name: "4K HDR", Resolutions: []string{"2160p", "1080p"}, MaxMovieGB: big(q.MaxMovieGB, 60), MaxEpisodeGB: big(q.MaxEpisodeGB, 15), UpgradeUntil: "2160p", UpgradeToHDR: true},
	}
}

// Profile is the profile with an id, or the default one for an unknown id
// or "".
func (c *Config) Profile(id string) Profile {
	for _, p := range c.Profiles {
		if p.ID == id {
			return p
		}
	}
	if len(c.Profiles) > 0 {
		return c.Profiles[0]
	}
	return DefaultProfiles(c.Quality)[0]
}

// QualityFor is what is accepted, and preferred, for a movie or show with a
// profile: its resolutions and sizes, and the codecs and seeders for all.
func (c *Config) QualityFor(profile string) Quality {
	p := c.Profile(profile)
	q := c.Quality
	q.Resolutions, q.MaxMovieGB, q.MaxEpisodeGB = slices.Clone(p.Resolutions), p.MaxMovieGB, p.MaxEpisodeGB
	q.MaxMovieMBPerMinute, q.MaxEpisodeMBPerMinute = p.MaxMovieMBPerMinute, p.MaxEpisodeMBPerMinute
	q.UpgradeToBluRay, q.UpgradeToHDR = p.UpgradeToBluRay, p.UpgradeToHDR
	return q
}

// Profile4K is the first profile that prefers 2160p, for requests asking
// for 4K, or nil.
func (c *Config) Profile4K() *Profile {
	for i, p := range c.Profiles {
		if len(p.Resolutions) > 0 && strings.EqualFold(p.Resolutions[0], "2160p") {
			return &c.Profiles[i]
		}
	}
	return nil
}

type Quality struct {
	// Accepted resolutions, most preferred first.
	Resolutions  []string `toml:"resolutions"`
	PreferCodecs []string `toml:"prefer_codecs"`
	// Languages, as ISO 639-1 codes, that releases naming them (NORDiC,
	// SWEDiSH, Swesub ...) are preferred for: of their audio or subtitles.
	PreferLanguages []string `toml:"prefer_languages"`
	// Rank dubbed releases below all others.
	AvoidDubbed  bool    `toml:"avoid_dubbed"`
	MaxMovieGB   float64 `toml:"max_movie_gb"`
	MaxEpisodeGB float64 `toml:"max_episode_gb"`
	// Set from the profile; see Profile.
	MaxMovieMBPerMinute   float64 `toml:"-"`
	MaxEpisodeMBPerMinute float64 `toml:"-"`
	MinSeeders            int     `toml:"min_seeders"`
	// From the profile: whether a file in the resolution wanted is still
	// replaced by a BluRay release when it is from WEB, or by an HDR one
	// when it has no HDR.
	UpgradeToBluRay bool `toml:"-"`
	UpgradeToHDR    bool `toml:"-"`
	// Release groups whose releases are never taken, such as those known
	// for upscales.
	BlockedGroups []string `toml:"blocked_groups"`
	// Take any 2160p release. Otherwise one is taken only with a sign it was
	// made in 4K: a 4K streaming service or a UHD BluRay as its source, or
	// another group having it in 2160p too.
	AllowUnverified4K bool `toml:"allow_unverified_4k"`
}

type Indexer struct {
	Name   string `toml:"name"`
	URL    string `toml:"url"`
	APIKey string `toml:"api_key"`
	// How long to wait for an answer, in seconds; 0 is the default. Sites
	// behind FlareSolverr can take a minute the first time.
	TimeoutSeconds int `toml:"timeout_seconds"`
	// Seeding rules of this indexer, for trackers that require a ratio or a
	// time. Unset, the global seed_ratio and min_seed_hours apply; set, they
	// replace those for what was grabbed from this indexer. A SeedRatio of 0
	// with MinSeedHours above 0 asks only for the time: the download stops
	// seeding once it has seeded that long, whatever its ratio.
	SeedRatio    *float64 `toml:"seed_ratio"`
	MinSeedHours *float64 `toml:"min_seed_hours"`
}

// SeedRules are the rules a finished download follows to stop seeding.
type SeedRules struct {
	// The ratio to reach; 0 sets none.
	Ratio float64
	// Seeding is never stopped before this many hours.
	MinHours float64
	// Stop as soon as MinHours have passed, with no ratio to reach.
	TimeOnly bool
	// Whether an indexer set any of this, rather than the global settings.
	FromIndexer bool
}

// SeedRulesFor returns the rules for a download grabbed from the named
// indexer. An unknown name, as of an indexer that was renamed or removed,
// or "", gets the global rules. A stop needs the minimum time to have passed
// and then the ratio to be reached, or the days of seed_days to have passed.
func (c *Config) SeedRulesFor(indexer string) SeedRules {
	rules := SeedRules{Ratio: c.SeedRatio, MinHours: c.MinSeedHours}
	if indexer == "" {
		return rules
	}
	for _, ix := range c.Indexers {
		if ix.Name != indexer {
			continue
		}
		if ix.SeedRatio != nil {
			rules.Ratio = *ix.SeedRatio
			rules.FromIndexer = true
		}
		if ix.MinSeedHours != nil {
			rules.MinHours = *ix.MinSeedHours
			rules.FromIndexer = true
		}
		rules.TimeOnly = ix.SeedRatio != nil && *ix.SeedRatio == 0 && rules.MinHours > 0
		break
	}
	return rules
}

// Naming is how library folders and files are named, as patterns of
// {Title}, {Year}, {Season}, {Episode} (or {Season:00}, {Episode:00} for two
// digits), {EpisodeTitle}, {Quality}, {Resolution} and {Source}. What a
// value leaves empty, as brackets or a trailing " - ", is dropped. An empty
// pattern is the default. A show or movie already in a folder, as one found
// by a scan, stays in it; so does a season.
type Naming struct {
	ShowFolder string `toml:"show_folder"`
	// "." puts episodes straight in the show's folder.
	SeasonFolder string `toml:"season_folder"`
	EpisodeFile  string `toml:"episode_file"`
	MovieFolder  string `toml:"movie_folder"`
	MovieFile    string `toml:"movie_file"`
}

// DefaultNaming is how unified names folders and files unless told.
var DefaultNaming = Naming{
	ShowFolder:   "{Title} ({Year})",
	SeasonFolder: "Season {Season:00}",
	EpisodeFile:  "{Title} - S{Season:00}E{Episode:00} - {EpisodeTitle}",
	MovieFolder:  "{Title} ({Year})",
	MovieFile:    "{Title} ({Year})",
}

// Or fills in the patterns left empty from the defaults.
func (n Naming) Or(d Naming) Naming {
	for _, p := range []struct {
		v *string
		d string
	}{
		{&n.ShowFolder, d.ShowFolder}, {&n.SeasonFolder, d.SeasonFolder}, {&n.EpisodeFile, d.EpisodeFile},
		{&n.MovieFolder, d.MovieFolder}, {&n.MovieFile, d.MovieFile},
	} {
		if strings.TrimSpace(*p.v) == "" {
			*p.v = p.d
		}
	}
	return n
}

// DefaultIndexerTimeout is how long an indexer may take to answer unless it
// says otherwise.
const DefaultIndexerTimeout = 90 * time.Second

// Timeout is how long to wait for this indexer.
func (ix Indexer) Timeout() time.Duration {
	if ix.TimeoutSeconds > 0 {
		return time.Duration(ix.TimeoutSeconds) * time.Second
	}
	return DefaultIndexerTimeout
}

const template = `# unified configuration

# Database and saved .torrent files.
data_dir     = "%[1]s"
# Downloads and the library must be on the same filesystem for hardlinks
# to work; otherwise files are copied.
download_dir = "%[2]s/downloads"
movies_dir   = "%[2]s/movies"
tv_dir       = "%[2]s/tv"

# Free key from https://www.themoviedb.org/settings/api
# (either the "API Key" or the "API Read Access Token" works).
tmdb_api_key = ""

# Only needed to import Trakt watchlists and lists: the Client ID of an API
# app, created for free at https://trakt.tv/oauth/applications/new (any
# redirect URI works, e.g. urn:ietf:wg:oauth:2.0:oob).
trakt_client_id = ""

listen_port = 42069

# Stop seeding a finished download once it has uploaded this many times its
# size. 0 keeps seeding for as long as unified runs.
seed_ratio = 1.0

# Keep seeding without limit while the seeded files are hardlinked into the
# library, which costs no extra space. The ratio and days then apply only
# once the download folder holds the only copy.
seed_while_in_library = false

# Also stop seeding after this many days. 0 sets no limit.
seed_days = 0

# Never stop seeding, by ratio or days, before this many hours of seeding.
# 0 sets no minimum.
min_seed_hours = 0

# Don't start downloads that would leave less than this much free space (GB)
# where downloads go. 0 turns the check off.
min_free_gb = 20.0

# With downloads on an SSD and the library on an HDD: the most the download
# folder may hold, in GB (0 is no limit). Finished downloads are copied to the
# library, seed from the SSD, and their copy there is deleted once they stop.
# To make room for a new download, seeding stops early, the most uploaded
# first, unless wait_when_downloads_full is true; then the download waits.
max_download_gb = 0.0
wait_when_downloads_full = false

# A copy of the database is made once a day, and before an upgrade changes it,
# in the backups folder of data_dir. This many daily copies are kept; 0 turns
# backups off.
backup_keep = 7

# The history (what was added, grabbed, imported, failed...) is trimmed once a
# day of events older than this many days. 0 keeps it for good; otherwise at
# least 30.
history_days = 365

# Speed limits for all torrents together, in KiB/s (1000 is about 8 Mbit/s).
# 0 is no limit. A full upload is what makes the rest of the network slow, so
# a limit somewhat below your connection's upload speed helps most.
max_download_kbps = 0
max_upload_kbps   = 0

# Other limits during a daily time window, e.g. "08:00-23:00" for when people
# are home ("22:00-06:00" runs past midnight). Empty turns it off.
alt_download_kbps = 0
alt_upload_kbps   = 0
alt_schedule      = ""

# How many torrents download, and how many seed, at the same time; the rest
# wait their turn. 0 is no limit.
max_active_downloads = 3
max_active_seeds     = 3

# Peer connections across all running torrents. Too many can overwhelm a home
# router. 0 leaves only the limit of 30 per torrent.
max_connections = 200

# Notifications for imports, failed downloads, the VPN and low disk space:
# an ntfy topic URL (https://ntfy.sh/<topic>), a Discord webhook URL, or any
# URL that accepts a plain text POST. Leave empty for none.
notify_url = ""

# A shell command (run with /bin/sh -c) for each file after it is imported, so
# other tools can act on it, e.g. set default audio and subtitle tracks. It gets
# UNIFIED_EVENT (import or upgrade), UNIFIED_PATH, UNIFIED_PREVIOUS_PATH,
# UNIFIED_MEDIA_TYPE (movie or show), UNIFIED_TITLE, UNIFIED_YEAR,
# UNIFIED_TMDB_ID, UNIFIED_SEASON, UNIFIED_EPISODE, UNIFIED_TVDB_SEASON,
# UNIFIED_TVDB_EPISODE, UNIFIED_EPISODE_TITLE, UNIFIED_RELEASE,
# UNIFIED_ORIGINAL_LANGUAGE and UNIFIED_PROFILE in its environment. It runs
# in the background, for at most 10 minutes. Only this file sets it, not the
# web UI. Leave empty for none.
on_import_command = ""
# A URL that gets the same information as JSON in a POST for each imported
# file. Leave empty for none.
on_import_url = ""

# Bind all torrent traffic to this network interface, so it stops instead of
# leaking if the VPN drops. The Mullvad app on Linux uses "wg0-mullvad"; run
# "ip -br addr" while connected to see the name. Leave empty to not bind.
vpn_interface = ""

# The web UI's password is set the first time the web UI is opened, and kept
# hashed in unified's database; "unified password" changes it. A password
# written here, as earlier versions kept it, is taken over at the next start
# and removed from this file.
password = ""
# Serve the web UI without a password even on the network, because something
# in front of unified decides who gets in, e.g. a proxy that signs people in,
# or Home Assistant. Anyone who gets past that can read every API key in
# unified. The container's UNIFIED_ALLOW_NO_PASSWORD=true does the same.
allow_no_password = false

# What unified logs, to its output (the container's log): debug, info, warn
# or error; warn shows only what went wrong. The container's
# UNIFIED_LOG_LEVEL does the same. log_format "json" writes a JSON object a
# line, for log collectors; "plain" is one readable line each.
log_level = "info"
log_format = "plain"

# Lets apps made for Seerr/Jellyseerr (such as mako and Streamyfin) request
# movies and shows from unified: point them at this server as their Seerr
# server. They sign in with their account on this Jellyfin server. Empty
# turns it off.
jellyfin_url = "http://jellyfin:8096"
# Web apps on other sites that may use this from a browser, such as mako on
# the web, by the address they are opened at: e.g. ["https://mako.example.com"].
# Apps on phones and TVs don't need to be listed.
seerr_origins = []
# An API key from Jellyfin (Dashboard → API Keys), so new movies, episodes and
# subtitles show up in Jellyfin at once, without waiting for its next scan.
jellyfin_api_key = ""
# How episode files are named: "tmdb" (Show - S01E29), as Jellyfin numbers
# episodes by default, or "tvdb" (Show - S02E01), as with Jellyfin's TheTVDB
# plugin. They differ for much anime, which TMDB keeps in one long season.
episode_numbering = "tmdb"
# unified's address as Jellyfin and its apps reach it, such as
# "http://192.168.1.10:8080". When set, what is downloading shows in Jellyfin
# at once and can be played there while it downloads (as a .strm file, until
# the real file takes its place). Apps often open the address themselves, so
# it must work from them too, not only from Jellyfin. Empty turns it off.
strm_url = ""

# How library folders and files are named, of {Title}, {Year}, {Season},
# {Episode}, {Season:00}, {Episode:00}, {EpisodeTitle}, {Quality},
# {Resolution} and {Source}; empty brackets and dashes left by an empty value
# are dropped. A show or movie already in a folder stays in it, and a new
# season follows the style of the show's other season folders.
[naming]
show_folder   = "{Title} ({Year})"
season_folder = "Season {Season:00}"   # "." for none
episode_file  = "{Title} - S{Season:00}E{Episode:00} - {EpisodeTitle}"
movie_folder  = "{Title} ({Year})"
movie_file    = "{Title} ({Year})"

# Sign in to the web UI with an OpenID Connect provider (Pocket ID, Authelia,
# Authentik, Keycloak...) instead of the password, which then no longer works.
# Register unified with the provider as a confidential client with the
# redirect URI https://<unified's address>/auth/callback.
[oidc]
issuer        = ""   # e.g. "https://id.example.com"
client_id     = ""
client_secret = ""
# Who may sign in, by email or user name; empty lets in anyone the provider
# signs in. Set it with a provider anyone can sign up at, such as Google.
users         = []
# Only needed if unified can't tell its own address, e.g. behind some proxies.
# redirect_url = "https://unified.example.com/auth/callback"

# How much each person requesting through the Seerr API may request: at most
# this many movies, and this many seasons of shows, within this many days. 0
# is no limit. Jellyfin admins have none, and each person can be given limits
# of their own in the settings.
[requests]
movie_limit  = 0
movie_days   = 7
season_limit = 0
season_days  = 7

# Subtitles for what is in the library, in these languages (ISO 639-1 codes,
# e.g. ["sv", "en"]). Found on OpenSubtitles.com, which needs an API key (a
# "consumer" at opensubtitles.com) and an account to download, and on Subdl
# (a free API key from subdl.com) when OpenSubtitles has none.
[subtitles]
languages              = ["sv", "en"]
opensubtitles_api_key  = ""
opensubtitles_username = ""
opensubtitles_password = ""
subdl_api_key          = ""

[quality]
resolutions    = ["1080p", "720p"]   # most preferred first
prefer_codecs  = ["x265", "HEVC", "H.265"]
# Releases naming one of these languages (NORDiC, SWEDiSH, Swesub ...) rank
# higher: they often have subtitles or audio in it. ISO 639-1 codes.
prefer_languages = []
# Rank dubbed releases below all others.
avoid_dubbed   = true
max_movie_gb   = 15.0
max_episode_gb = 4.0
min_seeders    = 2
# Releases tagged as upscaled or regraded are never taken. Neither are those
# of these groups: add groups known for upscales.
blocked_groups = []
# A 2160p release is taken only with a sign it was made in 4K: a 4K
# streaming service (AMZN, NF, ATVP, DSNP ...) or a UHD BluRay as its
# source, or another group having it in 2160p too. true takes any.
allow_unverified_4k = false

# Quality profiles; each movie or show has one, the first is the default.
# The codecs and seeders above apply to all. A profile can also limit sizes
# by runtime, which suits a 20 minute and a 70 minute episode better than one
# size: max_movie_mb_per_minute and max_episode_mb_per_minute (0 for none).
# Where the runtime is known they are used instead of the sizes in GB.
[[profile]]
id             = "1080p"
name           = "1080p"
resolutions    = ["1080p", "720p"]
max_movie_gb   = 15.0
max_episode_gb = 4.0

[[profile]]
id             = "4k"
name           = "4K HDR"
resolutions    = ["2160p", "1080p"]   # 1080p when there is no 2160p
max_movie_gb   = 60.0
max_episode_gb = 15.0
upgrade_until  = "2160p"   # and replaced by 2160p when it comes
upgrade_to_hdr = true      # a file without HDR is replaced by an HDR release
# upgrade_to_bluray = true   # and a WEB file by a BluRay release

# One block per Torznab indexer, same details as in Sonarr/Radarr.
# For Prowlarr the URL looks like http://localhost:9696/1/api
[[indexer]]
name    = "example"
url     = ""
api_key = ""
# Private trackers' seeding rules, which replace seed_ratio and min_seed_hours
# above for what is grabbed from this indexer. Unset uses the global ones.
# With the minimum hours passed, a download stops once it reaches the ratio;
# a ratio of 0 with hours set stops it when the hours are up.
# seed_ratio     = 1.0
# min_seed_hours = 72
`

// DefaultPath returns $UNIFIED_CONFIG, or unified/config.toml in the user config dir.
func DefaultPath() string {
	if p := os.Getenv("UNIFIED_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "unified", "config.toml")
}

// WriteTemplate creates a starter config at path, refusing to overwrite.
// Data goes in $UNIFIED_DATA_DIR and media in $UNIFIED_MEDIA_DIR, by default
// ~/unified/data and ~/unified.
func WriteTemplate(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data := cmp.Or(os.Getenv("UNIFIED_DATA_DIR"), filepath.Join(home, "unified", "data"))
	media := cmp.Or(os.Getenv("UNIFIED_MEDIA_DIR"), filepath.Join(home, "unified"))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body := fmt.Sprintf(template, data, media)
	return os.WriteFile(path, []byte(body), 0o600)
}

// Load reads the config file and applies environment overrides.
func Load(path string) (*Config, error) {
	c, err := loadFile(path)
	if err != nil {
		return nil, err
	}
	applyEnv(c)
	return c, nil
}

// loadFile reads the config file as written, without environment overrides.
func loadFile(path string) (*Config, error) {
	var c Config
	md, err := toml.DecodeFile(path, &c)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no config at %s, run `unified init` first", path)
		}
		return nil, err
	}
	for key, set := range defaults {
		if !md.IsDefined(strings.Split(key, ".")...) {
			set(&c)
		}
	}
	if err := c.normalize(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func (c *Config) normalize() error {
	for _, p := range []*string{&c.DataDir, &c.DownloadDir, &c.MoviesDir, &c.TVDir} {
		if *p == "" {
			return fmt.Errorf("data_dir, download_dir, movies_dir and tv_dir must all be set")
		}
		*p = expandHome(*p)
	}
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
	if c.BackupKeep < 0 {
		return fmt.Errorf("backup_keep cannot be negative")
	}
	if c.HistoryDays != 0 && c.HistoryDays < MinHistoryDays {
		return fmt.Errorf("history_days is 0, to keep the history for good, or at least %d", MinHistoryDays)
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
	for name, v := range map[string]int{
		"requests.movie_limit": c.Requests.MovieLimit, "requests.movie_days": c.Requests.MovieDays,
		"requests.season_limit": c.Requests.SeasonLimit, "requests.season_days": c.Requests.SeasonDays,
	} {
		if v < 0 {
			return fmt.Errorf("%s cannot be negative", name)
		}
	}
	// A window of no days would count nothing.
	if c.Requests.MovieDays == 0 {
		c.Requests.MovieDays = DefaultQuotaDays
	}
	if c.Requests.SeasonDays == 0 {
		c.Requests.SeasonDays = DefaultQuotaDays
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
	switch strings.ToLower(c.LogLevel) {
	case "", "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("log_level %q: use debug, info, warn or error", c.LogLevel)
	}
	switch strings.ToLower(c.LogFormat) {
	case "", "plain", "json":
	default:
		return fmt.Errorf("log_format %q: use plain or json", c.LogFormat)
	}
	for i, o := range c.SeerrOrigins {
		canon, err := Origin(o)
		if err != nil {
			return fmt.Errorf("seerr_origins: %w", err)
		}
		c.SeerrOrigins[i] = canon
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

// The container sets these from its own settings.
var envOverrides = map[string]string{
	"password":          "UNIFIED_PASSWORD",
	"vpn_interface":     "UNIFIED_VPN_INTERFACE",
	"allow_no_password": "UNIFIED_ALLOW_NO_PASSWORD",
	"log_level":         "UNIFIED_LOG_LEVEL",
}

func applyEnv(c *Config) {
	if v := os.Getenv(envOverrides["vpn_interface"]); v != "" {
		c.VPNInterface = v
	}
	if v := os.Getenv(envOverrides["password"]); v != "" {
		c.Password = v
	}
	if v := os.Getenv(envOverrides["log_level"]); v != "" {
		c.LogLevel = v
	}
	// Only a clear yes turns the check off; anything else leaves it on.
	if yes, err := strconv.ParseBool(os.Getenv(envOverrides["allow_no_password"])); err == nil && yes {
		c.AllowNoPassword = true
	}
}

// FromEnv reports whether a setting ("password" or "vpn_interface") is set
// by an environment variable, which takes precedence over the file.
func FromEnv(setting string) bool {
	return os.Getenv(envOverrides[setting]) != ""
}

func (c *Config) clone() *Config {
	n := *c
	n.Indexers = slices.Clone(c.Indexers)
	n.Quality.PreferLanguages = slices.Clone(c.Quality.PreferLanguages)
	n.OIDC.Users = slices.Clone(c.OIDC.Users)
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

// Live is a config that can change while the program runs. Changes are
// saved to the file; readers see each version whole.
type Live struct {
	path string
	mu   sync.Mutex // serializes Update
	file *Config    // as in the file
	cur  atomic.Pointer[Config]
}

func NewLive(path string) (*Live, error) {
	c, err := loadFile(path)
	if err != nil {
		return nil, err
	}
	l := &Live{path: path, file: c}
	l.publish()
	return l, nil
}

func (l *Live) publish() {
	c := l.file.clone()
	applyEnv(c)
	l.cur.Store(c)
}

// Get returns the current config, including environment overrides. Callers
// must not modify it.
func (l *Live) Get() *Config { return l.cur.Load() }

// Path is the config file's.
func (l *Live) Path() string { return l.path }

// File returns a copy of the config as written in the file.
func (l *Live) File() *Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.clone()
}

// Update applies change to a copy of the file config, then saves and
// publishes it. Nothing changes if change or saving fails.
func (l *Live) Update(change func(*Config) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.file.clone()
	if err := change(next); err != nil {
		return err
	}
	if err := next.normalize(); err != nil {
		return err
	}
	if err := write(l.path, next); err != nil {
		return err
	}
	l.file = next
	l.publish()
	return nil
}

// write replaces the config file with one that holds c. The file's comments,
// blank lines and key order are kept: only what changed is edited (see
// mergeTOML). When that is not possible, because the file is new or in a
// form the merge does not handle, the file is written afresh and its
// comments are lost.
func write(path string, c *Config) error {
	var enc bytes.Buffer
	if err := toml.NewEncoder(&enc).Encode(c); err != nil {
		return err
	}
	body := "# unified configuration, saved from the settings page.\n\n" + enc.String()
	if old, err := os.ReadFile(path); err == nil {
		if merged, err := mergeTOML(string(old), enc.String()); err == nil {
			body = merged
		} else {
			slog.Warn("saving the config without its comments", "path", path, "reason", err)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func expandHome(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return p
}

// Origin is a web origin, scheme://host[:port], as browsers send it in the
// Origin header: in lower case, without a trailing slash or the scheme's
// default port, so two ways of writing the same origin compare equal.
func Origin(s string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(strings.TrimSpace(s), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("%q is not an origin such as https://mako.example.com", s)
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if scheme == "http" && port == "80" || scheme == "https" && port == "443" {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

// slug makes an id out of a name: "4K HDR" → "4k-hdr".
func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	return b.String()
}

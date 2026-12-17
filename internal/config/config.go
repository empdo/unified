// Package config holds unified's settings: those of the config file, read
// at start, and those the web UI changes, kept in the database.
package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Config is all of unified's settings, as the running program reads them.
type Config struct {
	Startup
	Settings
}

// Startup is the settings of the config file: what must be known before
// the database is open, or belongs to this machine rather than to the
// library. unified reads them when it starts and never writes them; they
// change by editing the file, then restarting. Environment variables
// replace some of them (see envOverrides).
type Startup struct {
	DataDir     string `toml:"data_dir"`
	DownloadDir string `toml:"download_dir"`
	MoviesDir   string `toml:"movies_dir"`
	TVDir       string `toml:"tv_dir"`
	ListenPort  int    `toml:"listen_port"`
	// Network interface all torrent traffic is bound to, e.g. "wg0-mullvad".
	VPNInterface string `toml:"vpn_interface"`
	// How many daily backups of the database are kept in the backups folder
	// of the data directory; 0 turns backups off, including the one made
	// before a migration, which happens before the settings in the database
	// can be read.
	BackupKeep int `toml:"backup_keep"`
	// Events in the history older than this many days are deleted, once a
	// day; 0 keeps them all. At least MinHistoryDays, since the web UI
	// shows what arrived in the last week.
	HistoryDays int `toml:"history_days"`
	// A shell command run for each file after it is imported, with what is
	// known about it in UNIFIED_* environment variables, so other tools can
	// act on it, for instance by setting default audio and subtitle tracks.
	// Only the config file sets it, never the web UI or its API, since it
	// runs with unified's rights. Empty runs nothing.
	OnImportCommand string `toml:"on_import_command"`
	// A password for the web UI as earlier versions kept it, in plain text,
	// or from UNIFIED_PASSWORD. serve takes it over into the database as a
	// hash at each start while it is set.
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
}

// Settings is what the settings page of the web UI changes, kept in the
// database as one TOML document (see Live). Earlier versions kept them in
// the config file, under the same names; the first start after upgrading
// moves them over (see Open).
type Settings struct {
	TMDBKey string `toml:"tmdb_api_key"`
	// Client ID of a Trakt API app, needed to import Trakt watchlists and
	// lists.
	TraktClientID string `toml:"trakt_client_id"`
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
	// A URL that gets what is known about each imported file as JSON in a
	// POST. Empty sends nothing.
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
	Subtitles Subtitles `toml:"subtitles"`
	Quality   Quality   `toml:"quality"`
	// Quality profiles a movie or show can have, the first the default.
	// Each has its own resolutions and sizes; the codecs and seeders in
	// Quality apply to all.
	Profiles []Profile `toml:"profile"`
	Indexers []Indexer `toml:"indexer"`
	// Prowlarr's address, such as "http://prowlarr:9696", and its API key.
	// With both, unified keeps the indexers in step with Prowlarr's (see
	// package prowlarr and the Indexer's ProwlarrID). Empty: none.
	ProwlarrURL    string `toml:"prowlarr_url"`
	ProwlarrAPIKey string `toml:"prowlarr_api_key"`
}

// Defaults for settings left out, as a config file written before the
// setting existed does.
const (
	DefaultMinFreeGB   = 20
	DefaultBackupKeep  = 7
	DefaultHistoryDays = 365
	MinHistoryDays     = 30
)

var startupDefaults = map[string]func(*Startup){
	"backup_keep":  func(c *Startup) { c.BackupKeep = DefaultBackupKeep },
	"history_days": func(c *Startup) { c.HistoryDays = DefaultHistoryDays },
}

var settingsDefaults = map[string]func(*Settings){
	"min_free_gb":          func(c *Settings) { c.MinFreeGB = DefaultMinFreeGB },
	"max_active_downloads": func(c *Settings) { c.MaxActiveDownloads = 3 },
	"max_active_seeds":     func(c *Settings) { c.MaxActiveSeeds = 3 },
	"max_connections":      func(c *Settings) { c.MaxConnections = 200 },
	"jellyfin_url":         func(c *Settings) { c.JellyfinURL = DefaultJellyfinURL },
	"subtitles.languages":  func(c *Settings) { c.Subtitles.Languages = []string{"sv", "en"} },
	"quality.avoid_dubbed": func(c *Settings) { c.Quality.AvoidDubbed = true },
}

// DefaultJellyfinURL is Jellyfin's address in a Docker network where it runs
// as a container named jellyfin.
const DefaultJellyfinURL = "http://jellyfin:8096"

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
	// The provider's name on the sign-in page, as in "Sign in with Pocket
	// ID". Optional; empty says "single sign-on".
	Name string `toml:"name"`
	// With Jellyfin accounts, the Jellyfin account a provider's user name
	// signs in as, where the two differ, regardless of case. A Jellyfin
	// account named here is reached only from the names that point at it.
	// Everyone else signs in as the Jellyfin account of their own name.
	JellyfinNames map[string]string `toml:"jellyfin_names"`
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
func (c *Settings) Profile(id string) Profile {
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
func (c *Settings) QualityFor(profile string) Quality {
	p := c.Profile(profile)
	q := c.Quality
	q.Resolutions, q.MaxMovieGB, q.MaxEpisodeGB = slices.Clone(p.Resolutions), p.MaxMovieGB, p.MaxEpisodeGB
	q.MaxMovieMBPerMinute, q.MaxEpisodeMBPerMinute = p.MaxMovieMBPerMinute, p.MaxEpisodeMBPerMinute
	q.UpgradeToBluRay, q.UpgradeToHDR = p.UpgradeToBluRay, p.UpgradeToHDR
	return q
}

// Profile4K is the first profile that prefers 2160p, for requests asking
// for 4K, or nil.
func (c *Settings) Profile4K() *Profile {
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
	// Prowlarr's id of the indexer, for one that comes from Prowlarr; 0 for
	// one added by hand, which syncing never touches. Of a linked indexer
	// only the name, timeout and seeding rules are its own: the URL follows
	// Prowlarr's address, and the key (see Live.publish) the connection's.
	ProwlarrID int `toml:"prowlarr_id,omitempty"`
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
func (c *Settings) SeedRulesFor(indexer string) SeedRules {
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
// says otherwise. A search asks the indexers at the same time, so it takes
// as long as the slowest; sites behind FlareSolverr, whose first answer can
// take a minute, set a longer timeout_seconds of their own.
const DefaultIndexerTimeout = 20 * time.Second

// Timeout is how long to wait for this indexer.
func (ix Indexer) Timeout() time.Duration {
	if ix.TimeoutSeconds > 0 {
		return time.Duration(ix.TimeoutSeconds) * time.Second
	}
	return DefaultIndexerTimeout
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

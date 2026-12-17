package config

import (
	"bytes"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"unified/internal/store"
)

const dirs = "data_dir = \"/d\"\ndownload_dir = \"/m/dl\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\n"

// openStore opens a database in dir, as unified does after reading the
// config file.
func openStore(t *testing.T, dir string) *store.Store {
	t.Helper()
	st, err := store.Open(dir, store.WithoutBackups())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// load reads a config file of body, as an earlier version wrote it, with a
// new database, which takes the settings in it over.
func load(t *testing.T, body string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(path, openStore(t, filepath.Join(dir, "data")))
	if err != nil {
		return nil, err
	}
	return l.Get(), nil
}

// logs collects what is logged until the test ends.
func logs(t *testing.T) *bytes.Buffer {
	var b bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&b, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &b
}

func TestEnvOverridesAndFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := dirs + `vpn_interface = "from-file"
log_level = "info"

[[indexer]]
name = "a"
url = "http://a/api"
`
	os.WriteFile(path, []byte(body), 0o600)
	t.Setenv("UNIFIED_VPN_INTERFACE", "wg0")
	t.Setenv("UNIFIED_LOG_LEVEL", "debug")
	t.Setenv("UNIFIED_ALLOW_NO_PASSWORD", "true")
	t.Setenv("UNIFIED_PASSWORD", "from env")
	st := openStore(t, filepath.Join(dir, "data"))

	l, err := Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	check := func(c *Config) {
		t.Helper()
		if c.VPNInterface != "wg0" || c.LogLevel != "debug" || !c.AllowNoPassword || c.Password != "from env" || c.PasswordFrom() != "UNIFIED_PASSWORD" {
			t.Errorf("environment overrides: %+v", c.Startup)
		}
	}
	check(l.Get())
	if err := l.Update(func(c *Settings) error { c.TMDBKey = "key"; return nil }); err != nil {
		t.Fatal(err)
	}
	check(l.Get())
	if written, _ := os.ReadFile(path); string(written) != body {
		t.Errorf("saving changed the config file:\n%s", written)
	}
	doc, _, _ := st.Settings()
	if strings.Contains(doc, "wg0") || strings.Contains(doc, "from env") || strings.Contains(doc, "vpn_interface") {
		t.Errorf("the database holds settings of the file or the environment:\n%s", doc)
	}
	// After a restart, the settings of the database, and the environment's
	// overrides still on top.
	reread, err := Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	if c := reread.Get(); c.TMDBKey != "key" || len(c.Indexers) != 1 || c.Indexers[0].URL != "http://a/api" {
		t.Errorf("saved config reads back as %+v", c)
	}
	check(reread.Get())
}

func TestDefaultsForOldFiles(t *testing.T) {
	c, err := load(t, dirs+"max_active_seeds = 0\n")
	if err != nil {
		t.Fatal(err)
	}
	// Left out: the defaults. Written as 0: no limit, as written.
	if c.MaxActiveDownloads != 3 || c.MaxConnections != 200 || c.MinFreeGB != DefaultMinFreeGB || c.MaxActiveSeeds != 0 || c.BackupKeep != DefaultBackupKeep || c.HistoryDays != DefaultHistoryDays {
		t.Errorf("got %+v", c)
	}
	// As an earlier version read it: what it leaves out has no value.
	if c.SeedRatio != 0 || len(c.Quality.PreferCodecs) != 0 {
		t.Errorf("an old file got the settings of a new install: %+v", c.Settings)
	}
}

func TestTemplateAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("UNIFIED_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("UNIFIED_MEDIA_DIR", filepath.Join(dir, "media"))
	path := filepath.Join(dir, "config.toml")
	if err := WriteTemplate(path); err != nil {
		t.Fatal(err)
	}
	template, _ := os.ReadFile(path)
	if err := WriteTemplate(path); err == nil {
		t.Error("init replaced a config file")
	}
	if again, _ := os.ReadFile(path); string(again) != string(template) {
		t.Error("init changed a config file")
	}
	f, err := ReadFile(path)
	if err != nil {
		t.Fatalf("the template does not load: %v", err)
	}
	// Only what is needed to start: the rest is in the web UI.
	if len(f.Leftover) != 0 || f.DataDir != filepath.Join(dir, "data") || f.ListenPort != 42069 || f.BackupKeep != 7 {
		t.Errorf("template: %+v", f)
	}
	st := openStore(t, f.DataDir)
	l, err := Open(f, st)
	if err != nil {
		t.Fatal(err)
	}
	c := l.Get()
	if c.MaxActiveDownloads != 3 || c.MaxActiveSeeds != 3 || c.MaxConnections != 200 || c.MaxUploadKBps != 0 || c.AltSchedule != "" {
		t.Errorf("new install: %+v", c)
	}

	err = l.Update(func(c *Settings) error {
		c.MaxDownloadKBps, c.MaxUploadKBps = 5000, 800
		c.AltDownloadKBps, c.AltUploadKBps, c.AltSchedule = 2000, 200, "08:00-23:00"
		c.MaxActiveDownloads, c.MaxActiveSeeds, c.MaxConnections = 2, 0, 150
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err = Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	r := l.Get()
	if r.MaxDownloadKBps != 5000 || r.MaxUploadKBps != 800 || r.AltDownloadKBps != 2000 || r.AltUploadKBps != 200 ||
		r.AltSchedule != "08:00-23:00" || r.MaxActiveDownloads != 2 || r.MaxActiveSeeds != 0 || r.MaxConnections != 150 {
		t.Errorf("read back %+v", r)
	}

	for _, bad := range []func(*Settings){
		func(c *Settings) { c.AltSchedule = "evenings" },
		func(c *Settings) { c.MaxUploadKBps = -1 },
		func(c *Settings) { c.SeedRatio = -1 },
	} {
		if err := l.Update(func(c *Settings) error { bad(c); return nil }); err == nil {
			t.Error("an invalid setting was saved")
		}
	}
	if l.Get().MaxDownloadKBps != 5000 {
		t.Error("a refused save changed the settings")
	}
	for _, bad := range []string{"history_days = 3\n", "backup_keep = -1\n", "data_dir = \"\"\n"} {
		os.WriteFile(path, []byte(strings.Replace(string(template), "history_days = 365\n", bad, 1)), 0o600)
		if _, err := ReadFile(path); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// A new install gets the settings the starter file of earlier versions
// wrote; a file without them that was there before, with a database, gets
// what earlier versions read from it.
func TestNewInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	os.WriteFile(path, []byte(dirs), 0o600)
	l, err := Load(path, openStore(t, filepath.Join(dir, "new")))
	if err != nil {
		t.Fatal(err)
	}
	c := l.Get()
	if c.SeedRatio != 1 || c.Quality.MinSeeders != 2 || strings.Join(c.Quality.PreferCodecs, ",") != "x265,HEVC,H.265" ||
		len(c.Profiles) != 2 || c.Profiles[1].MaxMovieGB != 60 || c.Naming != DefaultNaming || c.MinFreeGB != 20 {
		t.Errorf("new install: %+v", c.Settings)
	}

	// A database from before, without settings.
	old := filepath.Join(dir, "old")
	openStore(t, old).Close()
	l, err = Load(path, openStore(t, old))
	if err != nil {
		t.Fatal(err)
	}
	if c := l.Get(); c.SeedRatio != 0 || c.Quality.MinSeeders != 0 || c.MinFreeGB != DefaultMinFreeGB {
		t.Errorf("existing install: %+v", c.Settings)
	}
}

func TestSubtitleAndJellyfinDefaults(t *testing.T) {
	// A file written before these settings existed gets their defaults.
	c, err := load(t, dirs+"tmdb_api_key = \"k\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.JellyfinURL != DefaultJellyfinURL || strings.Join(c.Subtitles.Languages, ",") != "sv,en" {
		t.Errorf("defaults: %q %v", c.JellyfinURL, c.Subtitles.Languages)
	}
	// Emptied on purpose, they stay empty, also once saved.
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	os.WriteFile(path, []byte(dirs+"jellyfin_url = \"\"\n[subtitles]\nlanguages = []\n"), 0o600)
	st := openStore(t, filepath.Join(dir, "data"))
	l, err := Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Update(func(c *Settings) error { c.TMDBKey = "k"; c.Subtitles.Languages = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if l, err = Load(path, st); err != nil || l.Get().JellyfinURL != "" || len(l.Get().Subtitles.Languages) != 0 {
		t.Errorf("emptied: %v %q %v", err, l.Get().JellyfinURL, l.Get().Subtitles.Languages)
	}
	// Saved by a version before they existed, they get their defaults.
	_, version, _ := st.Settings()
	if ok, err := st.SaveSettings("tmdb_api_key = \"k\"\n", version); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if l, err = Load(path, st); err != nil || l.Get().JellyfinURL != DefaultJellyfinURL || len(l.Get().Subtitles.Languages) != 2 {
		t.Errorf("an older document: %v %+v", err, l.Get().Settings)
	}
}

func TestProfiles(t *testing.T) {
	// Without profiles: 1080p from the quality settings, and 4K HDR.
	c, err := load(t, dirs+"[quality]\nresolutions = [\"1080p\"]\nprefer_codecs = [\"x265\"]\nmax_movie_gb = 15.0\nmax_episode_gb = 4.0\nmin_seeders = 3\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Profiles) != 2 || c.Profiles[0].ID != "1080p" || c.Profiles[1].Name != "4K HDR" ||
		strings.Join(c.Profiles[1].Resolutions, ",") != "2160p,1080p" || c.Profiles[1].MaxMovieGB != 60 {
		t.Fatalf("default profiles %+v", c.Profiles)
	}
	q := c.QualityFor("4k")
	if q.Resolutions[0] != "2160p" || q.MaxEpisodeGB != 15 || q.PreferCodecs[0] != "x265" || q.MinSeeders != 3 {
		t.Errorf("4K quality %+v", q)
	}
	if c.QualityFor("gone").Resolutions[0] != "1080p" || c.QualityFor("").MaxMovieGB != 15 {
		t.Error("an unknown profile is not the default one")
	}
	if p := c.Profile4K(); p == nil || p.ID != "4k" {
		t.Errorf("4K profile %+v", p)
	}

	// Ids from names; names unique; a resolution each.
	if c, err = load(t, dirs+"[[profile]]\nname = \"Small Screens!\"\nresolutions = [\"720p\"]\n"); err != nil || c.Profiles[0].ID != "small-screens" || c.Profile4K() != nil {
		t.Errorf("named profile: %v %+v", err, c)
	}
	for _, bad := range []string{
		"[[profile]]\nname = \"A\"\nresolutions = [\"720p\"]\n[[profile]]\nname = \"a\"\nresolutions = [\"1080p\"]\n",
		"[[profile]]\nname = \"A\"\nresolutions = []\n",
	} {
		if _, err := load(t, dirs+bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestSeerrOrigins(t *testing.T) {
	// Written any way a person might, they read back as browsers send them.
	c, err := load(t, dirs+`seerr_origins = ["HTTPS://Mako.Example.com/", "http://192.168.1.5:3000", "https://x.example:443", "http://[::1]:5173"]`+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.SeerrOrigins, " "); got != "https://mako.example.com http://192.168.1.5:3000 https://x.example http://[::1]:5173" {
		t.Errorf("origins %q", got)
	}
	for _, bad := range []string{"mako.example.com", "https://mako.example.com/app", "ftp://x", "*", "null", "https://"} {
		if _, err := load(t, dirs+`seerr_origins = ["`+bad+`"]`+"\n"); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestAllowNoPasswordFromEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(dirs), 0o600)
	for env, want := range map[string]bool{"": false, "true": true, "1": true, "no": false, "yes please": false} {
		t.Setenv("UNIFIED_ALLOW_NO_PASSWORD", env)
		if f, err := ReadFile(path); err != nil || f.AllowNoPassword != want {
			t.Errorf("UNIFIED_ALLOW_NO_PASSWORD=%q: got %v, want %v (%v)", env, f != nil && f.AllowNoPassword, want, err)
		}
	}
}

func TestLogSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for body, ok := range map[string]bool{
		``: true,
		`log_level = "WARN"` + "\nlog_format = \"json\"": true,
		`log_level = "loud"`:                             false,
		`log_format = "xml"`:                             false,
	} {
		os.WriteFile(path, []byte(dirs+body), 0o600)
		if _, err := ReadFile(path); (err == nil) != ok {
			t.Errorf("%q: error %v", body, err)
		}
	}
	os.WriteFile(path, []byte(dirs+`log_level = "info"`), 0o600)
	t.Setenv("UNIFIED_LOG_LEVEL", "debug")
	if f, err := ReadFile(path); err != nil || f.LogLevel != "debug" {
		t.Errorf("from the environment: %v, %v", f, err)
	}
}

func TestSeedRulesFor(t *testing.T) {
	ratio, hours, zero := 2.0, 72.0, 0.0
	c := &Config{Settings: Settings{SeedRatio: 1, MinSeedHours: 1, Indexers: []Indexer{
		{Name: "both", SeedRatio: &ratio, MinSeedHours: &hours},
		{Name: "hours", MinSeedHours: &hours},
		{Name: "time", SeedRatio: &zero, MinSeedHours: &hours},
		{Name: "plain"},
	}}}
	for _, tc := range []struct {
		indexer string
		want    SeedRules
	}{
		{"", SeedRules{Ratio: 1, MinHours: 1}},
		{"gone", SeedRules{Ratio: 1, MinHours: 1}},
		{"plain", SeedRules{Ratio: 1, MinHours: 1}},
		{"both", SeedRules{Ratio: 2, MinHours: 72, FromIndexer: true}},
		{"hours", SeedRules{Ratio: 1, MinHours: 72, FromIndexer: true}},
		{"time", SeedRules{Ratio: 0, MinHours: 72, TimeOnly: true, FromIndexer: true}},
	} {
		if got := c.SeedRulesFor(tc.indexer); got != tc.want {
			t.Errorf("%q: got %+v, want %+v", tc.indexer, got, tc.want)
		}
	}
}

func TestIndexerSeedRulesFromFile(t *testing.T) {
	base := dirs + "[[indexer]]\nname = \"a\"\nurl = \"http://a/api\"\n"
	c, err := load(t, base+"seed_ratio = 1.5\nmin_seed_hours = 72\n")
	if err != nil {
		t.Fatal(err)
	}
	ix := c.Indexers[0]
	if ix.SeedRatio == nil || *ix.SeedRatio != 1.5 || ix.MinSeedHours == nil || *ix.MinSeedHours != 72 {
		t.Errorf("rules read as %+v", ix)
	}
	if c, err = load(t, base); err != nil || c.Indexers[0].SeedRatio != nil {
		t.Errorf("unset rules: %v, %+v", err, c.Indexers)
	}
	if _, err := load(t, base+"min_seed_hours = -1\n"); err == nil {
		t.Error("a negative minimum was accepted")
	}
}

// Earlier versions had request quotas in [requests]. A file that still has
// them loads, and they are not kept.
func TestRequestQuotasDropped(t *testing.T) {
	c, err := load(t, dirs+`
# How much each person may request.
[requests]
movie_limit = 5
movie_days = 7
season_limit = 0
season_days = 7

[subtitles]
languages = ["sv"]
`)
	if err != nil || len(c.Subtitles.Languages) != 1 {
		t.Errorf("loads as %+v, %v", c, err)
	}
}

// Provider names matched to Jellyfin accounts: each once, regardless of case.
func TestOIDCJellyfinNames(t *testing.T) {
	if c, err := load(t, dirs+"[oidc.jellyfin_names]\n\"emil.e\" = \"Emil\"\n"); err != nil || c.OIDC.JellyfinNames["emil.e"] != "Emil" {
		t.Errorf("loaded %v %+v", err, c)
	}
	for _, bad := range []string{
		"[oidc.jellyfin_names]\n\"emil\" = \"Emil\"\n\"EMIL\" = \"other\"\n",
		"[oidc.jellyfin_names]\n\"emil\" = \"\"\n",
	} {
		if _, err := load(t, dirs+bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// oldConfig is a config file as an earlier version kept it, with every
// setting, comments and all.
const oldConfig = `# My unified config.
# Do not share it.

data_dir     = "%DIR%/data"   # where the database is
download_dir = "%DIR%/downloads"
movies_dir   = '%DIR%/movies'
tv_dir = "%DIR%/tv"
tmdb_api_key = "tmdb-0123456789abcdef"
trakt_client_id = "trakt-client"
listen_port = 51413
seed_ratio = 2   # a whole number for a float
seed_while_in_library = true
seed_days = 14
min_seed_hours = 12
min_free_gb = 50.0
max_download_gb = 500.0
wait_when_downloads_full = true
backup_keep = 3
history_days = 90
max_download_kbps = 10000
max_upload_kbps = 2000
alt_download_kbps = 5000
alt_upload_kbps = 500
alt_schedule = "08:00-23:00"
max_active_downloads = 4
max_active_seeds = 6
max_connections = 300
notify_url = "https://ntfy.sh/unified-test"
on_import_command = "echo imported"
on_import_url = "http://hooks.example/import"

# The VPN.
vpn_interface = "wg0-mullvad"
password = ""
allow_no_password = false
log_level = "warn"
log_format = "json"
jellyfin_url = "http://jellyfin.lan:8096"
seerr_origins = ["https://mako.example.com"]
jellyfin_api_key = "jf-key-0123"
episode_numbering = "tvdb"
strm_url = "http://192.168.1.10:8080/"

[naming]
show_folder   = "{Title} [{Year}]"
season_folder = "S{Season:00}"
episode_file  = "{Title} S{Season:00}E{Episode:00}"
movie_folder  = "{Title} ({Year})"
movie_file    = "{Title} ({Year}) {Quality}"

[oidc]
issuer        = "https://id.example.com"
client_id     = "unified"
client_secret = "oidc-secret"
users         = ["emil", "anna@example.com"]
redirect_url  = "https://unified.example.com/auth/callback"
name          = "Pocket ID"
[oidc.jellyfin_names]
"emil.e" = "Emil"

[subtitles]
languages              = ["sv", "en", "fi"]
opensubtitles_api_key  = "os-key"
opensubtitles_username = "os-user"
opensubtitles_password = "os-pass"
subdl_api_key          = "subdl-key"

[quality]
# Best first.
resolutions = [
  "1080p",   # the usual
  "720p",
]
prefer_codecs  = ["x265", "HEVC"]
prefer_languages = ["sv"]
avoid_dubbed   = false
max_movie_gb   = 12.0
max_episode_gb = 3.0
min_seeders    = 4
blocked_groups = ["YIFY"]
allow_unverified_4k = true

# Profiles come first.
[[profile]]
id             = "1080p"
name           = "1080p"   # the default
resolutions    = ["1080p", "720p"]
max_movie_gb   = 12.0
max_episode_gb = 3.0
max_movie_mb_per_minute = 90.0

[[profile]]
id             = "4k"
name           = "4K HDR"
resolutions    = ["2160p", "1080p"]
max_movie_gb   = 60.0
max_episode_gb = 15.0
max_episode_mb_per_minute = 250.0
upgrade_until  = "2160p"
upgrade_to_hdr = true
upgrade_to_bluray = true

# Indexers, one block each.
[[indexer]]
name    = "prowlarr-1"
url     = "http://prowlarr:9696/1/api"
api_key = "ix-key-one"

# A private tracker.
[[indexer]]
name    = "private"
url     = "http://prowlarr:9696/2/api"
api_key = "ix-key-two"
timeout_seconds = 120
seed_ratio     = 1.0
min_seed_hours = 72
`

// previousVersion makes a database as the version before settings moved
// into it left it: at its schema version, without the settings table.
func previousVersion(t *testing.T, dir string) {
	t.Helper()
	st := openStore(t, dir)
	if _, err := st.AddMedia(store.Media{Kind: "movie", TMDBID: 603, Title: "The Matrix", Year: 1999}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir, "unified.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	db.QueryRow(`PRAGMA user_version`).Scan(&version)
	if _, err := db.Exec(`DROP TABLE settings; PRAGMA user_version = ` + strconv.Itoa(version-1)); err != nil {
		t.Fatal(err)
	}
}

// The first start after upgrading moves the settings of the config file
// into the database, as the earlier version read them; the file is left as
// it is, and what it still holds of them is ignored, with a warning.
func TestMoveFromOldConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	text := strings.ReplaceAll(oldConfig, "%DIR%", dir)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, v := range envOverrides {
		t.Setenv(v, "")
	}
	previousVersion(t, filepath.Join(dir, "data"))

	// What the earlier version read: the whole file, as one Config.
	var want Config
	md, err := toml.Decode(text, &want)
	if err != nil {
		t.Fatal(err)
	}
	if undecoded := md.Undecoded(); len(undecoded) != 0 {
		t.Fatalf("the test's file has keys Config lacks: %v", undecoded)
	}
	if err := want.Startup.normalize(); err != nil {
		t.Fatal(err)
	}
	if err := want.Settings.normalize(); err != nil {
		t.Fatal(err)
	}

	log := logs(t)
	f, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	st := openStore(t, f.DataDir)
	if st.Created() {
		t.Fatal("the earlier database was made anew")
	}
	l, err := Open(f, st)
	if err != nil {
		t.Fatal(err)
	}
	got := l.Get()
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("after the move:\n%+v\nwant, as the earlier version read it:\n%+v", *got, want)
	}
	// Spot checks, in case both sides missed something.
	if got.TMDBKey != "tmdb-0123456789abcdef" || len(got.Indexers) != 2 || got.Indexers[1].APIKey != "ix-key-two" ||
		*got.Indexers[1].MinSeedHours != 72 || got.OIDC.ClientSecret != "oidc-secret" || got.OIDC.JellyfinNames["emil.e"] != "Emil" ||
		len(got.Profiles) != 2 || got.Profiles[1].MaxEpisodeMBPerMinute != 250 || got.Subtitles.SubdlKey != "subdl-key" ||
		got.StrmURL != "http://192.168.1.10:8080" || got.OnImportCommand != "echo imported" || got.ListenPort != 51413 {
		t.Errorf("after the move: %+v", got)
	}
	// All of it in the database, none of the file's own.
	doc, version, err := st.Settings()
	if err != nil || version != 1 {
		t.Fatalf("version %d, %v", version, err)
	}
	saved, err := decodeSettings(doc)
	if err != nil || !reflect.DeepEqual(*saved, want.Settings) {
		t.Errorf("in the database (%v):\n%s", err, doc)
	}
	for _, own := range []string{"data_dir", "listen_port", "vpn_interface", "on_import_command", "log_level", "backup_keep"} {
		if strings.Contains(doc, own) {
			t.Errorf("the database holds the file's %s", own)
		}
	}
	if !strings.Contains(log.String(), "moved into unified's database") || !strings.Contains(log.String(), "[[indexer]]") {
		t.Errorf("the move was not logged:\n%s", log)
	}

	// The second start changes nothing, and warns about the leftovers,
	// which no longer count.
	log.Reset()
	os.WriteFile(path, []byte(strings.Replace(text, `tmdb_api_key = "tmdb-0123456789abcdef"`, `tmdb_api_key = "edited"`, 1)), 0o600)
	again, err := Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*again.Get(), want) {
		t.Errorf("after the second start:\n%+v", *again.Get())
	}
	if doc2, version2, _ := st.Settings(); doc2 != doc || version2 != 1 {
		t.Errorf("the second start changed the database: version %d\n%s", version2, doc2)
	}
	warning := log.String()
	for _, key := range []string{"tmdb_api_key", "[quality]", "[[profile]]", "[[indexer]]", "[oidc]", "delete them from the file"} {
		if !strings.Contains(warning, key) {
			t.Errorf("the warning lacks %q:\n%s", key, warning)
		}
	}
	for _, own := range []string{"data_dir", "listen_port", "on_import_command"} {
		if strings.Contains(warning, own) {
			t.Errorf("the warning names the file's own %s:\n%s", own, warning)
		}
	}
	if strings.Count(warning, "level=WARN") != 1 {
		t.Errorf("want one warning:\n%s", warning)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "tmdb-0123456789abcdef") {
		t.Error("the test's edit of the file did not happen")
	}
}

// Two processes saving at once, as `unified password` beside a running
// server: neither change is lost, and the server takes the other's.
func TestUpdateFromTwoProcesses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	os.WriteFile(path, []byte(dirs), 0o600)
	st := openStore(t, filepath.Join(dir, "data"))
	server, err := Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	cli, err := Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	if err := cli.Update(func(c *Settings) error { c.OIDC = OIDC{}; c.TMDBKey = "from cli"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := server.Update(func(c *Settings) error { c.TraktClientID = "from server"; return nil }); err != nil {
		t.Fatal(err)
	}
	if c := server.Get(); c.TMDBKey != "from cli" || c.TraktClientID != "from server" {
		t.Errorf("server: %q %q", c.TMDBKey, c.TraktClientID)
	}
	if err := cli.Reload(); err != nil || cli.Get().TraktClientID != "from server" {
		t.Errorf("reloaded: %v %q", err, cli.Get().TraktClientID)
	}
}

// Searches ask the indexers at the same time and wait for the slowest, so an
// indexer that doesn't answer is given up on after 20 seconds, unless it has
// a timeout of its own.
func TestIndexerTimeout(t *testing.T) {
	if got := (Indexer{}).Timeout(); got != 20*time.Second {
		t.Errorf("default timeout = %v, want 20s", got)
	}
	if got := (Indexer{TimeoutSeconds: 90}).Timeout(); got != 90*time.Second {
		t.Errorf("own timeout = %v, want 90s", got)
	}
}

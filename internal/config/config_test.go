package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveUpdateKeepsEnvOutOfFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	os.WriteFile(path, []byte(`data_dir = "/d"
download_dir = "/m/downloads"
movies_dir = "/m/movies"
tv_dir = "/m/tv"
vpn_interface = "from-file"

[[indexer]]
name = "a"
url = "http://a/api"
`), 0o600)
	t.Setenv("UNIFIED_VPN_INTERFACE", "wg0")

	l, err := NewLive(path)
	if err != nil {
		t.Fatal(err)
	}
	if l.Get().VPNInterface != "wg0" || l.File().VPNInterface != "from-file" {
		t.Fatalf("env override: live %q, file %q", l.Get().VPNInterface, l.File().VPNInterface)
	}
	if err := l.Update(func(c *Config) error { c.TMDBKey = "key"; return nil }); err != nil {
		t.Fatal(err)
	}
	written, _ := os.ReadFile(path)
	if !strings.Contains(string(written), `vpn_interface = "from-file"`) || strings.Contains(string(written), "wg0") {
		t.Errorf("saved file has the env value instead of the file value:\n%s", written)
	}
	reread, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if reread.TMDBKey != "key" || len(reread.Indexers) != 1 || reread.Indexers[0].URL != "http://a/api" {
		t.Errorf("saved config reads back as %+v", reread)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("saved file mode %v, want 0600", info.Mode().Perm())
	}
}

func TestDefaultsForOldFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(`data_dir = "/d"
download_dir = "/m/downloads"
movies_dir = "/m/movies"
tv_dir = "/m/tv"
max_active_seeds = 0
`), 0o600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// Left out: the defaults. Written as 0: no limit, as written.
	if c.MaxActiveDownloads != 3 || c.MaxConnections != 200 || c.MinFreeGB != DefaultMinFreeGB || c.MaxActiveSeeds != 0 || c.BackupKeep != DefaultBackupKeep || c.HistoryDays != DefaultHistoryDays {
		t.Errorf("got %+v", c)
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
	l, err := NewLive(path)
	if err != nil {
		t.Fatalf("the template does not load: %v", err)
	}
	c := l.Get()
	if c.MaxActiveDownloads != 3 || c.MaxActiveSeeds != 3 || c.MaxConnections != 200 || c.MaxUploadKBps != 0 || c.AltSchedule != "" {
		t.Errorf("template values: %+v", c)
	}

	err = l.Update(func(c *Config) error {
		c.MaxDownloadKBps, c.MaxUploadKBps = 5000, 800
		c.AltDownloadKBps, c.AltUploadKBps, c.AltSchedule = 2000, 200, "08:00-23:00"
		c.MaxActiveDownloads, c.MaxActiveSeeds, c.MaxConnections = 2, 0, 150
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if r.MaxDownloadKBps != 5000 || r.MaxUploadKBps != 800 || r.AltDownloadKBps != 2000 || r.AltUploadKBps != 200 ||
		r.AltSchedule != "08:00-23:00" || r.MaxActiveDownloads != 2 || r.MaxActiveSeeds != 0 || r.MaxConnections != 150 {
		t.Errorf("read back %+v", r)
	}

	for _, bad := range []func(*Config){
		func(c *Config) { c.AltSchedule = "evenings" },
		func(c *Config) { c.MaxUploadKBps = -1 },
		func(c *Config) { c.HistoryDays = 3 },
		func(c *Config) { c.BackupKeep = -1 },
	} {
		if err := l.Update(func(c *Config) error { bad(c); return nil }); err == nil {
			t.Error("an invalid setting was saved")
		}
	}
}

func TestSubtitleAndJellyfinDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	// A file written before these settings existed gets their defaults.
	os.WriteFile(path, []byte("data_dir = \"/d\"\ndownload_dir = \"/m/dl\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\n"), 0o600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.JellyfinURL != DefaultJellyfinURL || strings.Join(c.Subtitles.Languages, ",") != "sv,en" {
		t.Errorf("defaults: %q %v", c.JellyfinURL, c.Subtitles.Languages)
	}
	// Emptied on purpose, they stay empty, also once saved.
	os.WriteFile(path, []byte("data_dir = \"/d\"\ndownload_dir = \"/m/dl\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\njellyfin_url = \"\"\n[subtitles]\nlanguages = []\n"), 0o600)
	l, err := NewLive(path)
	if err != nil {
		t.Fatal(err)
	}
	l.Update(func(c *Config) error { c.TMDBKey = "k"; return nil })
	c, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.JellyfinURL != "" || len(c.Subtitles.Languages) != 0 {
		t.Errorf("emptied: %q %v", c.JellyfinURL, c.Subtitles.Languages)
	}
	// A new config has them written out.
	fresh := filepath.Join(dir, "new", "config.toml")
	if err := WriteTemplate(fresh); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(fresh); err != nil || c.JellyfinURL != DefaultJellyfinURL || len(c.Subtitles.Languages) != 2 {
		t.Errorf("new config: %v %q %v", err, c.JellyfinURL, c.Subtitles.Languages)
	}
}

func TestProfiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	base := "data_dir = \"/d\"\ndownload_dir = \"/m/dl\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\n"
	// Without profiles: 1080p from the quality settings, and 4K HDR.
	os.WriteFile(path, []byte(base+"[quality]\nresolutions = [\"1080p\"]\nprefer_codecs = [\"x265\"]\nmax_movie_gb = 15.0\nmax_episode_gb = 4.0\nmin_seeders = 3\n"), 0o600)
	c, err := Load(path)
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
	os.WriteFile(path, []byte(base+"[[profile]]\nname = \"Small Screens!\"\nresolutions = [\"720p\"]\n"), 0o600)
	if c, err = Load(path); err != nil || c.Profiles[0].ID != "small-screens" || c.Profile4K() != nil {
		t.Errorf("named profile: %v %+v", err, c)
	}
	for _, bad := range []string{
		"[[profile]]\nname = \"A\"\nresolutions = [\"720p\"]\n[[profile]]\nname = \"a\"\nresolutions = [\"1080p\"]\n",
		"[[profile]]\nname = \"A\"\nresolutions = []\n",
	} {
		os.WriteFile(path, []byte(base+bad), 0o600)
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}

	// A new config has both.
	fresh := filepath.Join(dir, "fresh", "config.toml")
	if err := WriteTemplate(fresh); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(fresh); err != nil || len(c.Profiles) != 2 || c.Profile4K() == nil {
		t.Errorf("template: %v %+v", err, c.Profiles)
	}
}

func TestSeerrOrigins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	base := "data_dir = \"/d\"\ndownload_dir = \"/m/dl\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\n"
	// Written any way a person might, they read back as browsers send them.
	os.WriteFile(path, []byte(base+`seerr_origins = ["HTTPS://Mako.Example.com/", "http://192.168.1.5:3000", "https://x.example:443", "http://[::1]:5173"]`+"\n"), 0o600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.SeerrOrigins, " "); got != "https://mako.example.com http://192.168.1.5:3000 https://x.example http://[::1]:5173" {
		t.Errorf("origins %q", got)
	}
	for _, bad := range []string{"mako.example.com", "https://mako.example.com/app", "ftp://x", "*", "null", "https://"} {
		os.WriteFile(path, []byte(base+`seerr_origins = ["`+bad+`"]`+"\n"), 0o600)
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestAllowNoPasswordFromEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte("data_dir = \"/d\"\ndownload_dir = \"/m/dl\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\n"), 0o600)
	for env, want := range map[string]bool{"": false, "true": true, "1": true, "no": false, "yes please": false} {
		t.Setenv("UNIFIED_ALLOW_NO_PASSWORD", env)
		if c, err := Load(path); err != nil || c.AllowNoPassword != want {
			t.Errorf("UNIFIED_ALLOW_NO_PASSWORD=%q: got %v, want %v (%v)", env, c != nil && c.AllowNoPassword, want, err)
		}
	}
}

func TestLogSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	dirs := "data_dir = \"/d\"\ndownload_dir = \"/m/dl\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\n"
	for body, ok := range map[string]bool{
		``: true,
		`log_level = "WARN"` + "\nlog_format = \"json\"": true,
		`log_level = "loud"`:                             false,
		`log_format = "xml"`:                             false,
	} {
		os.WriteFile(path, []byte(dirs+body), 0o600)
		if _, err := Load(path); (err == nil) != ok {
			t.Errorf("%q: error %v", body, err)
		}
	}
	os.WriteFile(path, []byte(dirs+`log_level = "info"`), 0o600)
	t.Setenv("UNIFIED_LOG_LEVEL", "debug")
	if c, err := Load(path); err != nil || c.LogLevel != "debug" {
		t.Errorf("from the environment: %q, %v", c.LogLevel, err)
	}
}

func TestSeedRulesFor(t *testing.T) {
	ratio, hours, zero := 2.0, 72.0, 0.0
	c := &Config{SeedRatio: 1, MinSeedHours: 1, Indexers: []Indexer{
		{Name: "both", SeedRatio: &ratio, MinSeedHours: &hours},
		{Name: "hours", MinSeedHours: &hours},
		{Name: "time", SeedRatio: &zero, MinSeedHours: &hours},
		{Name: "plain"},
	}}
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
	path := filepath.Join(t.TempDir(), "config.toml")
	base := `data_dir = "/d"
download_dir = "/m/downloads"
movies_dir = "/m/movies"
tv_dir = "/m/tv"
[[indexer]]
name = "a"
url = "http://a/api"
`
	os.WriteFile(path, []byte(base+"seed_ratio = 1.5\nmin_seed_hours = 72\n"), 0o600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ix := c.Indexers[0]
	if ix.SeedRatio == nil || *ix.SeedRatio != 1.5 || ix.MinSeedHours == nil || *ix.MinSeedHours != 72 {
		t.Errorf("rules read as %+v", ix)
	}
	os.WriteFile(path, []byte(base), 0o600)
	if c, err = Load(path); err != nil || c.Indexers[0].SeedRatio != nil {
		t.Errorf("unset rules: %v, %+v", err, c.Indexers)
	}
	os.WriteFile(path, []byte(base+"min_seed_hours = -1\n"), 0o600)
	if _, err := Load(path); err == nil {
		t.Error("a negative minimum was accepted")
	}
}

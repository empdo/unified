package config

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

// commented is a config with comments everywhere, in styles a person writes.
const commented = `# My unified config.
# Do not share it.

data_dir     = "/d"   # where the database is
download_dir = "/m/downloads"
movies_dir   = '/m/movies'
tv_dir = "/m/tv"
seed_ratio = 2   # a whole number for a float

# The VPN.
vpn_interface = "wg0"

[quality]
# Best first.
resolutions = [
  "1080p",   # the usual
  "720p",
]
max_movie_gb = 15.0

[naming]
show_folder = """
{title}"""

# Profiles come first.
[[profile]]
id = "1080p"
name = "1080p"   # the default
resolutions = ["1080p", "720p"]
max_movie_gb = 15.0

[[profile]]
id = "4k"
name = "4K"
resolutions = ["2160p"]

# Indexers, one block each.
[[indexer]]
name = "a"   # first
url = "http://a/api"
api_key = "ka"

# The second one.
[[indexer]]
name = "b"
url = "http://b/api"
api_key = "kb"

[[indexer]]
name = "c"
url = "http://c/api"
api_key = "kc"
# trailing comment
`

func saveAndCheck(t *testing.T, start string, change func(*Config)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(start), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := NewLive(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Update(func(c *Config) error { change(c); return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re, err := loadFile(path)
	if err != nil {
		t.Fatalf("saved file does not load: %v\n%s", err, got)
	}
	if !reflect.DeepEqual(re, l.File()) {
		t.Errorf("saved file reads back as\n%+v\nwant\n%+v\nfile:\n%s", re, l.File(), got)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("saved file mode %v, want 0600", info.Mode().Perm())
	}
	return string(got)
}

func TestSaveKeepsComments(t *testing.T) {
	got := saveAndCheck(t, commented, func(c *Config) { c.TMDBKey = "k"; c.MaxDownloadGB = 5 })
	for _, keep := range []string{
		"# My unified config.\n# Do not share it.\n\ndata_dir     = \"/d\"   # where the database is\n",
		"movies_dir   = '/m/movies'\n",
		"seed_ratio = 2   # a whole number for a float\n",
		"# The VPN.\nvpn_interface = \"wg0\"\n",
		"# Best first.\nresolutions = [\n  \"1080p\",   # the usual\n  \"720p\",\n]\n",
		"show_folder = \"\"\"\n{title}\"\"\"\n",
		"# Profiles come first.\n[[profile]]\n",
		"name = \"1080p\"   # the default\n",
		"# The second one.\n[[indexer]]\n",
		"\n# trailing comment\n",
		`tmdb_api_key = "k"`,
	} {
		if !strings.Contains(got, keep) {
			t.Errorf("saved file lost %q:\n%s", keep, got)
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

func TestSaveChangesValuesInPlace(t *testing.T) {
	got := saveAndCheck(t, commented, func(c *Config) {
		c.DataDir = "/other"
		c.VPNInterface = ""
		c.Quality.MinSeeders = 7
		c.Naming.ShowFolder = "{title} ({year})"
		c.Profiles[0].Name = "HD"
	})
	for _, want := range []string{
		"data_dir     = \"/other\"   # where the database is\n",
		"# The VPN.\nvpn_interface = \"\"\n",
		"# Best first.\nresolutions = [\n  \"1080p\",   # the usual\n  \"720p\",\n]\n",
		"min_seeders = 7\n",
		"name = \"HD\"   # the default\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "[[indexer]]") != 3 || strings.Count(got, "# Indexers, one block each.") != 1 {
		t.Errorf("indexers disturbed:\n%s", got)
	}
}

func TestSaveArraysOfTables(t *testing.T) {
	ix := func(name string) Indexer {
		return Indexer{Name: name, URL: "http://" + name + "/api", APIKey: "k" + name}
	}
	for name, change := range map[string]func(*Config){
		"remove first":  func(c *Config) { c.Indexers = c.Indexers[1:] },
		"remove middle": func(c *Config) { c.Indexers = []Indexer{c.Indexers[0], c.Indexers[2]} },
		"remove last":   func(c *Config) { c.Indexers = c.Indexers[:2] },
		"remove all":    func(c *Config) { c.Indexers = nil },
		"add":           func(c *Config) { c.Indexers = append(c.Indexers, ix("d")) },
		"add first":     func(c *Config) { c.Indexers = append([]Indexer{ix("z")}, c.Indexers...) },
		"add middle":    func(c *Config) { c.Indexers = []Indexer{c.Indexers[0], ix("m"), c.Indexers[1], c.Indexers[2]} },
		"reverse":       func(c *Config) { slices.Reverse(c.Indexers) },
		"swap two":      func(c *Config) { c.Indexers[0], c.Indexers[1] = c.Indexers[1], c.Indexers[0] },
		"replace one":   func(c *Config) { c.Indexers[1] = ix("q") },
		"replace all":   func(c *Config) { c.Indexers = []Indexer{ix("x"), ix("y")} },
		"remove and add": func(c *Config) {
			c.Indexers = []Indexer{c.Indexers[0], c.Indexers[2], ix("e"), ix("f")}
		},
		"profiles": func(c *Config) {
			c.Profiles = []Profile{{ID: "new", Name: "New", Resolutions: []string{"720p"}}, c.Profiles[1]}
		},
		"no profiles": func(c *Config) { c.Profiles = nil },
	} {
		t.Run(name, func(t *testing.T) {
			got := saveAndCheck(t, commented, change)
			if !strings.HasPrefix(got, "# My unified config.\n# Do not share it.\n") || !strings.Contains(got, "show_folder = \"\"\"\n{title}\"\"\"\n") {
				t.Errorf("the rest of the file changed:\n%s", got)
			}
		})
	}
	// An indexer that stays keeps the comment above it.
	got := saveAndCheck(t, commented, func(c *Config) { c.Indexers = c.Indexers[1:] })
	if strings.Contains(got, `name = "a"`) || strings.Contains(got, "# first") || !strings.Contains(got, "# The second one.\n[[indexer]]\nname = \"b\"") {
		t.Errorf("removing the first indexer:\n%s", got)
	}
}

func TestSaveStrings(t *testing.T) {
	for _, s := range []string{
		`say "hi"`, "two\nlines", `back\slash`, "tab\there", "åäö ✓ 日本語", "emoji 🎬", `'single'`, `"""`, "'''", "# not a comment", "a = b", "[x]", "",
		"ends with quote\"", "\x01control",
	} {
		t.Run(s, func(t *testing.T) {
			got := saveAndCheck(t, commented, func(c *Config) {
				c.TMDBKey = s
				c.NotifyURL = s
				c.Indexers[1].APIKey = s
				c.Quality.BlockedGroups = []string{s, "x"}
				c.Profiles[0].Name = "n" + s
			})
			if !strings.Contains(got, "# The second one.") || !strings.Contains(got, "# Best first.") {
				t.Errorf("comments lost:\n%s", got)
			}
		})
	}
}

func TestSaveTemplate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("UNIFIED_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("UNIFIED_MEDIA_DIR", filepath.Join(dir, "media"))
	path := filepath.Join(dir, "config.toml")
	if err := WriteTemplate(path); err != nil {
		t.Fatal(err)
	}
	orig, _ := os.ReadFile(path)
	got := saveAndCheck(t, string(orig), func(c *Config) {
		c.TMDBKey = "key"
		c.Indexers = append(c.Indexers, Indexer{Name: "n", URL: "http://n/api"})
		c.Password = ""
	})
	// Every comment of the template is still there.
	for _, line := range strings.Split(string(orig), "\n") {
		if strings.HasPrefix(line, "#") && !strings.Contains(got, line) {
			t.Errorf("template comment lost: %q", line)
		}
	}
	if !strings.Contains(got, `tmdb_api_key = "key"`) {
		t.Errorf("key not saved:\n%s", got)
	}
}

func TestSaveSecondSaveIsStable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(commented), 0o600)
	l, err := NewLive(path)
	if err != nil {
		t.Fatal(err)
	}
	noop := func(c *Config) error { return nil }
	l.Update(noop)
	first, _ := os.ReadFile(path)
	l.Update(noop)
	second, _ := os.ReadFile(path)
	if string(first) != string(second) {
		t.Errorf("a second save changed the file:\n%s\n---\n%s", first, second)
	}
}

func TestSaveFallsBackWhenFileIsOdd(t *testing.T) {
	// A file the merge does not understand is written afresh.
	got := saveAndCheck(t, "data_dir = \"/d\"\r\ndownload_dir = \"/m/downloads\"\r\nmovies_dir = \"/m/movies\"\r\ntv_dir = \"/m/tv\"\r\n", func(c *Config) { c.TMDBKey = "k" })
	if !strings.Contains(got, `tmdb_api_key = "k"`) {
		t.Errorf("not saved:\n%s", got)
	}
	// So is one with settings the program does not know.
	got = saveAndCheck(t, "data_dir = \"/d\"\ndownload_dir = \"/m/downloads\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\nmystery = 1\n[unknown]\nx = 2\n", func(c *Config) { c.TMDBKey = "k" })
	if strings.Contains(got, "mystery") || strings.Contains(got, "unknown") {
		t.Errorf("unknown settings kept:\n%s", got)
	}
}

func TestSaveDottedAndQuotedKeys(t *testing.T) {
	start := "data_dir = \"/d\"\ndownload_dir = \"/m/downloads\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\n" +
		"naming.show_folder = \"{title}\"   # dotted\n\"seed_days\" = 3\n[ quality ]\nmin_seeders = 9 # tight\n"
	got := saveAndCheck(t, start, func(c *Config) { c.Naming.ShowFolder = "x"; c.SeedDays = 4; c.Quality.MinSeeders = 1 })
	for _, want := range []string{`naming.show_folder = "x"   # dotted`, `"seed_days" = 4.0`, `min_seeders = 1 # tight`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}

// TestSaveRandomEdits saves many random changes in a row, each on the file
// the last one left, and checks every one reads back as saved.
func TestSaveRandomEdits(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	words := []string{"a", "b", "c d", `q"uote`, "line\nbreak", "åäö", "#hash", `\`, "x = y", ""}
	word := func() string { return words[rng.IntN(len(words))] }
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(commented), 0o600)
	l, err := NewLive(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		err := l.Update(func(c *Config) error {
			for n := rng.IntN(3) + 1; n > 0; n-- {
				switch rng.IntN(8) {
				case 0:
					c.Indexers = append(c.Indexers, Indexer{Name: "n" + word(), URL: "http://x/api", APIKey: word()})
				case 1:
					if len(c.Indexers) > 0 {
						j := rng.IntN(len(c.Indexers))
						c.Indexers = slices.Delete(c.Indexers, j, j+1)
					}
				case 2:
					rng.Shuffle(len(c.Indexers), func(a, b int) { c.Indexers[a], c.Indexers[b] = c.Indexers[b], c.Indexers[a] })
				case 3:
					if len(c.Indexers) > 0 {
						c.Indexers[rng.IntN(len(c.Indexers))].APIKey = word()
					}
				case 4:
					c.Profiles = append(c.Profiles, Profile{ID: fmt.Sprint(i, n), Name: "p" + word(), Resolutions: []string{"720p"}})
				case 5:
					if len(c.Profiles) > 1 {
						j := rng.IntN(len(c.Profiles))
						c.Profiles = slices.Delete(c.Profiles, j, j+1)
					}
				case 6:
					c.TMDBKey = word()
					c.Quality.BlockedGroups = []string{word(), word()}
				case 7:
					c.NotifyURL = word()
					c.Subtitles.Languages = []string{word()}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		re, err := loadFile(path)
		if err != nil {
			got, _ := os.ReadFile(path)
			t.Fatalf("step %d: %v\n%s", i, err, got)
		}
		if !reflect.DeepEqual(re, l.File()) {
			got, _ := os.ReadFile(path)
			t.Fatalf("step %d: read back differs:\n%s", i, got)
		}
	}
	got, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(got), "# My unified config.\n# Do not share it.\n") || !strings.Contains(string(got), "# The VPN.") {
		t.Errorf("comments lost after many saves:\n%s", got)
	}
}

// Earlier versions had request quotas in [requests]. A file that still has
// them loads, and loses them at the next save.
func TestRequestQuotasDropped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(`data_dir = "/d"
download_dir = "/m/downloads"
movies_dir = "/m/movies"
tv_dir = "/m/tv"

# How much each person may request.
[requests]
movie_limit = 5
movie_days = 7
season_limit = 0
season_days = 7

[subtitles]
languages = ["sv"]
`), 0o600)
	l, err := NewLive(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Update(func(c *Config) error { c.TMDBKey = "key"; return nil }); err != nil {
		t.Fatal(err)
	}
	written, _ := os.ReadFile(path)
	if strings.Contains(string(written), "[requests]") || strings.Contains(string(written), "movie_limit") {
		t.Errorf("the quotas are still in the file:\n%s", written)
	}
	if c, err := Load(path); err != nil || c.TMDBKey != "key" || len(c.Subtitles.Languages) != 1 {
		t.Errorf("reads back as %+v, %v", c, err)
	}
}

// Provider names matched to Jellyfin accounts: each once, regardless of case.
func TestOIDCJellyfinNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	base := "data_dir = \"/d\"\ndownload_dir = \"/m/dl\"\nmovies_dir = \"/m/movies\"\ntv_dir = \"/m/tv\"\n"
	os.WriteFile(path, []byte(base+"[oidc.jellyfin_names]\n\"emil.e\" = \"Emil\"\n"), 0o600)
	if c, err := Load(path); err != nil || c.OIDC.JellyfinNames["emil.e"] != "Emil" {
		t.Errorf("loaded %v %+v", err, c.OIDC.JellyfinNames)
	}
	for _, bad := range []string{
		"[oidc.jellyfin_names]\n\"emil\" = \"Emil\"\n\"EMIL\" = \"other\"\n",
		"[oidc.jellyfin_names]\n\"emil\" = \"\"\n",
	} {
		os.WriteFile(path, []byte(base+bad), 0o600)
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

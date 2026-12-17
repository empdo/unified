package config

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// The config file: the Startup settings, which unified reads when it starts
// and never writes.

const template = `# unified's config file: what unified needs to know before it starts.
# Everything else (the TMDB key, indexers, quality, seeding, sign-in ...) is
# set under Settings in the web UI and kept in unified's database. unified
# never changes this file; after editing it, restart unified.

# Database and saved .torrent files.
data_dir     = "%[1]s"
# Downloads and the library must be on the same filesystem for hardlinks
# to work; otherwise files are copied.
download_dir = "%[2]s/downloads"
movies_dir   = "%[2]s/movies"
tv_dir       = "%[2]s/tv"

# The BitTorrent port.
listen_port = 42069

# Bind all torrent traffic to this network interface, so it stops instead of
# leaking if the VPN drops. The Mullvad app on Linux uses "wg0-mullvad"; run
# "ip -br addr" while connected to see the name. Leave empty to not bind. The
# container's UNIFIED_VPN_INTERFACE does the same.
vpn_interface = ""

# A copy of the database is made once a day, and before an upgrade changes it,
# in the backups folder of data_dir. This many daily copies are kept; 0 turns
# backups off.
backup_keep = 7

# The history (what was added, grabbed, imported, failed...) is trimmed once a
# day of events older than this many days. 0 keeps it for good; otherwise at
# least 30.
history_days = 365

# A shell command (run with /bin/sh -c) for each file after it is imported, so
# other tools can act on it, e.g. set default audio and subtitle tracks. It gets
# UNIFIED_EVENT (import or upgrade), UNIFIED_PATH, UNIFIED_PREVIOUS_PATH,
# UNIFIED_MEDIA_TYPE (movie or show), UNIFIED_TITLE, UNIFIED_YEAR,
# UNIFIED_TMDB_ID, UNIFIED_SEASON, UNIFIED_EPISODE, UNIFIED_TVDB_SEASON,
# UNIFIED_TVDB_EPISODE, UNIFIED_EPISODE_TITLE, UNIFIED_RELEASE,
# UNIFIED_ORIGINAL_LANGUAGE and UNIFIED_PROFILE in its environment. It runs
# in the background, for at most 10 minutes. Only this file sets it, not the
# web UI, since it runs with unified's rights. Leave empty for none.
on_import_command = ""

# The web UI's password is set the first time the web UI is opened, and kept
# hashed in unified's database; "unified password" changes it from here.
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
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data := cmp.Or(os.Getenv("UNIFIED_DATA_DIR"), filepath.Join(home, "unified", "data"))
	media := cmp.Or(os.Getenv("UNIFIED_MEDIA_DIR"), filepath.Join(home, "unified"))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// O_EXCL: a file that is there, or appears meanwhile, is never replaced.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%s already exists", path)
		}
		return err
	}
	if _, err := fmt.Fprintf(f, template, data, media); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// File is the config file, as read when unified starts.
type File struct {
	Path string
	// Its settings, with the environment's overrides.
	Startup
	// The settings of the database it still holds, as an earlier version
	// kept them, by name: "tmdb_api_key", "[quality]", "[[indexer]]". Open
	// moves them into a database that has no settings yet, and otherwise
	// they are ignored.
	Leftover []string
	// The file as written, for the settings Open moves.
	text string
}

// ReadFile reads the config file at path, and applies the environment's
// overrides.
func ReadFile(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("no config at %s, run `unified init` first", path)
	}
	if err != nil {
		return nil, err
	}
	var c Startup
	md, err := toml.Decode(string(data), &c)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for key, set := range startupDefaults {
		if !md.IsDefined(key) {
			set(&c)
		}
	}
	if err := c.normalize(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	applyEnv(&c)
	f := &File{Path: path, Startup: c, text: string(data)}
	for _, k := range settingsKeys() {
		if md.IsDefined(k.key) {
			f.Leftover = append(f.Leftover, k.shown)
		}
	}
	return f, nil
}

// settingsKeys are the names Settings has at the top of a TOML document,
// as the key and as a person would look for it in the file: "[naming]" for
// a table, "[[indexer]]" for an array of them.
func settingsKeys() []struct{ key, shown string } {
	var keys []struct{ key, shown string }
	t := reflect.TypeFor[Settings]()
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
		if name == "" || name == "-" {
			continue
		}
		shown := name
		switch {
		case f.Type.Kind() == reflect.Struct:
			shown = "[" + name + "]"
		case f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.Struct:
			shown = "[[" + name + "]]"
		}
		keys = append(keys, struct{ key, shown string }{name, shown})
	}
	return keys
}

func (c *Startup) normalize() error {
	for _, p := range []*string{&c.DataDir, &c.DownloadDir, &c.MoviesDir, &c.TVDir} {
		if *p == "" {
			return fmt.Errorf("data_dir, download_dir, movies_dir and tv_dir must all be set")
		}
		*p = expandHome(*p)
	}
	if c.BackupKeep < 0 {
		return fmt.Errorf("backup_keep cannot be negative")
	}
	if c.HistoryDays != 0 && c.HistoryDays < MinHistoryDays {
		return fmt.Errorf("history_days is 0, to keep the history for good, or at least %d", MinHistoryDays)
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
	return nil
}

// The container sets these from its own settings.
var envOverrides = map[string]string{
	"password":          "UNIFIED_PASSWORD",
	"vpn_interface":     "UNIFIED_VPN_INTERFACE",
	"allow_no_password": "UNIFIED_ALLOW_NO_PASSWORD",
	"log_level":         "UNIFIED_LOG_LEVEL",
}

func applyEnv(c *Startup) {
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

// PasswordFrom says what sets the web UI's password at each start, which
// the web UI and `unified password` then cannot change: "UNIFIED_PASSWORD",
// "the config file", or "" for neither.
func (c *Startup) PasswordFrom() string {
	switch {
	case c.Password == "":
		return ""
	case FromEnv("password"):
		return envOverrides["password"]
	}
	return "the config file"
}

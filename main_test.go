package main

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unified/internal/config"
	"unified/internal/store"
)

// The built web UI is in the binary, where serve hands it to the server.
// Without a built UI, as in a fresh clone, serve has a page that says so;
// CI builds the UI first, so there it must be the app's.
func TestEmbedsUI(t *testing.T) {
	ui, err := webUI()
	if err != nil {
		t.Fatal(err)
	}
	index, err := fs.ReadFile(ui, "index.html")
	if err != nil {
		t.Fatalf("no index.html: %v", err)
	}
	if strings.Contains(string(index), "built without its web UI") && os.Getenv("CI") == "" {
		t.Skip("the web UI is not built (pnpm -C ui build)")
	}
	if !strings.Contains(string(index), `<div id="root">`) {
		t.Errorf("index.html is not the app's: %s", index)
	}
}

// openConfig writes a config file of body, after the folders, opens a
// database in dir and the config with its settings, as dispatch does.
func openConfig(t *testing.T, dir, body string) (string, *config.Live, *store.Store) {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	body = `data_dir = "` + dir + `/data"
download_dir = "` + dir + `/downloads"
movies_dir = "` + dir + `/movies"
tv_dir = "` + dir + `/tv"
` + body
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UNIFIED_CONFIG", path)
	t.Setenv("UNIFIED_PASSWORD", "")
	st, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	conf, err := config.Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	return path, conf, st
}

// A password set from the terminal keeps signing in with Jellyfin accounts;
// --none, for whoever is locked out, stops that too.
func TestPasswordCommandKeepsJellyfin(t *testing.T) {
	_, conf, st := openConfig(t, t.TempDir(), "")
	if err := st.SetWebLogin(store.WebLogin{Mode: store.LoginJellyfin}); err != nil {
		t.Fatal(err)
	}
	stdin = bufio.NewReader(strings.NewReader("a long password\na long password\n"))
	if err := cmdPassword(conf, st, nil); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.WebLogin(); l.Mode != store.LoginJellyfin || l.Hash == "" {
		t.Errorf("after setting a password: %+v", l)
	}
	if err := cmdPassword(conf, st, []string{"--none"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.WebLogin(); l.Mode != store.LoginNone || l.Hash != "" {
		t.Errorf("after --none: %+v", l)
	}
}

// OIDC signs in before the password, so whoever is locked out by it gets
// in again only with it turned off; beside Jellyfin accounts it stays. It
// is turned off in the database, where a running unified sees it at once,
// and the config file is left as it is.
func TestPasswordCommandTurnsOIDCOff(t *testing.T) {
	dir := t.TempDir()
	// As an earlier version kept it, in the file: the first start moves it.
	path, conf, st := openConfig(t, dir, `
# Sign in with Pocket ID.
[oidc]
issuer    = "https://id.example.com"
client_id = "unified"
users     = ["emil"]
`)
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A running server, with its own view of the settings.
	running, err := config.Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	oidcOn := func() bool {
		c, err := config.Load(path, st)
		if err != nil {
			t.Fatal(err)
		}
		return c.Get().OIDC.Enabled()
	}
	if !oidcOn() || !running.Get().OIDC.Enabled() {
		t.Fatal("OIDC from the config file did not move into the database")
	}

	// Beside Jellyfin accounts, a new password is a way in of its own.
	if err := st.SetWebLogin(store.WebLogin{Mode: store.LoginJellyfin}); err != nil {
		t.Fatal(err)
	}
	stdin = bufio.NewReader(strings.NewReader("a long password\na long password\n"))
	if err := cmdPassword(conf, st, nil); err != nil {
		t.Fatal(err)
	}
	if !oidcOn() {
		t.Error("a new password beside Jellyfin accounts turned OIDC off")
	}
	// --none stops Jellyfin accounts, and so OIDC too.
	if err := cmdPassword(conf, st, []string{"--none"}); err != nil {
		t.Fatal(err)
	}
	if oidcOn() {
		t.Error("OIDC still on after --none")
	}
	if err := running.Reload(); err != nil || running.Get().OIDC.Enabled() {
		t.Errorf("the running server still signs in with OIDC: %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != string(file) {
		t.Errorf("the config file was changed:\n%s", data)
	}
}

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

// A password set from the terminal keeps signing in with Jellyfin accounts;
// --none, for whoever is locked out, stops that too.
func TestPasswordCommandKeepsJellyfin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("UNIFIED_CONFIG", filepath.Join(dir, "missing.toml"))
	t.Setenv("UNIFIED_PASSWORD", "")
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetWebLogin(store.WebLogin{Mode: store.LoginJellyfin}); err != nil {
		t.Fatal(err)
	}
	stdin = bufio.NewReader(strings.NewReader("a long password\na long password\n"))
	if err := cmdPassword(st, nil); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.WebLogin(); l.Mode != store.LoginJellyfin || l.Hash == "" {
		t.Errorf("after setting a password: %+v", l)
	}
	if err := cmdPassword(st, []string{"--none"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.WebLogin(); l.Mode != store.LoginNone || l.Hash != "" {
		t.Errorf("after --none: %+v", l)
	}
}

// OIDC signs in before the password, so whoever is locked out by it gets
// in again only with it turned off; beside Jellyfin accounts it stays.
func TestPasswordCommandTurnsOIDCOff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := `data_dir = "` + dir + `/data"
download_dir = "` + dir + `/downloads"
movies_dir = "` + dir + `/movies"
tv_dir = "` + dir + `/tv"

# Sign in with Pocket ID.
[oidc]
issuer    = "https://id.example.com"
client_id = "unified"
users     = ["emil"]
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UNIFIED_CONFIG", path)
	t.Setenv("UNIFIED_PASSWORD", "")
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	oidcOn := func() bool {
		c, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return c.OIDC.Enabled()
	}

	// Beside Jellyfin accounts, a new password is a way in of its own.
	if err := st.SetWebLogin(store.WebLogin{Mode: store.LoginJellyfin}); err != nil {
		t.Fatal(err)
	}
	stdin = bufio.NewReader(strings.NewReader("a long password\na long password\n"))
	if err := cmdPassword(st, nil); err != nil {
		t.Fatal(err)
	}
	if !oidcOn() {
		t.Error("a new password beside Jellyfin accounts turned OIDC off")
	}
	// --none stops Jellyfin accounts, and so OIDC too.
	if err := cmdPassword(st, []string{"--none"}); err != nil {
		t.Fatal(err)
	}
	if oidcOn() {
		t.Error("OIDC still on after --none")
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "# Sign in with Pocket ID.") {
		t.Errorf("the config file lost its comments:\n%s", data)
	}
}

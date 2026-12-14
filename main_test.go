package main

import (
	"bufio"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"unified/internal/store"
)

// The built web UI is in the binary, where serve hands it to the server.
func TestEmbedsUI(t *testing.T) {
	ui, err := fs.Sub(uiFiles, "ui/dist")
	if err != nil {
		t.Fatal(err)
	}
	index, err := fs.ReadFile(ui, "index.html")
	if err != nil {
		t.Fatalf("no index.html: %v (build the UI with pnpm build first)", err)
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

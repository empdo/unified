package main

import (
	"io/fs"
	"strings"
	"testing"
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

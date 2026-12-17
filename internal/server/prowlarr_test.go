package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fakeProwlarr(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "pk" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/indexer":
			w.Write([]byte(`[{"id":7,"name":"Seven","enable":true,"protocol":"torrent"},{"id":8,"name":"News","enable":true,"protocol":"usenet"}]`))
		case "/api/v1/indexerstatus":
			w.Write([]byte(`[{"indexerId":7,"disabledTill":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProwlarrSettingsAndSync(t *testing.T) {
	s, h := newTestServer(t, "")
	p := fakeProwlarr(t)
	body := `{"quality":{"resolutions":["1080p"]},"prowlarrUrl":"` + p.URL + `/","prowlarrApiKey":" pk ",` +
		`"indexers":[{"name":"By hand","url":"http://x/1/api","apiKey":"k","timeoutSeconds":0,"seedRatio":null,"minSeedHours":null,"prowlarrId":0,"pausedUntil":""}]}`
	// Testing the connection, wrong key and right one.
	var check prowlarrTestResult
	json.Unmarshal(do(h, "POST", "/api/prowlarr/test", `{"url":"`+p.URL+`","apiKey":"nope"}`, "").Body.Bytes(), &check)
	if check.OK || !strings.Contains(check.Error, "did not accept the API key") {
		t.Errorf("wrong key: %+v", check)
	}
	json.Unmarshal(do(h, "POST", "/api/prowlarr/test", `{"url":"`+p.URL+`","apiKey":"pk"}`, "").Body.Bytes(), &check)
	if !check.OK || check.Indexers != 1 {
		t.Errorf("right key: %+v", check)
	}
	// Syncing before there is a connection says so.
	if w := do(h, "POST", "/api/prowlarr/sync", "", ""); w.Code != 400 {
		t.Errorf("sync without a connection: %d", w.Code)
	}
	if w := do(h, "PUT", "/api/settings", body, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if c := s.conf.Get(); c.ProwlarrURL != p.URL || c.ProwlarrAPIKey != "pk" {
		t.Fatalf("saved connection = %q %q", c.ProwlarrURL, c.ProwlarrAPIKey)
	}
	var sync prowlarrSyncResult
	webSync := do(h, "POST", "/api/prowlarr/sync", "", "")
	json.Unmarshal(webSync.Body.Bytes(), &sync)
	// The save started a sync of its own, which may have got there first.
	var got settingsResponse
	json.Unmarshal(do(h, "GET", "/api/settings", "", "").Body.Bytes(), &got)
	if got.ProwlarrURL != p.URL || got.ProwlarrAPIKey != "pk" || got.Prowlarr.Error != "" || got.Prowlarr.SyncedAt == "" {
		t.Errorf("settings read back: %+v", got)
	}
	if len(got.Indexers) != 2 || got.Indexers[0].Name != "By hand" || got.Indexers[1].Name != "Seven" || got.Indexers[1].ProwlarrID != 7 || got.Indexers[1].PausedUntil == "" {
		t.Fatalf("indexers: %+v", got.Indexers)
	}

	// A save cannot change a linked indexer's address or key, but its name
	// and own settings; nor can an old page bring back one that is gone.
	save := `{"quality":{"resolutions":["1080p"]},"indexers":[` +
		`{"name":"By hand","url":"http://x/1/api","apiKey":"k","timeoutSeconds":0,"seedRatio":null,"minSeedHours":null,"prowlarrId":0,"pausedUntil":""},` +
		`{"name":"Mine","url":"http://evil/","apiKey":"stolen","timeoutSeconds":20,"seedRatio":2,"minSeedHours":null,"prowlarrId":7,"pausedUntil":""},` +
		`{"name":"Gone","url":"http://x/","apiKey":"","timeoutSeconds":0,"seedRatio":null,"minSeedHours":null,"prowlarrId":99,"pausedUntil":""}]}`
	if w := do(h, "PUT", "/api/settings", save, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	c := s.conf.Get()
	if len(c.Indexers) != 2 {
		t.Fatalf("indexers: %+v", c.Indexers)
	}
	ix := c.Indexers[1]
	if ix.Name != "Mine" || ix.URL != p.URL+"/7/api" || ix.APIKey != "pk" || ix.TimeoutSeconds != 20 || ix.SeedRatio == nil || *ix.SeedRatio != 2 || ix.ProwlarrID != 7 {
		t.Errorf("linked indexer = %+v", ix)
	}
	// Its key is the connection's and not stored with it.
	if raw := s.conf.Get(); raw.ProwlarrAPIKey != "pk" {
		t.Errorf("key: %q", raw.ProwlarrAPIKey)
	}
	// A save that leaves the connection out keeps it.
	if w := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p"]}}`, ""); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if c := s.conf.Get(); c.ProwlarrURL != p.URL || c.ProwlarrAPIKey != "pk" {
		t.Errorf("connection after a save without it: %q %q", c.ProwlarrURL, c.ProwlarrAPIKey)
	}
	if w := do(h, "PUT", "/api/settings", `{"quality":{"resolutions":["1080p"]},"prowlarrUrl":"prowlarr:9696"}`, ""); w.Code != 400 {
		t.Errorf("address without a scheme: %d", w.Code)
	}
	// Taking the connection away keeps the indexers, as ones added by hand.
	do(h, "POST", "/api/prowlarr/sync", "", "") // a save with no indexers had removed them
	save = strings.Replace(save, `"prowlarrId":99`, `"prowlarrId":0`, 1)
	save = strings.Replace(save, `"quality"`, `"prowlarrUrl":"","quality"`, 1)
	save = strings.Replace(save, `"name":"Gone","url":"http://x/"`, `"name":"Gone","url":"http://x/"`, 1)
	if w := do(h, "PUT", "/api/settings", save, ""); w.Code != 204 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	c = s.conf.Get()
	if len(c.Indexers) != 3 || c.Indexers[1].ProwlarrID != 0 || c.Indexers[1].APIKey != "pk" || c.Indexers[1].URL != p.URL+"/7/api" {
		t.Errorf("after taking the connection away: %+v", c.Indexers)
	}
}

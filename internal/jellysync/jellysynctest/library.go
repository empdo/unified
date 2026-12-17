// Package jellysynctest stands in for a Jellyfin server, for tests of what
// tells it about changed files.
package jellysynctest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Library has a movie library at /data/movies and records what it is told:
// Updated are the folders it was told changed, Refreshes the full scans, and
// Got has a value for each telling, which Wait waits for.
type Library struct {
	Mu        sync.Mutex
	Updated   []string
	Refreshes int
	Got       chan struct{}
}

// New starts a Jellyfin that accepts the API key "jfkey" and returns it with
// its address.
func New(t *testing.T) (*Library, string) {
	f := &Library{Got: make(chan struct{}, 10)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), `Token="jfkey"`) {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /System/Info":
			w.Write([]byte(`{"ServerName":"home","Version":"10.11.0"}`))
		case "GET /Library/VirtualFolders":
			w.Write([]byte(`[{"Name":"Movies","CollectionType":"movies","Locations":["/data/movies"]}]`))
		case "POST /Library/Media/Updated":
			var body struct {
				Updates []struct{ Path, UpdateType string }
			}
			json.NewDecoder(r.Body).Decode(&body)
			f.Mu.Lock()
			for _, u := range body.Updates {
				f.Updated = append(f.Updated, u.Path)
			}
			f.Mu.Unlock()
			w.WriteHeader(204)
			f.Got <- struct{}{}
		case "POST /Library/Refresh":
			f.Mu.Lock()
			f.Refreshes++
			f.Mu.Unlock()
			w.WriteHeader(204)
			f.Got <- struct{}{}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// Wait waits for Jellyfin to be told something, and fails the test when it
// is not.
func (f *Library) Wait(t *testing.T) {
	t.Helper()
	select {
	case <-f.Got:
	case <-time.After(5 * time.Second):
		t.Fatal("Jellyfin was not told")
	}
}

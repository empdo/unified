package prowlarr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const key = "secret-key-123"

func fake(t *testing.T) *httptest.Server {
	t.Helper()
	till := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/indexer", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":1,"name":"Alpha","enable":true,"protocol":"torrent","priority":25},
			{"id":2,"name":"News","enable":true,"protocol":"usenet"},
			{"id":3,"name":"Off","enable":false,"protocol":"torrent"}]`))
	})
	mux.HandleFunc("/api/v1/indexerstatus", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":1,"indexerId":1,"disabledTill":"` + till + `"},{"id":2,"indexerId":3,"disabledTill":"` + past + `"},{"id":3,"indexerId":2}]`))
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != key {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"Unauthorized"}`))
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestIndexersAndPaused(t *testing.T) {
	srv := fake(t)
	c := New(srv.URL+"/", key)
	ixs, err := c.Indexers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ixs) != 3 || ixs[0].Name != "Alpha" || !ixs[0].Torrent() || ixs[1].Torrent() || ixs[2].Enable {
		t.Fatalf("indexers = %+v", ixs)
	}
	paused, err := c.Paused(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(paused) != 1 || paused[1].IsZero() {
		t.Fatalf("paused = %v: want only indexer 1, whose pause is still on", paused)
	}
}

func TestWrongKey(t *testing.T) {
	srv := fake(t)
	_, err := New(srv.URL, "nope").Indexers(context.Background())
	if err == nil || !strings.Contains(err.Error(), "did not accept the API key") {
		t.Fatalf("err = %v", err)
	}
}

func TestErrorsNeverShowTheKey(t *testing.T) {
	srv := fake(t)
	srv.Close()
	_, err := New(srv.URL+"?apikey="+key, key).Indexers(context.Background())
	if err == nil || strings.Contains(err.Error(), key) {
		t.Fatalf("err = %v", err)
	}
}

func TestNotProwlarr(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>")) }))
	defer srv.Close()
	if _, err := New(srv.URL, key).Indexers(context.Background()); err == nil || !strings.Contains(err.Error(), "not as Prowlarr's API") {
		t.Fatalf("err = %v", err)
	}
	if _, err := New("", key).Indexers(context.Background()); err == nil {
		t.Fatal("empty address accepted")
	}
	if _, err := New("prowlarr:9696", key).Indexers(context.Background()); err == nil {
		t.Fatal("address without a scheme accepted")
	}
}

func TestSameURL(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"http://prowlarr:9696/3/api", "http://prowlarr:9696/3/api/", true},
		{"HTTP://Prowlarr:9696/3/api", "http://prowlarr:9696/3/api", true},
		{"http://prowlarr/3/api", "http://prowlarr:80/3/api", true},
		{"https://p/3/api", "https://p:443/3/api", true},
		{"http://prowlarr:9696/3/api?apikey=x", "http://prowlarr:9696/3/api", true},
		{"http://prowlarr:9696/3/api", "http://prowlarr:9697/3/api", false},
		{"http://prowlarr:9696/3/api", "https://prowlarr:9696/3/api", false},
		{"http://prowlarr:9696/3/api", "http://prowlarr:9696/4/api", false},
		{"http://prowlarr:9696/3/api", "http://other:9696/3/api", false},
	} {
		if got := SameURL(c.a, c.b); got != c.want {
			t.Errorf("SameURL(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

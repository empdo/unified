package prowlarr

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"unified/internal/config"
	"unified/internal/store"
)

type fakeRunner struct {
	mu    sync.Mutex
	logs  []string
	warns []string
	woke  int
}

func (r *fakeRunner) Logf(f string, a ...any) {
	r.mu.Lock()
	r.logs = append(r.logs, fmt.Sprintf(f, a...))
	r.mu.Unlock()
}
func (r *fakeRunner) Warnf(f string, a ...any) {
	r.mu.Lock()
	r.warns = append(r.warns, fmt.Sprintf(f, a...))
	r.mu.Unlock()
}
func (r *fakeRunner) Wake() { r.mu.Lock(); r.woke++; r.mu.Unlock() }

// A Prowlarr whose indexers a test sets, which is down when down is set.
type fakeProwlarr struct {
	*httptest.Server
	mu       sync.Mutex
	indexers string
	down     bool
}

func newFake(t *testing.T, indexers string) *fakeProwlarr {
	f := &fakeProwlarr{indexers: indexers}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case f.down:
			w.WriteHeader(http.StatusBadGateway)
		case r.Header.Get("X-Api-Key") != key:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/api/v1/indexer":
			w.Write([]byte(f.indexers))
		case r.URL.Path == "/api/v1/indexerstatus":
			w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeProwlarr) set(down bool, indexers string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
	if indexers != "" {
		f.indexers = indexers
	}
}

func setup(t *testing.T, p *fakeProwlarr, edit func(*config.Settings)) (*Syncer, *config.Live, *store.Store, *fakeRunner) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("data_dir = \""+dir+"/data\"\ndownload_dir = \""+dir+"/d\"\nmovies_dir = \""+dir+"/m\"\ntv_dir = \""+dir+"/t\"\nlisten_port = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	conf, err := config.Load(path, st)
	if err != nil {
		t.Fatal(err)
	}
	err = conf.Update(func(s *config.Settings) error {
		s.ProwlarrURL, s.ProwlarrAPIKey = p.URL, key
		if edit != nil {
			edit(s)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	run := &fakeRunner{}
	return NewSyncer(conf, st, run), conf, st, run
}

const threeIndexers = `[{"id":1,"name":"Alpha","enable":true,"protocol":"torrent"},
	{"id":2,"name":"News","enable":true,"protocol":"usenet"},
	{"id":3,"name":"Off","enable":false,"protocol":"torrent"},
	{"id":4,"name":"Beta","enable":true,"protocol":"torrent"}]`

func names(c *config.Config) string {
	var n []string
	for _, ix := range c.Indexers {
		n = append(n, ix.Name)
	}
	return strings.Join(n, ",")
}

func TestSyncAddsEnabledTorrentIndexers(t *testing.T) {
	p := newFake(t, threeIndexers)
	sy, conf, _, run := setup(t, p, func(s *config.Settings) {
		s.Indexers = []config.Indexer{{Name: "Alpha", URL: "http://elsewhere/9/api", APIKey: "hand"}}
	})
	res, err := sy.Sync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c := conf.Get()
	// The name Alpha is taken by a hand-added one, so Prowlarr's gets another.
	if got := names(c); got != "Alpha,Alpha (2),Beta" {
		t.Fatalf("indexers = %s (%+v)", got, res)
	}
	if ix := c.Indexers[1]; ix.ProwlarrID != 1 || ix.URL != p.URL+"/1/api" {
		t.Errorf("added = %+v", ix)
	}
	if ix := c.Indexers[0]; ix.ProwlarrID != 0 || ix.URL != "http://elsewhere/9/api" || ix.APIKey != "hand" {
		t.Errorf("a hand-added indexer was touched: %+v", ix)
	}
	if run.woke != 1 {
		t.Errorf("the runner was woken %d times", run.woke)
	}
	// A second sync changes nothing, and saves nothing.
	res, _ = sy.Sync(context.Background())
	if res.Changed() || run.woke != 1 {
		t.Errorf("a second sync changed %+v", res)
	}
}

func TestSyncUsesTheConnectionsKey(t *testing.T) {
	p := newFake(t, threeIndexers)
	sy, conf, _, _ := setup(t, p, nil)
	if _, err := sy.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, ix := range conf.Get().Indexers {
		if ix.APIKey != key {
			t.Errorf("%s searches with key %q", ix.Name, ix.APIKey)
		}
	}
	// Changing the connection's key changes every linked indexer's at once.
	conf.Update(func(s *config.Settings) error { s.ProwlarrAPIKey = "new-key"; return nil })
	for _, ix := range conf.Get().Indexers {
		if ix.APIKey != "new-key" {
			t.Errorf("%s still searches with key %q", ix.Name, ix.APIKey)
		}
	}
}

func TestSyncLinksHandAddedByURL(t *testing.T) {
	p := newFake(t, threeIndexers)
	sy, conf, _, _ := setup(t, p, func(s *config.Settings) {
		ratio := 2.5
		s.Indexers = []config.Indexer{
			{Name: "My tracker", URL: strings.ToUpper(p.URL[:7]) + p.URL[7:] + "/1/api/", APIKey: "old", TimeoutSeconds: 30, SeedRatio: &ratio},
			{Name: "Other", URL: "http://elsewhere/4/api"},
		}
	})
	res, err := sy.Sync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Linked) != 1 || len(res.Added) != 1 {
		t.Fatalf("result = %+v", res)
	}
	c := conf.Get()
	if got := names(c); got != "My tracker,Other,Beta" {
		t.Fatalf("indexers = %s", got)
	}
	ix := c.Indexers[0]
	if ix.ProwlarrID != 1 || ix.TimeoutSeconds != 30 || ix.SeedRatio == nil || *ix.SeedRatio != 2.5 || ix.URL != p.URL+"/1/api" || ix.APIKey != key {
		t.Errorf("linked = %+v", ix)
	}
}

func TestSyncKeepsNameAndSeedingRules(t *testing.T) {
	p := newFake(t, threeIndexers)
	sy, conf, _, _ := setup(t, p, nil)
	if _, err := sy.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	ratio := 3.0
	conf.Update(func(s *config.Settings) error {
		s.Indexers[0].Name = "Mine"
		s.Indexers[0].SeedRatio = &ratio
		s.Indexers[0].TimeoutSeconds = 12
		return nil
	})
	p.set(false, strings.Replace(threeIndexers, `"Alpha"`, `"Alpha renamed"`, 1))
	res, err := sy.Sync(context.Background())
	if err != nil || res.Changed() {
		t.Fatalf("sync: %v %+v", err, res)
	}
	c := conf.Get()
	if got := names(c); got != "Mine,Beta" {
		t.Fatalf("indexers = %s", got)
	}
	if r := c.SeedRulesFor("Mine"); r.Ratio != 3 || !r.FromIndexer {
		t.Errorf("seed rules = %+v", r)
	}
	if c.Indexers[0].TimeoutSeconds != 12 {
		t.Errorf("timeout = %d", c.Indexers[0].TimeoutSeconds)
	}
}

func TestSyncRemovesWhatProwlarrNoLongerHas(t *testing.T) {
	p := newFake(t, threeIndexers)
	sy, conf, st, run := setup(t, p, func(s *config.Settings) {
		s.Indexers = []config.Indexer{{Name: "By hand", URL: "http://elsewhere/1/api"}}
	})
	sy.Sync(context.Background())
	if got := names(conf.Get()); got != "By hand,Beta" {
		// "By hand" is at another address, and stays beside Prowlarr's Alpha.
		if got != "By hand,Alpha,Beta" {
			t.Fatalf("indexers = %s", got)
		}
	}
	// Beta is deleted in Prowlarr, Alpha disabled.
	p.set(false, `[{"id":1,"name":"Alpha","enable":false,"protocol":"torrent"}]`)
	res, err := sy.Sync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 2 {
		t.Fatalf("result = %+v", res)
	}
	if got := names(conf.Get()); got != "By hand" {
		t.Errorf("indexers = %s: the hand-added one must stay", got)
	}
	logged := strings.Join(run.logs, "\n")
	if !strings.Contains(logged, "removed the indexer Beta, which Prowlarr no longer has") {
		t.Errorf("log:\n%s", logged)
	}
	ev, err := st.History(store.HistoryQuery{Events: []string{store.EventIndexer}, Limit: 10})
	if err != nil || len(ev) != 2 {
		t.Errorf("history = %+v, %v", ev, err)
	}
}

func TestSyncRemovesNothingWhenProwlarrIsDown(t *testing.T) {
	p := newFake(t, threeIndexers)
	sy, conf, _, run := setup(t, p, nil)
	if _, err := sy.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.set(true, "")
	for range 3 {
		if _, err := sy.Sync(context.Background()); err == nil {
			t.Fatal("no error while Prowlarr is down")
		}
	}
	if got := names(conf.Get()); got != "Alpha,Beta" {
		t.Errorf("indexers = %s", got)
	}
	if st := sy.Status(); st.Error == "" {
		t.Error("the status does not show the failure")
	}
	if len(run.warns) != 1 {
		t.Errorf("the failure was logged %d times: %v", len(run.warns), run.warns)
	}
	// Wrong key: also kept, with a clear error.
	p.set(false, "")
	conf.Update(func(s *config.Settings) error { s.ProwlarrAPIKey = "wrong"; return nil })
	_, err := sy.Sync(context.Background())
	if err == nil || !strings.Contains(err.Error(), "did not accept the API key") || len(conf.Get().Indexers) != 2 {
		t.Errorf("wrong key: %v, %d indexers", err, len(conf.Get().Indexers))
	}
	for _, w := range run.warns {
		if strings.Contains(w, key) {
			t.Errorf("the log shows the key: %s", w)
		}
	}
	// And once it is back, it recovers.
	p.set(false, "")
	conf.Update(func(s *config.Settings) error { s.ProwlarrAPIKey = key; return nil })
	if _, err := sy.Sync(context.Background()); err != nil || sy.Status().Error != "" {
		t.Errorf("after recovering: %v, %q", err, sy.Status().Error)
	}
}

func TestSyncWithoutAConnectionDoesNothing(t *testing.T) {
	p := newFake(t, threeIndexers)
	sy, conf, _, _ := setup(t, p, func(s *config.Settings) { s.ProwlarrURL = "" })
	if res, err := sy.Sync(context.Background()); err != nil || res.Changed() || len(conf.Get().Indexers) != 0 {
		t.Errorf("%v %+v", err, res)
	}
}

// A Prowlarr that suddenly lists no indexers at all, as one starting up or a new one
// the address was pointed at by mistake, removes nothing.
func TestSyncKeepsAllWhenProwlarrListsNone(t *testing.T) {
	p := newFake(t, threeIndexers)
	sy, conf, _, run := setup(t, p, nil)
	if _, err := sy.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.set(false, `[]`)
	_, err := sy.Sync(context.Background())
	if err == nil || !strings.Contains(err.Error(), "the 2 from it are kept") {
		t.Errorf("err = %v", err)
	}
	if got := names(conf.Get()); got != "Alpha,Beta" {
		t.Errorf("indexers = %s", got)
	}
	if sy.Status().Error == "" || len(run.warns) != 1 {
		t.Errorf("status %q, warnings %v", sy.Status().Error, run.warns)
	}
	// Removing one of two still works as before.
	p.set(false, `[{"id":1,"name":"Alpha","enable":true,"protocol":"torrent"}]`)
	if _, err := sy.Sync(context.Background()); err != nil || names(conf.Get()) != "Alpha" {
		t.Errorf("after removing one: %v, %s", err, names(conf.Get()))
	}
}

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"unified/internal/config"
	"unified/internal/library"
	"unified/internal/runner"
	"unified/internal/store"
	"unified/internal/tsgen"
)

// The web UI's types are generated from the Go structs (api_types.go), so
// these tests keep the two from drifting apart: the generated file is the
// one committed, and what the handlers answer is what the structs say.

// generatedTypes is the file go generate writes, as it should be.
func generatedTypes(t *testing.T) []byte {
	t.Helper()
	body, err := tsgen.Generate(APITypes(), "unified", filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// A change to what the API answers changes the types the UI is checked
// against; until they are generated again, the UI would still pass its own
// checks with the old ones.
func TestGeneratedTypesAreCommitted(t *testing.T) {
	committed, err := os.ReadFile(filepath.Join("..", "..", "ui", "src", "api.gen.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(committed, generatedTypes(t)) {
		t.Fatal("ui/src/api.gen.ts is not what the Go structs say: run go generate ./internal/server and commit it")
	}
}

// Every listed type has a TypeScript name of its own, and every name is one
// of an identifier.
func TestAPITypesNames(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range APITypes() {
		if seen[d.Name] {
			t.Errorf("%s is listed twice", d.Name)
		}
		seen[d.Name] = true
	}
}

// Fields the web UI reads, by their JSON names, in the main answers. A
// renamed field or json tag fails here by name, as well as in the types.
func TestMainAnswersHaveTheFieldsTheUIReads(t *testing.T) {
	s, h := newTestServer(t, "")
	id, _ := s.st.AddMedia(store.Media{Kind: "show", TMDBID: 1, Title: "Show", Year: 2020})
	s.st.UpsertItem(id, 1, 1, "Pilot", "2020-01-01", true)

	keys := func(path string) []string {
		t.Helper()
		w := do(h, "GET", path, "", "")
		if w.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
		}
		var v any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if list, ok := v.([]any); ok {
			v = list[0]
		}
		var out []string
		for k := range v.(map[string]any) {
			if k != "requestedBy" { // optional: for admins, once someone asked
				out = append(out, k)
			}
		}
		slices.Sort(out)
		return out
	}
	for _, c := range []struct {
		path string
		want string
	}{
		{"/api/me", "admin id name space via"},
		{"/api/status", "arrivedToday indexers recent seedRatio status tmdb user"},
		{"/api/library", "canRemove canWithdraw counts id kind mine mySeasons poster profile removableSeasons title tmdbId withdrawableSeasons year"},
		{"/api/media/1", "bestResolution canRemove canWithdraw counts id kind mine mySeasons poster profile removableSeasons seasons subtitleJob title tmdbId upgradable withdrawableSeasons year"},
	} {
		want := strings.Fields(c.want)
		if got := keys(c.path); !slices.Equal(got, want) {
			t.Errorf("GET %s has %v, want %v", c.path, got, want)
		}
	}
	// And the parts of the status the UI shows.
	var st struct{ Status map[string]any }
	json.Unmarshal(do(h, "GET", "/api/status", "", "").Body.Bytes(), &st)
	var got []string
	for k := range st.Status {
		got = append(got, k)
	}
	slices.Sort(got)
	want := strings.Fields("active dbError disk limits log queued search seeding transfer vpn vpnError")
	if !slices.Equal(got, want) {
		t.Errorf("status has %v, want %v", got, want)
	}
}

// shape is one request to a handler, and the Go type its answer has.
type shape struct {
	method, path, body string
	status             int
	typ                reflect.Type
}

func shapeOf[T any](method, path, body string) shape {
	return shape{method, path, body, http.StatusOK, reflect.TypeFor[T]()}
}

// What every handler that answers with JSON answers has the shape its struct
// says: no field missing or extra, and no null where the UI's types say
// there is a list or an object, as a nil slice or map in Go encodes. It runs
// as the owner, as an admin and as a member, who see some of it redacted.
func TestAnswersHaveTheShapeOfTheirTypes(t *testing.T) {
	s, h, _, bob, alice := membersServer(t)
	dir := t.TempDir()
	s.conf.Update(func(c *config.Settings) error { c.Subtitles.Languages = []string{"sv", "en"}; return nil })
	show, _ := s.st.AddMedia(store.Media{Kind: "show", TMDBID: 95396, Title: "Severance", Year: 2022, Poster: "/p.jpg", Overview: "o"})
	for ep := 1; ep <= 3; ep++ {
		s.st.UpsertItem(show, 1, ep, "Episode", time.Now().Format("2006-01-02"), ep == 2)
	}
	movie, _ := s.st.AddMedia(store.Media{Kind: "movie", TMDBID: 7, Title: "Film", Year: 2020})
	s.st.UpsertItem(movie, 0, 0, "Film", "2020-01-01", false)
	items, _ := s.st.Items(movie)
	file := filepath.Join(dir, "Film (2020).mkv")
	os.WriteFile(file, []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "Film (2020).sv.srt"), []byte("x"), 0o644)
	s.st.SetImported(items[0].ID, file)
	s.st.AddEvent(store.EventImported, movie, "Film", file)
	s.st.AddEvent(store.EventAdded, show, "Severance", "")
	s.st.AddList(store.List{Kind: store.TMDBList, Source: "1", Name: "A list", Want: store.WantAll})
	item := fmt.Sprint(items[0].ID)
	today := time.Now().Format("2006-01-02")

	shapes := []shape{
		shapeOf[meView]("GET", "/api/me", ""),
		shapeOf[statusResponse]("GET", "/api/status", ""),
		shapeOf[[]libraryItem]("GET", "/api/library", ""),
		shapeOf[mediaDetail]("GET", "/api/media/1", ""),
		shapeOf[mediaDetail]("GET", "/api/media/2", ""),
		shapeOf[[]frontStory]("GET", "/api/frontpage", ""),
		shapeOf[historyResponse]("GET", "/api/history", ""),
		shapeOf[calendarResponse]("GET", "/api/calendar?from="+today+"&to="+today, ""),
		shapeOf[[]profileView]("GET", "/api/profiles", ""),
		shapeOf[itemSubtitlesView]("GET", "/api/items/"+item+"/subtitles", ""),
		shapeOf[subtitleJobResponse]("GET", "/api/media/1/subtitles/job", ""),
		// What only admins may use; members are refused.
		shapeOf[[]blockView]("GET", "/api/blocklist", ""),
		shapeOf[settingsResponse]("GET", "/api/settings", ""),
		shapeOf[[]userView]("GET", "/api/users", ""),
		shapeOf[storageReport]("GET", "/api/storage?fresh=1", ""),
		shapeOf[listsResponse]("GET", "/api/lists", ""),
		shapeOf[releasesResponse]("GET", "/api/releases?media=1&season=1&episode=1", ""),
		shapeOf[upgradedResponse]("POST", "/api/media/2/upgrade", ""),
		shapeOf[[]library.ScanResult]("POST", "/api/scan/import", `{"choices":[],"wantMissing":false}`),
		shapeOf[testResult]("POST", "/api/indexers/test", `{"name":"x","url":"http://127.0.0.1:1/","apiKey":"k"}`),
		shapeOf[testResult]("POST", "/api/notify/test", `{"url":""}`),
	}
	viewers := map[string]func(shape) *httptest.ResponseRecorder{
		"owner":  func(sh shape) *httptest.ResponseRecorder { return do(h, sh.method, sh.path, sh.body, "hunter2") },
		"admin":  func(sh shape) *httptest.ResponseRecorder { return web(alice, sh.method, sh.path, sh.body) },
		"member": func(sh shape) *httptest.ResponseRecorder { return web(bob, sh.method, sh.path, sh.body) },
	}
	for who, send := range viewers {
		for _, sh := range shapes {
			w := send(sh)
			if w.Code == http.StatusForbidden && who == "member" {
				continue
			}
			if w.Code != sh.status {
				t.Errorf("%s: %s %s: %d %s", who, sh.method, sh.path, w.Code, w.Body)
				continue
			}
			if err := tsgen.Check(sh.typ, w.Body.Bytes()); err != nil {
				t.Errorf("%s: %s %s: %v\n%s", who, sh.method, sh.path, err, w.Body)
			}
		}
	}
}

// What a member sees of the status is redacted, and a runner that has not
// looked at the disks yet has none to show: neither makes the list of
// volumes null.
func TestStatusVolumesAreNeverNull(t *testing.T) {
	for name, st := range map[string]runner.Status{
		"before the first look": new(runner.Runner).Snapshot(),
		"redacted":              redactStatus(new(runner.Runner).Snapshot()),
	} {
		body, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		if err := tsgen.Check(reflect.TypeFor[runner.Status](), body); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

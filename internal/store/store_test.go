package store

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestHistory(t *testing.T) {
	st := open(t)
	for _, e := range []string{EventAdded, EventGrabbed, EventImported} {
		if err := st.AddEvent(e, 1, "Film (2020)", e+" detail"); err != nil {
			t.Fatal(err)
		}
	}
	st.AddEvent(EventAdded, 2, "Other", "")

	all, err := st.History(HistoryQuery{Limit: 10})
	if err != nil || len(all) != 4 || all[0].Title != "Other" {
		t.Fatalf("all: %+v, %v", all, err)
	}
	film, _ := st.History(HistoryQuery{MediaID: 1, Events: []string{EventGrabbed, EventImported}, Limit: 10})
	if len(film) != 2 || film[0].Event != EventImported || film[1].Event != EventGrabbed {
		t.Errorf("filtered: %+v", film)
	}
	older, _ := st.History(HistoryQuery{Before: all[1].ID, Limit: 1})
	if len(older) != 1 || older[0].ID != all[2].ID {
		t.Errorf("paging: %+v", older)
	}
}

func TestCounters(t *testing.T) {
	st := open(t)
	st.AddCounters(map[string]int64{TotalDownloaded: 100, TotalUploaded: 5})
	st.AddCounters(map[string]int64{TotalDownloaded: 50})
	if d, u := st.Counter(TotalDownloaded), st.Counter(TotalUploaded); d != 150 || u != 5 {
		t.Errorf("got %d, %d", d, u)
	}
}

func TestSeeding(t *testing.T) {
	st := open(t)
	id, _ := st.AddMedia(Media{Kind: "movie", TMDBID: 1, Title: "Film", Year: 2020})
	st.UpsertItem(id, 0, 0, "Film", "", true)
	items, _ := st.Items(id)
	dl, err := st.CreateDownload("abc", "Film.2020.1080p", "magnet:?xt=urn:btih:abc", []int64{items[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	st.SetImported(items[0].ID, "/movies/Film (2020)/Film (2020).mkv")
	st.FinishDownload(dl.ID)
	st.SetSeeding(dl.ID, true)
	st.SetTransferred(dl.ID, 1000, 250)
	st.SetSource(dl.ID, "/data/torrents/abc.torrent")

	seeds, err := st.SeedingDownloads()
	if err != nil || len(seeds) != 1 {
		t.Fatalf("seeds: %+v, %v", seeds, err)
	}
	s := seeds[0]
	if s.Downloaded != 1000 || s.Uploaded != 250 || s.Source != "/data/torrents/abc.torrent" || s.FinishedAt.IsZero() {
		t.Errorf("seed: %+v", s)
	}
	if got := st.DownloadMedia(dl.ID); got != id {
		t.Errorf("DownloadMedia = %d, want %d", got, id)
	}
	st.SetSeeding(dl.ID, false)
	if seeds, _ := st.SeedingDownloads(); len(seeds) != 0 {
		t.Errorf("still seeding: %+v", seeds)
	}
}

func TestRecentInactive(t *testing.T) {
	st := open(t)
	var ids []int64
	for i := range 5 {
		dl, err := st.CreateDownload(fmt.Sprint("hash", i), fmt.Sprint("Release ", i), fmt.Sprint("magnet:?xt=urn:btih:", i), nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, dl.ID)
	}
	st.FinishDownload(ids[0])
	st.FailDownload(ids[1], "no peers", time.Time{})
	st.FinishDownload(ids[2])
	st.FinishDownload(ids[3])
	// ids[4] is still downloading.

	got, err := st.RecentInactive(3)
	if err != nil || len(got) != 3 || got[0].ID != ids[3] || got[1].ID != ids[2] || got[2].ID != ids[1] {
		t.Fatalf("latest three: %+v, %v", got, err)
	}
	all, _ := st.RecentInactive(20)
	if len(all) != 4 || all[3].ID != ids[0] {
		t.Errorf("all inactive: %+v", all)
	}

	fin, err := st.FinishedSince(time.Now().Add(-time.Hour))
	if err != nil || len(fin) != 3 || fin[0].ID != ids[0] {
		t.Errorf("finished since: %+v, %v", fin, err)
	}
	if later, _ := st.FinishedSince(time.Now().Add(72 * time.Hour)); len(later) != 0 {
		t.Errorf("finished in the future: %+v", later)
	}
}

func TestListSeen(t *testing.T) {
	st := open(t)
	id, err := st.AddList(List{Kind: TraktWatchlist, Source: "someone", Name: "someone's watchlist", Want: WantAll})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddList(List{Kind: TraktWatchlist, Source: "someone", Want: WantAll}); err == nil {
		t.Error("the same list was added twice")
	}
	seen := func(kind string) bool {
		t.Helper()
		ok, err := st.Seen(id, kind, 7)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	st.MarkSeen(id, "movie", 7)
	if !seen("movie") || seen("show") {
		t.Error("seen is wrong")
	}
	st.RemoveList(id)
	if seen("movie") {
		t.Error("seen entries outlived their list")
	}
}

func TestLastEvents(t *testing.T) {
	st := open(t)
	st.AddEvent(EventImported, 1, "Film", "")
	st.AddEvent(EventImported, 1, "Film", "")
	st.AddEvent(EventGrabbed, 2, "Other", "")
	got, err := st.LastEvents(EventImported, time.Now().Add(-time.Hour))
	if err != nil || len(got) != 1 || got[1].IsZero() {
		t.Errorf("got %v, %v", got, err)
	}
	if got, _ := st.LastEvents(EventImported, time.Now().Add(time.Hour)); len(got) != 0 {
		t.Errorf("events from the future: %v", got)
	}
}

func TestWantUpgrade(t *testing.T) {
	s := open(t)
	id, _ := s.AddMedia(Media{Kind: "show", TMDBID: 1, Title: "Show"})
	s.UpsertItem(id, 1, 1, "", "", true)
	s.UpsertItem(id, 1, 2, "", "", true)
	items, _ := s.Items(id)
	s.SetImported(items[0].ID, "/tv/Show/S01E01.mkv")

	if err := s.WantUpgrade([]int64{items[0].ID, items[1].ID}); err != nil {
		t.Fatal(err)
	}
	it, _ := s.Item(items[0].ID)
	if it.State != Wanted || it.Path == "" {
		t.Errorf("upgrading: %+v", it)
	}
	// Stopping keeps the file in the library; the other is not wanted.
	s.SetSeasonWanted(id, 1, false)
	got, _ := s.Items(id)
	if got[0].State != Imported || got[1].State != Ignored {
		t.Errorf("after stopping: %s %s", got[0].State, got[1].State)
	}
	s.WantUpgrade([]int64{items[0].ID})
	s.SetItemWanted(items[0].ID, false)
	if it, _ := s.Item(items[0].ID); it.State != Imported {
		t.Errorf("after stopping one: %s", it.State)
	}
}

func TestFailedDownloadOfItemWithFile(t *testing.T) {
	s := open(t)
	id, _ := s.AddMedia(Media{Kind: "show", TMDBID: 1, Title: "Show"})
	s.UpsertItem(id, 1, 1, "", "", true)
	s.UpsertItem(id, 1, 2, "", "", true)
	items, _ := s.Items(id)
	for _, it := range items {
		s.SetImported(it.ID, "/tv/"+it.Title)
	}
	// One is being upgraded, the other gets a PROPER of its release.
	s.WantUpgrade([]int64{items[0].ID})
	up, _ := s.CreateDownload("a", "Show.S01E01.2160p", "magnet:", []int64{items[0].ID})
	proper, _ := s.CreateDownload("b", "Show.S01E02.PROPER", "magnet:", []int64{items[1].ID})
	s.FailDownload(up.ID, "stalled", time.Time{})
	s.FailDownload(proper.ID, "stalled", time.Time{})
	got, _ := s.Items(id)
	// The upgrade keeps looking; the PROPER that failed leaves the file be.
	if got[0].State != Wanted || !got[0].Upgrade || got[1].State != Imported || got[1].Upgrade {
		t.Errorf("after failing: %+v / %+v", got[0], got[1])
	}
	s.SetImported(items[0].ID, "/tv/new")
	if it, _ := s.Item(items[0].ID); it.Upgrade {
		t.Error("still upgrading after an import")
	}
}

// Searches in vain are counted while an item is wanted, and the count
// starts again when it becomes wanted anew or is grabbed.
func TestSearchMisses(t *testing.T) {
	s := open(t)
	id, _ := s.AddMedia(Media{Kind: "show", TMDBID: 1, Title: "Show"})
	s.UpsertItem(id, 1, 1, "", "", true)
	s.UpsertItem(id, 1, 2, "", "", false)
	items, _ := s.Items(id)
	wanted, ignored := items[0].ID, items[1].ID
	misses := func(id int64) int {
		it, _ := s.Item(id)
		return it.SearchMisses
	}
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	if err := s.SearchMissed([]int64{wanted, ignored}, at); err != nil {
		t.Fatal(err)
	}
	s.SearchMissed([]int64{wanted}, at)
	if it, _ := s.Item(wanted); it.SearchMisses != 2 || !it.SearchedAt.Equal(at) {
		t.Errorf("wanted: %d misses at %v", it.SearchMisses, it.SearchedAt)
	}
	if misses(ignored) != 0 {
		t.Errorf("an ignored item counted %d misses", misses(ignored))
	}

	// Becoming wanted again, by the item, its season or a list's refresh.
	s.SetItemWanted(wanted, false)
	s.SetItemWanted(wanted, true)
	if misses(wanted) != 0 {
		t.Errorf("wanted again: %d misses", misses(wanted))
	}
	s.SearchMissed([]int64{wanted}, at)
	s.SetItemWanted(wanted, false)
	s.SetSeasonWanted(id, 1, true)
	if misses(wanted) != 0 {
		t.Errorf("season wanted again: %d misses", misses(wanted))
	}
	s.SearchMissed([]int64{wanted}, at)
	s.SetItemWanted(wanted, false)
	s.UpsertItem(id, 1, 1, "", "", true)
	if misses(wanted) != 0 {
		t.Errorf("wanted again by an upsert: %d misses", misses(wanted))
	}

	// Grabbed: should it fail, the next release is looked for at once.
	s.SearchMissed([]int64{wanted}, at)
	dl, err := s.CreateDownload("hash", "Show.S01E01", "magnet:", []int64{wanted})
	if err != nil {
		t.Fatal(err)
	}
	s.FailDownload(dl.ID, "stalled", time.Time{})
	if it, _ := s.Item(wanted); it.State != Wanted || it.SearchMisses != 0 {
		t.Errorf("after a failed download: %s with %d misses", it.State, it.SearchMisses)
	}
}

// A release failed for want of peers is blocked until its time is up;
// one blocked for good, until taken off the list.
func TestBlocklist(t *testing.T) {
	s := open(t)
	id, _ := s.AddMedia(Media{Kind: "movie", TMDBID: 1, Title: "Film"})
	s.UpsertItem(id, 0, 0, "", "", true)
	items, _ := s.Items(id)
	n := 0
	fail := func(name, reason string, until time.Time) {
		t.Helper()
		n++
		dl, err := s.CreateDownload(fmt.Sprint(n), name, "magnet:", []int64{items[0].ID})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.FailDownload(dl.ID, reason, until); err != nil {
			t.Fatal(err)
		}
	}
	fail("Film.STALLED", "stalled", time.Now().Add(time.Hour))
	fail("Film.EXPIRED", "no seeders", time.Now().Add(-time.Minute))
	fail("Film.FAKE", "not downloaded: a program", time.Time{})

	for name, want := range map[string]bool{"Film.STALLED": true, "Film.EXPIRED": false, "Film.FAKE": true, "Film.OTHER": false} {
		if got := s.Blocked(name); got != want {
			t.Errorf("%s blocked: %v, want %v", name, got, want)
		}
	}
	list, err := s.Blocklist()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]BlockEntry{}
	for _, e := range list {
		got[e.Name] = e
	}
	if len(list) != 2 || got["Film.STALLED"].Until.IsZero() || !got["Film.FAKE"].Until.IsZero() ||
		got["Film.FAKE"].Reason != "not downloaded: a program" || got["Film.FAKE"].At.IsZero() {
		t.Errorf("blocklist %+v", list)
	}

	// Failing again blocks it anew, for the new reason.
	fail("Film.STALLED", "marked as failed", time.Time{})
	list, _ = s.Blocklist()
	for _, e := range list {
		if e.Name == "Film.STALLED" && (e.Reason != "marked as failed" || !e.Until.IsZero()) {
			t.Errorf("failed again: %+v", e)
		}
	}

	if err := s.Unblock([]string{"Film.STALLED", "Film.FAKE"}); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Blocklist(); len(list) != 0 || s.Blocked("Film.FAKE") {
		t.Errorf("after taking them off: %+v", list)
	}
}

func TestWebLogin(t *testing.T) {
	s := open(t)
	if l, err := s.WebLogin(); err != nil || l.Mode != "" {
		t.Fatalf("new: %+v, %v", l, err)
	}
	// The first to choose wins.
	if ok, err := s.ChooseWebLogin(WebLogin{Mode: LoginPassword, Hash: "h1"}); !ok || err != nil {
		t.Fatalf("first choice: %v, %v", ok, err)
	}
	if ok, _ := s.ChooseWebLogin(WebLogin{Mode: LoginNone}); ok {
		t.Error("a second choice won")
	}
	if l, _ := s.WebLogin(); l.Mode != LoginPassword || l.Hash != "h1" {
		t.Errorf("after choosing: %+v", l)
	}
	// Changing it signs out the password's sessions, not OIDC's.
	s.AddWebSession("a", PasswordSession, time.Now().Add(time.Hour))
	s.AddWebSession("b", "alice@example.com", time.Now().Add(time.Hour))
	if err := s.SetWebLogin(WebLogin{Mode: LoginPassword, Hash: "h2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WebSession("a"); err != ErrNoSession {
		t.Errorf("password session after the change: %v", err)
	}
	if name, err := s.WebSession("b"); err != nil || name != "alice@example.com" {
		t.Errorf("OIDC session after the change: %q, %v", name, err)
	}
	if l, _ := s.WebLogin(); l.Hash != "h2" {
		t.Errorf("after changing: %+v", l)
	}
	// Ending web sessions keeps one browser's, and the password's if asked.
	s.AddWebSession("c", PasswordSession, time.Now().Add(time.Hour))
	s.AddWebSession("d", "bob@example.com", time.Now().Add(time.Hour))
	if err := s.EndWebSessions("b", true); err != nil {
		t.Fatal(err)
	}
	for token, want := range map[string]bool{"b": true, "c": true, "d": false} {
		if _, err := s.WebSession(token); (err == nil) != want {
			t.Errorf("session %s kept: %v, want %v", token, err == nil, want)
		}
	}
	if err := s.EndWebSessions("b", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WebSession("c"); err != ErrNoSession {
		t.Errorf("password session not ended: %v", err)
	}
	if _, err := s.WebSession("b"); err != nil {
		t.Errorf("kept session ended: %v", err)
	}
}

func TestTrimHistory(t *testing.T) {
	st := open(t)
	old := time.Now().AddDate(0, 0, -400).Format(time.RFC3339)
	recent := time.Now().AddDate(0, 0, -10).Format(time.RFC3339)
	for _, at := range []string{old, old, recent} {
		if _, err := st.db.Exec(`INSERT INTO history (at, event, media_id, title) VALUES (?, ?, 1, 'Film')`, at, EventGrabbed); err != nil {
			t.Fatal(err)
		}
	}
	st.AddEvent(EventImported, 1, "Film", "")

	if n, err := st.TrimHistory(0); err != nil || n != 0 {
		t.Fatalf("0 days trimmed %d, %v", n, err)
	}
	if n, err := st.TrimHistory(365); err != nil || n != 2 {
		t.Fatalf("trimmed %d, %v, want 2", n, err)
	}
	left, _ := st.History(HistoryQuery{Limit: 10})
	if len(left) != 2 {
		t.Errorf("left: %+v", left)
	}
}

// The settings document is saved only over the version it was read at, so
// that two processes saving at once don't undo each other's change.
func TestSaveSettings(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Created() {
		t.Error("a new database is not created")
	}
	if doc, v, err := st.Settings(); doc != "" || v != 0 || err != nil {
		t.Errorf("before any: %q %d %v", doc, v, err)
	}
	for _, c := range []struct {
		doc  string
		prev int64
		ok   bool
	}{
		{"a = 1", 0, true},
		{"a = 2", 0, false}, // someone else saved first
		{"a = 2", 1, true},
		{"a = 3", 1, false}, // read before the last save
	} {
		if ok, err := st.SaveSettings(c.doc, c.prev); ok != c.ok || err != nil {
			t.Errorf("saving %q over %d: %v %v, want %v", c.doc, c.prev, ok, err, c.ok)
		}
	}
	if doc, v, _ := st.Settings(); doc != "a = 2" || v != 2 {
		t.Errorf("saved %q at %d", doc, v)
	}
	st.Close()
	if st, err = Open(dir); err != nil || st.Created() {
		t.Errorf("an existing database is created: %v", err)
	}
	st.Close()
}

// An item downloads one release at a time: a second grab for it, new or a
// torrent grabbed before, is turned down whole, and records nothing.
func TestOneDownloadPerItem(t *testing.T) {
	s := open(t)
	id, _ := s.AddMedia(Media{Kind: "show", TMDBID: 1, Title: "Show"})
	s.UpsertItem(id, 1, 1, "", "", true)
	s.UpsertItem(id, 1, 2, "", "", true)
	items, _ := s.Items(id)
	first, err := s.CreateDownload("a", "Show.S01E01.1080p", "magnet:", []int64{items[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	old, _ := s.CreateDownload("b", "Show.S01E02.720p", "magnet:", []int64{items[1].ID})
	s.FailDownload(old.ID, "stalled", time.Time{})

	// A season pack for both episodes, as a new torrent and as the one that
	// failed: S01E01 is taken.
	both := []int64{items[0].ID, items[1].ID}
	if _, err := s.CreateDownload("c", "Show.S01.2160p", "magnet:", both); !errors.Is(err, ErrItemDownloading) {
		t.Errorf("new torrent: %v, want ErrItemDownloading", err)
	}
	if _, err := s.RestartDownload(old.ID, "Show.S01.2160p", "magnet:", both); !errors.Is(err, ErrItemDownloading) {
		t.Errorf("torrent grabbed before: %v, want ErrItemDownloading", err)
	}
	if s.HasInfoHash("c") {
		t.Error("the turned down grab was recorded")
	}
	if d, _ := s.DownloadByInfoHash("b"); d.State != Failed {
		t.Errorf("the failed download is %s, want it left failed", d.State)
	}
	got, _ := s.Items(id)
	if got[0].State != Downloading || got[0].Download.Int64 != first.ID || got[1].State != Wanted {
		t.Errorf("items %+v / %+v", got[0], got[1])
	}

	// Once that download fails, the pack may take both.
	s.FailDownload(first.ID, "stalled", time.Time{})
	if _, err := s.CreateDownload("c", "Show.S01.2160p", "magnet:", both); err != nil {
		t.Errorf("after the first failed: %v", err)
	}
}

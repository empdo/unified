package runner

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"unified/internal/store"
)

// failWrites makes every write to the runner's database fail, as a full disk
// would, until the function it returns is called: triggers, made over a
// connection of the test's own, abort every change to the given tables, or
// to all of them. Reads still work, as they do on a full disk.
func failWrites(t *testing.T, r *Runner, tables ...string) (mend func()) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(r.cfg().DataDir, "unified.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if len(tables) == 0 {
		rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var name string
			rows.Scan(&name)
			tables = append(tables, name)
		}
		rows.Close()
	}
	var triggers []string
	for _, table := range tables {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			name := fmt.Sprintf(`"fail_%s_%s"`, table, strings.ToLower(op))
			if _, err := db.Exec(fmt.Sprintf(`CREATE TRIGGER %s BEFORE %s ON "%s" BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`,
				name, op, table)); err != nil {
				t.Fatal(err)
			}
			triggers = append(triggers, name)
		}
	}
	return func() {
		for _, name := range triggers {
			if _, err := db.Exec(`DROP TRIGGER ` + name); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// waitFor polls the runner's status until ok says yes, or fails the test.
func waitFor(t *testing.T, r *Runner, what string, ok func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s := r.Snapshot()
		if ok(s) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s; status %+v", what, s)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// fastTicks has the loop follow its downloads every few milliseconds.
func fastTicks(t *testing.T) {
	old := tickEvery
	tickEvery = 20 * time.Millisecond
	t.Cleanup(func() { tickEvery = old })
}

func running(s Status, id int64) bool {
	for _, p := range s.Active {
		if p.ID == id {
			return true
		}
	}
	return false
}

// While the database takes no writes, the loop goes on: a grab or removal
// by hand is answered with the error, a download marked as failed keeps
// running as the database has it, and the web UI is told. Once writes work
// again, the download is given up on as asked, and the error goes.
func TestLoopSurvivesFailingDatabase(t *testing.T) {
	fastTicks(t)
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)
	other := wantedMovie(t, r, "Other", 2021)
	runLoop(t, r)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.Grab(ctx, []int64{film.ID}, "Film.2020.1080p.WEB-DL.x264-GRP", magnet(9), ""); err != nil {
		t.Fatal(err)
	}
	dls, _ := r.st.Downloads(true)
	if len(dls) != 1 {
		t.Fatalf("downloads %+v", dls)
	}
	dl := dls[0]
	waitFor(t, r, "the download to run", func(s Status) bool { return running(s, dl.ID) })

	mend := failWrites(t, r)
	if err := r.Grab(ctx, []int64{other.ID}, "Other.2021.1080p.WEB-DL.x264-GRP", magnet(10), ""); err == nil {
		t.Error("a grab went through with the database failing")
	}
	if err := r.Remove(ctx, film.MediaID, false, false); err == nil {
		t.Error("a removal went through with the database failing")
	}
	r.Fail(dl.ID)
	s := waitFor(t, r, "the database error", func(s Status) bool { return s.DBErr != "" })
	if !strings.Contains(s.DBErr, "database or disk is full") || !running(s, dl.ID) {
		t.Errorf("with the database failing: error %q, download running %v", s.DBErr, running(s, dl.ID))
	}
	if got, _ := r.st.Item(film.ID); got.State != store.Downloading {
		t.Errorf("film %s with the database failing, want downloading", got.State)
	}
	if got, _ := r.st.Item(other.ID); got.State != store.Wanted {
		t.Errorf("other %s after a failed grab, want wanted", got.State)
	}

	mend()
	s = waitFor(t, r, "the database to work again", func(s Status) bool { return s.DBErr == "" && !running(s, dl.ID) })
	if got, _ := r.st.Item(film.ID); got.State != store.Wanted {
		t.Errorf("film %s after giving up, want wanted", got.State)
	}
	if !r.st.Blocked(dl.Name) {
		t.Error("the release given up on is not blocklisted")
	}
	evs, _ := r.st.History(store.HistoryQuery{Events: []string{store.EventFailed}, Limit: 5})
	if len(evs) != 1 || evs[0].Title != "Film (2020)" {
		t.Errorf("history %+v, want the failure once, of Film", evs)
	}
}

// An import whose recording the database fails halfway through is recorded
// on a later tick, from where it stopped: the files stay, and the history
// and hooks hear of it once.
func TestImportRecordedOnceTheDatabaseWorks(t *testing.T) {
	r, a, item := importing(t)
	d := r.awaitImport(t)
	// The item can be imported, but the download cannot be finished.
	mend := failWrites(t, r, "downloads")
	left, err := r.finishImport(d)
	if left || err == nil || a.imported == nil {
		t.Fatalf("with the database failing: left %v, err %v, result kept %v", left, err, a.imported != nil)
	}
	if left, err := r.step(a); left || err == nil {
		t.Fatalf("step with the database failing: left %v, err %v", left, err)
	}
	if r.seeding[a.dl.ID] != nil {
		t.Error("seeding before the download is recorded as done")
	}
	if dl, _ := r.st.DownloadByInfoHash(a.dl.InfoHash); dl.State != store.Active {
		t.Errorf("download %s, want still downloading", dl.State)
	}
	if evs, _ := r.st.History(store.HistoryQuery{Events: []string{store.EventImported}, Limit: 5}); len(evs) != 0 {
		t.Errorf("history %+v before the import is recorded", evs)
	}

	mend()
	if left, err := r.step(a); !left || err != nil {
		t.Fatalf("step once the database works: left %v, err %v", left, err)
	}
	it, _ := r.st.Item(item.ID)
	if it.State != store.Imported || it.Path != d.results[0].Dest || !exists(it.Path) {
		t.Errorf("item %+v, file there %v", it, exists(it.Path))
	}
	if dl, _ := r.st.DownloadByInfoHash(a.dl.InfoHash); dl.State != store.Done || !dl.Seeding || r.seeding[a.dl.ID] == nil {
		t.Errorf("download %s, seeding %v (in the client %v)", dl.State, dl.Seeding, r.seeding[a.dl.ID] != nil)
	}
	if evs, _ := r.st.History(store.HistoryQuery{Events: []string{store.EventImported}, Limit: 5}); len(evs) != 1 {
		t.Errorf("history %+v, want the import once", evs)
	}
}

// A seed due to stop seeds on while the database cannot record that it
// stopped, and stops once it can.
func TestSeedStopsOnceTheDatabaseWorks(t *testing.T) {
	r, dl := seedingInLibrary(t, false)
	r.cfg().SeedRatio = 0
	r.cfg().SeedDays = 2
	r.seeding[dl.ID].seedSince = time.Now().Add(-49 * time.Hour)

	mend := failWrites(t, r)
	r.stopSeeding()
	if r.seeding[dl.ID] == nil {
		t.Fatal("stopped seeding with the database failing")
	}
	if r.Snapshot().DBErr == "" {
		t.Error("no database error shown")
	}
	if seeds, _ := r.st.SeedingDownloads(); len(seeds) != 1 {
		t.Errorf("seeding in the store: %+v", seeds)
	}

	mend()
	r.stopSeeding()
	if r.seeding[dl.ID] != nil {
		t.Fatal("still seeding once the database works")
	}
	if seeds, _ := r.st.SeedingDownloads(); len(seeds) != 0 {
		t.Errorf("seeding in the store: %+v", seeds)
	}
	if s := r.Snapshot().DBErr; s != "" {
		t.Errorf("database error %q once it works", s)
	}
	if evs, _ := r.st.History(store.HistoryQuery{Events: []string{store.EventSeeded}, Limit: 5}); len(evs) != 1 {
		t.Errorf("history %+v, want the stop once", evs)
	}
}

// A queued download that cannot start stays first in line while the
// database cannot record its failure, and is failed once it can.
func TestQueuedStartWaitsForTheDatabase(t *testing.T) {
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)
	dl, err := r.st.CreateDownload(fmt.Sprintf("%040x", 7), "Film.2020.1080p-GRP", filepath.Join(t.TempDir(), "gone.torrent"), []int64{film.ID})
	if err != nil {
		t.Fatal(err)
	}
	r.enqueue(dl, 0)

	mend := failWrites(t, r)
	r.fillSlots()
	if len(r.queue) != 1 || r.queue[0].dl.ID != dl.ID || r.Snapshot().DBErr == "" {
		t.Fatalf("with the database failing: queue %+v, error %q", r.queue, r.Snapshot().DBErr)
	}
	if got, _ := r.st.Item(film.ID); got.State != store.Downloading {
		t.Errorf("film %s, want still downloading", got.State)
	}

	mend()
	r.fillSlots()
	if len(r.queue) != 0 || r.Snapshot().DBErr != "" {
		t.Fatalf("once the database works: queue %+v, error %q", r.queue, r.Snapshot().DBErr)
	}
	if got, _ := r.st.Item(film.ID); got.State != store.Wanted {
		t.Errorf("film %s, want wanted again", got.State)
	}
}

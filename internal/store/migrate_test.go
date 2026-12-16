package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// rawDB opens the database in dir without migrating it.
func rawDB(t *testing.T, dir string) *sql.DB {
	db, err := sql.Open("sqlite", filepath.Join(dir, "unified.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func version(t *testing.T, db *sql.DB) int {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func columns(t *testing.T, db *sql.DB, table string) []string {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?) ORDER BY name`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		rows.Scan(&name)
		out = append(out, name)
	}
	return out
}

func tables(t *testing.T, db *sql.DB) []string {
	rows, err := db.Query(`SELECT name FROM sqlite_schema WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		rows.Scan(&name)
		out = append(out, name)
	}
	return out
}

func TestUserVersionIsTransactional(t *testing.T) {
	db := rawDB(t, t.TempDir())
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`PRAGMA user_version = 7`); err != nil {
		t.Fatal(err)
	}
	var inside int
	tx.QueryRow(`PRAGMA user_version`).Scan(&inside)
	tx.Rollback()
	if inside != 7 || version(t, db) != 0 {
		t.Errorf("inside the transaction %d, after rolling back %d", inside, version(t, db))
	}
}

func TestMigrateNew(t *testing.T) {
	st := open(t)
	if v := version(t, st.db); v != len(migrations) {
		t.Errorf("version %d, want %d", v, len(migrations))
	}
	for table, want := range map[string][]string{
		"media":     {"poster", "overview", "aliases", "profile", "folder"},
		"items":     {"scene_season", "scene_episode", "upgrade", "tvdb_season", "tvdb_episode"},
		"downloads": {"downloaded", "uploaded", "seeding", "finished_at"},
		"users":     {"movie_limit", "movie_days", "season_limit", "season_days"},
	} {
		have := columns(t, st.db, table)
		for _, c := range want {
			if !slices.Contains(have, c) {
				t.Errorf("%s lacks %s: %v", table, c, have)
			}
		}
	}
}

// oldSchema is a database as an older version created it, before most of
// the columns that migrate used to add.
const oldSchema = `
CREATE TABLE media (
	id      INTEGER PRIMARY KEY,
	kind    TEXT NOT NULL,
	tmdb_id INTEGER NOT NULL,
	title   TEXT NOT NULL,
	year    INTEGER NOT NULL,
	UNIQUE (kind, tmdb_id)
);
CREATE TABLE items (
	id          INTEGER PRIMARY KEY,
	media_id    INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
	season      INTEGER NOT NULL,
	episode     INTEGER NOT NULL,
	title       TEXT NOT NULL DEFAULT '',
	air_date    TEXT NOT NULL DEFAULT '',
	state       TEXT NOT NULL,
	download_id INTEGER,
	path        TEXT NOT NULL DEFAULT '',
	UNIQUE (media_id, season, episode)
);
CREATE TABLE downloads (
	id       INTEGER PRIMARY KEY,
	infohash TEXT NOT NULL UNIQUE,
	name     TEXT NOT NULL,
	source   TEXT NOT NULL,
	state    TEXT NOT NULL
);
CREATE TABLE users (
	id          INTEGER PRIMARY KEY,
	jellyfin_id TEXT NOT NULL UNIQUE,
	name        TEXT NOT NULL,
	admin       INTEGER NOT NULL DEFAULT 0
);
INSERT INTO media (id, kind, tmdb_id, title, year) VALUES (1, 'show', 10, 'Show', 2020);
INSERT INTO downloads (id, infohash, name, source, state) VALUES (1, 'abc', 'Show.S01E02', 'magnet:', 'downloading');
INSERT INTO items (media_id, season, episode, title, state, download_id, path) VALUES
	(1, 1, 1, 'Wanted with a file', 'wanted', NULL, '/tv/Show/S01E01.mkv'),
	(1, 1, 2, 'Downloading with a file', 'downloading', 1, '/tv/Show/S01E02.mkv'),
	(1, 1, 3, 'Wanted', 'wanted', NULL, ''),
	(1, 1, 4, 'Imported', 'imported', NULL, '/tv/Show/S01E04.mkv');
INSERT INTO users (jellyfin_id, name) VALUES ('j1', 'someone');
`

func TestMigrateOld(t *testing.T) {
	dir := t.TempDir()
	if _, err := rawDB(t, dir).Exec(oldSchema); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v := version(t, st.db); v != len(migrations) {
		t.Errorf("version %d, want %d", v, len(migrations))
	}

	// It ends up with the same tables and columns as a new database.
	fresh := open(t)
	if got, want := tables(t, st.db), tables(t, fresh.db); !slices.Equal(got, want) {
		t.Errorf("tables %v, want %v", got, want)
	}
	for _, table := range tables(t, fresh.db) {
		if got, want := columns(t, st.db, table), columns(t, fresh.db, table); !slices.Equal(got, want) {
			t.Errorf("%s has %v, want %v", table, got, want)
		}
	}

	// Its rows survive, and only the items wanted with a file are upgrading.
	items, err := st.Items(1)
	if err != nil || len(items) != 4 {
		t.Fatalf("items: %+v, %v", items, err)
	}
	for i, want := range []bool{true, true, false, false} {
		if items[i].Upgrade != want || items[i].Title == "" {
			t.Errorf("%q: upgrade %v, want %v", items[i].Title, items[i].Upgrade, want)
		}
	}
	if m, err := st.Media(1); err != nil || m.Title != "Show" {
		t.Errorf("media: %+v, %v", m, err)
	}
	if got := st.DownloadName(1); got != "Show.S01E02" {
		t.Errorf("download: %q", got)
	}
	if u, err := st.Users(); err != nil || len(u) != 1 || u[0].Name != "someone" {
		t.Errorf("users: %+v, %v", u, err)
	}
}

// An item that has the upgrade flag already says whether it is upgrading, so
// the flag is only filled in when the column is new.
func TestMigrateKeepsUpgrade(t *testing.T) {
	dir := t.TempDir()
	db := rawDB(t, dir)
	if _, err := db.Exec(oldSchema + `
		ALTER TABLE items ADD COLUMN upgrade INTEGER NOT NULL DEFAULT 0;
		UPDATE items SET upgrade = 1 WHERE episode = 2;`); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	items, _ := st.Items(1)
	for i, want := range []bool{false, true, false, false} {
		if items[i].Upgrade != want {
			t.Errorf("%q: upgrade %v, want %v", items[i].Title, items[i].Upgrade, want)
		}
	}
}

func TestMigrateTwice(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.AddMedia(Media{Kind: "movie", TMDBID: 1, Title: "Film", Year: 2020})
	st.Close()

	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v := version(t, st.db); v != len(migrations) {
		t.Errorf("version %d, want %d", v, len(migrations))
	}
	if all, _ := st.AllMedia(); len(all) != 1 {
		t.Errorf("media: %+v", all)
	}
}

func TestMigrateFailure(t *testing.T) {
	db := rawDB(t, t.TempDir())
	failing := []migration{
		statements(`CREATE TABLE one (x)`),
		func(tx *sql.Tx) error {
			if _, err := tx.Exec(`CREATE TABLE two (x); INSERT INTO one VALUES (1)`); err != nil {
				return err
			}
			return errors.New("broken")
		},
	}
	if err := migrate(db, failing); err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Fatalf("err = %v", err)
	}
	if v := version(t, db); v != 1 {
		t.Errorf("version %d, want 1", v)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM one`).Scan(&n)
	if got := tables(t, db); !slices.Equal(got, []string{"one"}) || n != 0 {
		t.Errorf("tables %v, %d rows in one", got, n)
	}

	// With the migration fixed, it carries on from where it stopped.
	failing[1] = statements(`CREATE TABLE two (x)`)
	if err := migrate(db, failing); err != nil || version(t, db) != 2 {
		t.Errorf("err = %v, version %d", err, version(t, db))
	}
}

func TestMigrateNewerDatabase(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := rawDB(t, dir).Exec(`PRAGMA user_version = 1000`); err != nil {
		t.Fatal(err)
	}
	if st, err := Open(dir); err == nil {
		st.Close()
		t.Fatal("opened a database newer than this build")
	} else if !strings.Contains(err.Error(), "newer version") {
		t.Errorf("err = %v", err)
	}
	if v := version(t, rawDB(t, dir)); v != 1000 {
		t.Errorf("version changed to %d", v)
	}
}

// Blocklist entries from before reasons were kept get theirs from the
// history; those that failed for want of peers are let go a week after.
func TestMigrateBlocklistReasons(t *testing.T) {
	dir := t.TempDir()
	db := rawDB(t, dir)
	if err := migrate(db, migrations[:6]); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	recent := time.Now().Add(-24 * time.Hour)
	for _, q := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO blocklist (name) VALUES ('Film.OLD-STALL'), ('Film.NEW-STALL'), ('Film.FAKE'), ('Film.UNKNOWN'), ('Film.KNOWN')`, nil},
		{`UPDATE blocklist SET reason = 'stalled', blocked_at = 'x' WHERE name = 'Film.KNOWN'`, nil},
		{`INSERT INTO history (at, event, detail) VALUES (?, 'failed', 'Film.OLD-STALL: no metadata from peers')`, []any{old.Format(time.RFC3339)}},
		{`INSERT INTO history (at, event, detail) VALUES (?, 'failed', 'Film.NEW-STALL: no seeders')`, []any{recent.Format(time.RFC3339)}},
		// The latest failure of a release counts.
		{`INSERT INTO history (at, event, detail) VALUES (?, 'failed', 'Film.FAKE: stalled')`, []any{old.Format(time.RFC3339)}},
		{`INSERT INTO history (at, event, detail) VALUES (?, 'failed', 'Film.FAKE: not downloaded: a program (setup.exe)')`, []any{recent.Format(time.RFC3339)}},
		// Another release whose name starts the same is not it.
		{`INSERT INTO history (at, event, detail) VALUES (?, 'failed', 'Film.UNKNOWN.2: stalled')`, []any{recent.Format(time.RFC3339)}},
	} {
		if _, err := db.Exec(q.query, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for name, want := range map[string]bool{
		"Film.OLD-STALL": false, // its week is up
		"Film.NEW-STALL": true,
		"Film.FAKE":      true,
		"Film.UNKNOWN":   true,
		"Film.KNOWN":     true,
	} {
		if got := s.Blocked(name); got != want {
			t.Errorf("%s blocked: %v, want %v", name, got, want)
		}
	}
	list, _ := s.Blocklist()
	got := map[string]BlockEntry{}
	for _, e := range list {
		got[e.Name] = e
	}
	if e := got["Film.NEW-STALL"]; e.Reason != "no seeders" || e.Until.Sub(recent.Add(7*24*time.Hour)).Abs() > time.Second || e.At.IsZero() {
		t.Errorf("recent stall: %+v", e)
	}
	if e := got["Film.FAKE"]; e.Reason != "not downloaded: a program (setup.exe)" || !e.Until.IsZero() {
		t.Errorf("fake: %+v", e)
	}
	if e := got["Film.UNKNOWN"]; e.Reason != "" || !e.Until.IsZero() {
		t.Errorf("not in the history: %+v", e)
	}
	if e := got["Film.KNOWN"]; e.Reason != "stalled" {
		t.Errorf("one with a reason already: %+v", e)
	}
	if _, ok := got["Film.OLD-STALL"]; ok || len(list) != 4 {
		t.Errorf("blocklist %+v", list)
	}
}

// What was in the library before seasons were recorded is the owner's,
// unless a request brought it in, and whole, that of whoever requested it.
func TestMigrateSeasonRequests(t *testing.T) {
	dir := t.TempDir()
	db := rawDB(t, dir)
	if err := migrate(db, migrations[:19]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO media (id, kind, tmdb_id, title, year, added_by) VALUES
			(1, 'movie', 603, 'The Matrix', 1999, 0), (2, 'show', 100, 'Show', 2020, 0), (3, 'movie', 8, 'The Grinch', 2018, 7);
		INSERT INTO users (id, jellyfin_id, name) VALUES (7, 'j7', 'bob');
		INSERT INTO request_log (user_id, media_id, kind, count, at) VALUES
			(7, 2, 'show', 1, '2026-12-01T00:00:00Z'), (7, 2, 'show', 1, '2026-12-02T00:00:00Z'),
			(7, 3, 'movie', 1, '2026-12-01T00:00:00Z'), (7, 9, 'movie', 1, '2026-12-01T00:00:00Z');`); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reqs, err := st.Requesters()
	if err != nil {
		t.Fatal(err)
	}
	if got := reqs.Of(1, 0); !slices.Equal(got, []int64{Owner}) {
		t.Errorf("the owner's movie: %v", got)
	}
	if got := reqs.Of(2, 3); !slices.Equal(got, []int64{Owner, 7}) {
		t.Errorf("show: %v", got)
	}
	if !reqs.OnlyBy(3, 0, 7) {
		t.Errorf("the movie bob's request brought in is not his alone: %v", reqs.Of(3, 0))
	}
	if reqs.OnlyBy(2, 1, 7) || !reqs.Asked(2, 7) || reqs.Asked(1, 7) {
		t.Errorf("show is bob's alone, or bob asked for the owner's movie: %v", reqs)
	}
	if len(reqs) != 3 {
		t.Errorf("a removed title's request was carried over: %v", reqs)
	}
}

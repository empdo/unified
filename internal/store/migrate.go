package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A migration changes the schema, or the data, of a database at the version
// before it into the version it is. It runs in a transaction that also
// records the new version, so it is applied in full or not at all.
type migration func(tx *sql.Tx) error

// migrations take a database from one version to the next: the first takes
// it from 0 to 1, and so on, so the latest version is len(migrations). The
// version is kept in the database's PRAGMA user_version.
//
// Every database, new or old, goes through the same migrations. A new one
// starts empty at version 0 and gets its tables from the first, so there is
// one schema to keep correct, not a fresh one and a migrated one that must
// match. That is also why the CREATE statements in schema, usersSchema,
// subtitlesSchema and quotaSchema belong to the first migration and must not
// change: a column added there would reach new databases but not old ones.
//
// To change the schema, append a migration to the end of this list. Never
// edit, reorder or remove one that has been released, since databases out
// there have already run it and will not run it again. Keep each to one
// change, such as adding a column or an index. Every database is at a known
// version before it runs, so a migration is plain SQL that need not check
// what is there, for example:
//
//	statements(`ALTER TABLE items ADD COLUMN example TEXT NOT NULL DEFAULT ''`),
var migrations = []migration{
	// 1: the schema as it was before versions, from whatever older version
	// created the database.
	baseSchema,
	// 2 and 3: when a wanted item was last searched for in vain, and how
	// many times in a row, so it is searched less and less often.
	statements(`ALTER TABLE items ADD COLUMN searched_at TEXT NOT NULL DEFAULT ''`),
	statements(`ALTER TABLE items ADD COLUMN search_misses INTEGER NOT NULL DEFAULT 0`),
	// 4 to 6: when a release was blocklisted, why, and until when ('' for
	// good). Entries from before keep no reason and stay for good.
	statements(`ALTER TABLE blocklist ADD COLUMN blocked_at TEXT NOT NULL DEFAULT ''`),
	statements(`ALTER TABLE blocklist ADD COLUMN reason TEXT NOT NULL DEFAULT ''`),
	statements(`ALTER TABLE blocklist ADD COLUMN expires_at TEXT NOT NULL DEFAULT ''`),
	// 7: the reason and time of entries from before, from the history.
	backfillBlocklist,
	// 8: how the web UI is signed in to: with a password, kept as a hash,
	// or with none, as its owner chose. No row: not chosen yet.
	statements(`CREATE TABLE web_login (
		id            INTEGER PRIMARY KEY CHECK (id = 1),
		mode          TEXT NOT NULL,
		password_hash TEXT NOT NULL DEFAULT '',
		changed_at    TEXT NOT NULL
	)`),
	// 9 and 10: a movie's or show's ids on TheTVDB and IMDb, which indexers
	// can be searched by; 0 and '' until looked up, or when TMDB has none.
	statements(`ALTER TABLE media ADD COLUMN tvdb_id INTEGER NOT NULL DEFAULT 0`),
	statements(`ALTER TABLE media ADD COLUMN imdb_id TEXT NOT NULL DEFAULT ''`),
	// 11: the absolute number releases give an episode, as fansubs of anime
	// do ("Show - 28"), when TheXEM knows it; 0 counts it in order.
	statements(`ALTER TABLE items ADD COLUMN scene_absolute INTEGER NOT NULL DEFAULT 0`),
	// 12: the name of the indexer a download was grabbed from, whose seeding
	// rules it follows; '' when it is not known.
	statements(`ALTER TABLE downloads ADD COLUMN indexer TEXT NOT NULL DEFAULT ''`),
	// 13 and 14: how many minutes a movie runs, or for a show an episode
	// does when TMDB gives no runtime of its own, and how many an episode
	// runs, which releases are limited in size by; 0 until looked up, or when
	// TMDB has none.
	statements(`ALTER TABLE media ADD COLUMN runtime INTEGER NOT NULL DEFAULT 0`),
	statements(`ALTER TABLE items ADD COLUMN runtime INTEGER NOT NULL DEFAULT 0`),
	// 15: when Jellyfin last said that someone signed in through the Seerr
	// API may still sign in, and whether as an admin; '' for never, so
	// those signed in before are asked at once.
	statements(`ALTER TABLE users ADD COLUMN checked_at TEXT NOT NULL DEFAULT ''`),
	// 16: the token of the session their sign-in opened in Jellyfin, kept
	// to ask that with when there is no API key; '' for none.
	statements(`ALTER TABLE users ADD COLUMN jellyfin_token TEXT NOT NULL DEFAULT ''`),
	// 17: the secret in a download's stream links, which players open
	// without signing in; '' until a link is first asked for.
	statements(`ALTER TABLE downloads ADD COLUMN stream_token TEXT NOT NULL DEFAULT ''`),
	// 18: the .strm files a download put in the library for Jellyfin to
	// play it from while it downloads, one path a line, so they are
	// removed once it is done, also after a restart; '' for none.
	statements(`ALTER TABLE downloads ADD COLUMN strm_files TEXT NOT NULL DEFAULT ''`),
	// 19: whose request brought a title into the library. Since 21 it is
	// only read once, by 21; season_requests says who asked for what.
	statements(`ALTER TABLE media ADD COLUMN added_by INTEGER NOT NULL DEFAULT 0`),
	// 20: who asked for each season of a title (see season_requests in
	// requesters.go), which decides who may remove it and whose space its
	// files take.
	statements(`CREATE TABLE season_requests (
		media_id INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
		season   INTEGER NOT NULL,  -- as TheTVDB numbers it; -1 for the whole title
		user_id  INTEGER NOT NULL,  -- users.id, or 0 for the owner
		PRIMARY KEY (media_id, season, user_id)
	)`),
	// 21: what was in the library before is the owner's, unless a request
	// brought it in (added_by), and also, whole, that of anyone who
	// requested it through the Seerr API.
	statements(`INSERT INTO season_requests (media_id, season, user_id)
			SELECT id, -1, added_by FROM media;
		INSERT OR IGNORE INTO season_requests (media_id, season, user_id)
			SELECT DISTINCT l.media_id, -1, l.user_id FROM request_log l JOIN media m ON m.id = l.media_id`),
	// 22: how much space, in GB, the files of what a person asked for may
	// take; NULL for no limit.
	statements(`ALTER TABLE users ADD COLUMN space_limit_gb INTEGER`),
	// 23: the settings the web UI changes, which earlier versions kept in
	// the config file: one TOML document (see config.Settings), and a
	// version that each save counts up, so that two processes saving at
	// once don't undo each other's change. No row: none saved yet, and the
	// config package moves them over from the config file.
	statements(`CREATE TABLE settings (
		id         INTEGER PRIMARY KEY CHECK (id = 1),
		doc        TEXT NOT NULL,
		version    INTEGER NOT NULL,
		changed_at TEXT NOT NULL
	)`),
}

// statements is a migration of plain SQL, one or more statements.
func statements(query string) migration {
	return func(tx *sql.Tx) error {
		_, err := tx.Exec(query)
		return err
	}
}

// migrate brings the database to the latest version of the given migrations.
func migrate(db *sql.DB, migrations []migration) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	// A newer build may have changed the schema in ways this one does not
	// know, so it is safer not to touch the database at all.
	if version > len(migrations) {
		return fmt.Errorf("the database is at version %d, but this build only knows up to version %d: it was used by a newer version of unified", version, len(migrations))
	}
	for v := version + 1; v <= len(migrations); v++ {
		if err := apply(db, v, migrations[v-1]); err != nil {
			return fmt.Errorf("migrating the database to version %d: %w", v, err)
		}
	}
	return nil
}

// apply runs one migration and sets the version in the same transaction.
// SQLite keeps user_version in the database file's header, which a rollback
// restores along with everything else, so a failed migration leaves the
// database at the version before it.
func apply(db *sql.DB, version int, m migration) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := m(tx); err != nil {
		return err
	}
	// A PRAGMA takes no bound parameters, so the version is written into the
	// statement; it is a number, never text from outside.
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		return err
	}
	return tx.Commit()
}

// backfillBlocklist gives blocklist entries from before reasons were kept
// the reason and time the history recorded when their download failed, as
// "<release>: <reason>". Those that failed for want of peers are let go a
// week after, as such failures are from then on; entries the history does
// not know stay for good. The week is written out, not taken from the code
// that blocks releases, since a migration must not change once released.
func backfillBlocklist(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT name FROM blocklist WHERE reason = ''`)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		names = append(names, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, name := range names {
		var at, detail string
		err := tx.QueryRow(`SELECT at, detail FROM history WHERE event = 'failed' AND substr(detail, 1, length(?) + 2) = ? || ': '
			ORDER BY id DESC LIMIT 1`, name, name).Scan(&at, &detail)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		reason := strings.TrimPrefix(detail, name+": ")
		when, err := time.Parse(time.RFC3339, at)
		if err != nil {
			continue
		}
		until := ""
		switch {
		case reason == "no metadata from peers", reason == "stalled", reason == "no seeders", strings.HasPrefix(reason, "could not start"):
			until = when.Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)
		}
		if _, err := tx.Exec(`UPDATE blocklist SET reason = ?, blocked_at = ?, expires_at = ? WHERE name = ?`,
			reason, when.UTC().Format(time.RFC3339), until, name); err != nil {
			return err
		}
	}
	return nil
}

// baseSchema is migration 1. It creates the tables a new database lacks,
// and adds the columns that databases created by older versions lack, which
// can be any of them, since those versions only ever added columns when they
// were missing. It must stay safe to run on any database from before
// versions were kept.
func baseSchema(tx *sql.Tx) error {
	if _, err := tx.Exec(schema + usersSchema + subtitlesSchema + quotaSchema); err != nil {
		return err
	}
	for _, c := range []struct{ table, col, def string }{
		{"media", "poster", `TEXT NOT NULL DEFAULT ''`},
		{"media", "overview", `TEXT NOT NULL DEFAULT ''`},
		{"media", "aliases", `TEXT NOT NULL DEFAULT ''`},
		{"media", "profile", `TEXT NOT NULL DEFAULT ''`},
		{"media", "folder", `TEXT NOT NULL DEFAULT ''`},
		{"items", "scene_season", `INTEGER NOT NULL DEFAULT 0`},
		{"items", "scene_episode", `INTEGER NOT NULL DEFAULT 0`},
		{"downloads", "downloaded", `INTEGER NOT NULL DEFAULT 0`},
		{"downloads", "uploaded", `INTEGER NOT NULL DEFAULT 0`},
		{"downloads", "seeding", `INTEGER NOT NULL DEFAULT 0`},
		{"downloads", "finished_at", `TEXT NOT NULL DEFAULT ''`},
		{"items", "upgrade", `INTEGER NOT NULL DEFAULT 0`},
		{"items", "tvdb_season", `INTEGER NOT NULL DEFAULT 0`},
		{"items", "tvdb_episode", `INTEGER NOT NULL DEFAULT 0`},
		// A user's own request limits; NULL uses the default from the config.
		{"users", "movie_limit", `INTEGER`},
		{"users", "movie_days", `INTEGER`},
		{"users", "season_limit", `INTEGER`},
		{"users", "season_days", `INTEGER`},
	} {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.col).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.col + ` ` + c.def); err != nil {
				return err
			}
			// Before the flag, an item wanted with a file was being upgraded.
			if c.col == "upgrade" {
				if _, err := tx.Exec(`UPDATE items SET upgrade = 1 WHERE state IN ('wanted', 'downloading') AND path != ''`); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

package store

import (
	"database/sql"
	"fmt"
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

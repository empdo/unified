package store

import (
	"database/sql"
	"errors"
	"time"
)

// The settings the web UI changes are kept in the database as one document,
// which the config package reads and writes (see config.Settings); the
// store only keeps it.

// Settings returns the settings document and its version, which counts the
// saves; "" and 0 while none was saved.
func (s *Store) Settings() (doc string, version int64, err error) {
	err = s.db.QueryRow(`SELECT doc, version FROM settings WHERE id = 1`).Scan(&doc, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return doc, version, err
}

// SaveSettings replaces the settings document with doc, as version prev+1,
// if the one saved is still version prev (0: none saved yet), and reports
// whether it did. Another process, such as `unified password` beside a
// running server, may have saved in between; the caller then reads the
// settings again, and applies its change to those.
func (s *Store) SaveSettings(doc string, prev int64) (bool, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	var res sql.Result
	var err error
	if prev == 0 {
		res, err = s.db.Exec(`INSERT OR IGNORE INTO settings (id, doc, version, changed_at) VALUES (1, ?, 1, ?)`, doc, now)
	} else {
		res, err = s.db.Exec(`UPDATE settings SET doc = ?, version = version + 1, changed_at = ? WHERE id = 1 AND version = ?`, doc, now, prev)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Created reports whether Open created the database, as on a new install,
// rather than opening one that was there.
func (s *Store) Created() bool { return s.created }

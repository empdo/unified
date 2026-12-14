package store

import (
	"database/sql"
	"errors"
	"time"
)

// How the web UI is signed in to, once its owner chose.
const (
	LoginPassword = "password" // with a password, kept as a hash
	LoginNone     = "none"     // with none: anyone who reaches it may use it
	// With Jellyfin accounts: its admins use the whole web UI, everyone
	// else what members may of it. A password, if kept, still signs in too, for
	// scripts and for when Jellyfin is down.
	LoginJellyfin = "jellyfin"
)

// PasswordSession is the name of web sessions signed in with the password,
// which no OIDC user name or email can be.
const PasswordSession = ":password"

// WebLogin is how the web UI is signed in to. Its Mode is "" while not
// chosen yet.
type WebLogin struct {
	Mode string
	Hash string // the password's, with Mode LoginPassword, and LoginJellyfin if kept
}

// WebLogin returns how the web UI is signed in to.
func (s *Store) WebLogin() (WebLogin, error) {
	var l WebLogin
	err := s.db.QueryRow(`SELECT mode, password_hash FROM web_login WHERE id = 1`).Scan(&l.Mode, &l.Hash)
	if errors.Is(err, sql.ErrNoRows) {
		return WebLogin{}, nil
	}
	return l, err
}

// SetWebLogin sets how the web UI is signed in to. A changed or removed
// password signs out the sessions the old one signed in.
func (s *Store) SetWebLogin(l WebLogin) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	if err := tx.QueryRow(`SELECT password_hash FROM web_login WHERE id = 1`).Scan(&old); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO web_login (id, mode, password_hash, changed_at) VALUES (1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET mode = excluded.mode, password_hash = excluded.password_hash, changed_at = excluded.changed_at`,
		l.Mode, l.Hash, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if old != l.Hash {
		if _, err := tx.Exec(`DELETE FROM web_sessions WHERE name = ?`, PasswordSession); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ChooseWebLogin sets how the web UI is signed in to only if nobody has
// chosen yet, and reports whether it did: of two people setting it up at
// once, the first wins.
func (s *Store) ChooseWebLogin(l WebLogin) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO web_login (id, mode, password_hash, changed_at) VALUES (1, ?, ?, ?)`,
		l.Mode, l.Hash, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// usersSchema is part of the first migration, so it must not change; see migrations.
const usersSchema = `
-- People who signed in through the Seerr API, with their Jellyfin account.
CREATE TABLE IF NOT EXISTS users (
	id          INTEGER PRIMARY KEY,
	jellyfin_id TEXT NOT NULL UNIQUE,
	name        TEXT NOT NULL,
	admin       INTEGER NOT NULL DEFAULT 0
);
-- Signed-in sessions, by a hash of their cookie.
CREATE TABLE IF NOT EXISTS sessions (
	token   TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires TEXT NOT NULL             -- RFC 3339
);
-- Web UI sessions of people signed in with OIDC, by a hash of their cookie.
CREATE TABLE IF NOT EXISTS web_sessions (
	token   TEXT PRIMARY KEY,
	name    TEXT NOT NULL,            -- who: email or user name
	expires TEXT NOT NULL             -- RFC 3339
);
`

type User struct {
	ID         int64
	JellyfinID string
	Name       string
	Admin      bool
	// When Jellyfin last said they may sign in, and whether as an admin.
	// Only SessionUser fills it in.
	CheckedAt time.Time
}

// ErrNoSession is a session token that is unknown or expired.
var ErrNoSession = errors.New("not signed in")

// SaveUser adds a Jellyfin user, or refreshes their name, admin rights and
// when Jellyfin said so, and returns them with their id.
func (s *Store) SaveUser(u User) (User, error) {
	_, err := s.db.Exec(`INSERT INTO users (jellyfin_id, name, admin, checked_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (jellyfin_id) DO UPDATE SET name = excluded.name, admin = excluded.admin, checked_at = excluded.checked_at`,
		u.JellyfinID, u.Name, u.Admin, u.CheckedAt.UTC().Format(time.RFC3339))
	if err != nil {
		return User{}, err
	}
	err = s.db.QueryRow(`SELECT id FROM users WHERE jellyfin_id = ?`, u.JellyfinID).Scan(&u.ID)
	return u, err
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// AddSession signs a user in with a token until it expires. It keeps
// jellyfinToken, the token of the session their sign-in opened in Jellyfin,
// in place of the one before, which that sign-in ended; "" keeps none.
// Expired sessions are dropped meanwhile, and the Jellyfin tokens of users
// they leave with none, so no token is kept longer than it is of use.
func (s *Store) AddSession(token string, userID int64, expires time.Time, jellyfinToken string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM sessions WHERE expires < ?`, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE users SET jellyfin_token = '' WHERE jellyfin_token != ''
		AND id NOT IN (SELECT user_id FROM sessions)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO sessions (token, user_id, expires) VALUES (?, ?, ?)`,
		hashToken(token), userID, expires.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE users SET jellyfin_token = ? WHERE id = ?`, jellyfinToken, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// JellyfinToken returns the token of the session a user's sign-in opened in
// Jellyfin, or "" when none is kept.
func (s *Store) JellyfinToken(userID int64) (string, error) {
	var token string
	err := s.db.QueryRow(`SELECT jellyfin_token FROM users WHERE id = ?`, userID).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return token, err
}

// EndUserSessions signs a user out everywhere, and forgets their Jellyfin
// token.
func (s *Store) EndUserSessions(userID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE users SET jellyfin_token = '' WHERE id = ?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// SessionUser returns who a session token belongs to.
func (s *Store) SessionUser(token string) (User, error) {
	var u User
	var expires, checked string
	err := s.db.QueryRow(`SELECT u.id, u.jellyfin_id, u.name, u.admin, u.checked_at, s.expires
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token = ?`, hashToken(token)).
		Scan(&u.ID, &u.JellyfinID, &u.Name, &u.Admin, &checked, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNoSession
	}
	if err != nil {
		return User{}, err
	}
	if t, _ := time.Parse(time.RFC3339, expires); time.Now().After(t) {
		return User{}, ErrNoSession
	}
	// '' for never leaves the zero time.
	u.CheckedAt, _ = time.Parse(time.RFC3339, checked)
	return u, nil
}

// RemoveSession signs a session out. When it was its user's last, it also
// forgets their Jellyfin token, and returns it so that the session it is
// for can be ended in Jellyfin too.
func (s *Store) RemoveSession(token string) (jellyfinToken string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var userID int64
	err = tx.QueryRow(`DELETE FROM sessions WHERE token = ? RETURNING user_id`, hashToken(token)).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var left int
	if err := tx.QueryRow(`SELECT count(*) FROM sessions WHERE user_id = ? AND expires >= ?`,
		userID, time.Now().UTC().Format(time.RFC3339)).Scan(&left); err != nil {
		return "", err
	}
	if left == 0 {
		if err := tx.QueryRow(`SELECT jellyfin_token FROM users WHERE id = ?`, userID).Scan(&jellyfinToken); err != nil {
			return "", err
		}
		if _, err := tx.Exec(`UPDATE users SET jellyfin_token = '' WHERE id = ?`, userID); err != nil {
			return "", err
		}
	}
	return jellyfinToken, tx.Commit()
}

// AddWebSession signs someone in to the web UI with a token until it
// expires. Expired sessions are dropped meanwhile.
func (s *Store) AddWebSession(token, name string, expires time.Time) error {
	if _, err := s.db.Exec(`DELETE FROM web_sessions WHERE expires < ?`, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO web_sessions (token, name, expires) VALUES (?, ?, ?)`,
		hashToken(token), name, expires.UTC().Format(time.RFC3339))
	return err
}

// WebSession returns who a web UI session token belongs to.
func (s *Store) WebSession(token string) (name string, err error) {
	var expires string
	err = s.db.QueryRow(`SELECT name, expires FROM web_sessions WHERE token = ?`, hashToken(token)).Scan(&name, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoSession
	}
	if err != nil {
		return "", err
	}
	if t, _ := time.Parse(time.RFC3339, expires); time.Now().After(t) {
		return "", ErrNoSession
	}
	return name, nil
}

func (s *Store) RemoveWebSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM web_sessions WHERE token = ?`, hashToken(token))
	return err
}

// EndWebSessions signs out of the web UI every browser but the one with the
// token keep (none if ""), and, unless keepPassword, also those signed in
// with the password.
func (s *Store) EndWebSessions(keep string, keepPassword bool) error {
	q, args := `DELETE FROM web_sessions WHERE token != ?`, []any{hashToken(keep)}
	if keepPassword {
		q, args = q+` AND name != ?`, append(args, PasswordSession)
	}
	_, err := s.db.Exec(q, args...)
	return err
}

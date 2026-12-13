package store

import (
	"database/sql"
	"errors"
	"time"
)

// quotaSchema is part of the first migration, so it must not change; see migrations.
const quotaSchema = `
-- What people requested through the Seerr API, which request quotas count.
CREATE TABLE IF NOT EXISTS request_log (
	id       INTEGER PRIMARY KEY,
	user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	media_id INTEGER NOT NULL,        -- kept when the title is removed
	kind     TEXT NOT NULL,           -- 'movie' or 'show'
	count    INTEGER NOT NULL,        -- 1 movie, or the seasons requested
	at       TEXT NOT NULL            -- RFC 3339, in UTC
);
CREATE INDEX IF NOT EXISTS request_log_user ON request_log (user_id, kind, at);
CREATE INDEX IF NOT EXISTS request_log_media ON request_log (media_id);
`

// Limits are what a person may have.
type Limits struct {
	// How many GB the files of what they asked for may take; nil, or 0,
	// for no limit. There is no default.
	SpaceGB *int `json:"spaceGB"`
}

// Users returns everyone who has signed in, by name.
func (s *Store) Users() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, jellyfin_id, name, admin FROM users ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.JellyfinID, &u.Name, &u.Admin); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// User returns the user with an id, or sql.ErrNoRows.
func (s *Store) User(id int64) (User, error) {
	var u User
	err := s.db.QueryRow(`SELECT id, jellyfin_id, name, admin FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.JellyfinID, &u.Name, &u.Admin)
	return u, err
}

// UserLimits returns a user's limits. (The users table also keeps the
// movie and season request limits of earlier versions, no longer used.)
func (s *Store) UserLimits(id int64) (Limits, error) {
	var l Limits
	err := s.db.QueryRow(`SELECT space_limit_gb FROM users WHERE id = ?`, id).Scan(&l.SpaceGB)
	return l, err
}

// SetUserLimits replaces a user's limits. It returns sql.ErrNoRows for an
// unknown user.
func (s *Store) SetUserLimits(id int64, l Limits) error {
	res, err := s.db.Exec(`UPDATE users SET space_limit_gb = ? WHERE id = ?`, l.SpaceGB, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// LogRequest records that a user requested count movies, or seasons of a
// show, at a time: when they last asked for a title, and who did
// (Requester).
func (s *Store) LogRequest(userID, mediaID int64, kind string, count int, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO request_log (user_id, media_id, kind, count, at) VALUES (?, ?, ?, ?, ?)`,
		userID, mediaID, kind, count, at.UTC().Format(time.RFC3339))
	return err
}

// LastRequests returns when a user last requested each title they did.
func (s *Store) LastRequests(userID int64) (map[int64]time.Time, error) {
	rows, err := s.db.Query(`SELECT media_id, max(at) FROM request_log WHERE user_id = ? GROUP BY media_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var (
			id int64
			at string
		)
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id], _ = time.Parse(time.RFC3339, at)
	}
	return out, rows.Err()
}

// Requester returns who requested a title last, and false when nobody is
// logged as having.
func (s *Store) Requester(mediaID int64) (User, bool, error) {
	var u User
	err := s.db.QueryRow(`SELECT u.id, u.jellyfin_id, u.name, u.admin
		FROM request_log l JOIN users u ON u.id = l.user_id
		WHERE l.media_id = ? ORDER BY l.at DESC, l.id DESC LIMIT 1`, mediaID).
		Scan(&u.ID, &u.JellyfinID, &u.Name, &u.Admin)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

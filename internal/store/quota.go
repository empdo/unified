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

// Limits are a person's own request limits. A nil one is not set, so the
// default from the config applies. A limit of 0 is no limit.
type Limits struct {
	MovieLimit  *int `json:"movieLimit"`
	MovieDays   *int `json:"movieDays"`
	SeasonLimit *int `json:"seasonLimit"`
	SeasonDays  *int `json:"seasonDays"`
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

// UserLimits returns a user's own request limits.
func (s *Store) UserLimits(id int64) (Limits, error) {
	var l Limits
	err := s.db.QueryRow(`SELECT movie_limit, movie_days, season_limit, season_days FROM users WHERE id = ?`, id).
		Scan(&l.MovieLimit, &l.MovieDays, &l.SeasonLimit, &l.SeasonDays)
	return l, err
}

// SetUserLimits replaces a user's own request limits; nil ones fall back to
// the defaults. It returns sql.ErrNoRows for an unknown user.
func (s *Store) SetUserLimits(id int64, l Limits) error {
	res, err := s.db.Exec(`UPDATE users SET movie_limit = ?, movie_days = ?, season_limit = ?, season_days = ? WHERE id = ?`,
		l.MovieLimit, l.MovieDays, l.SeasonLimit, l.SeasonDays, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// LogRequest records that a user requested count movies, or seasons of a
// show, at a time, which request quotas count.
func (s *Store) LogRequest(userID, mediaID int64, kind string, count int, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO request_log (user_id, media_id, kind, count, at) VALUES (?, ?, ?, ?, ?)`,
		userID, mediaID, kind, count, at.UTC().Format(time.RFC3339))
	return err
}

// RequestsSince adds up what a user requested of a kind ("movie" or
// "show") since a time.
func (s *Store) RequestsSince(userID int64, kind string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT coalesce(sum(count), 0) FROM request_log WHERE user_id = ? AND kind = ? AND at >= ?`,
		userID, kind, since.UTC().Format(time.RFC3339)).Scan(&n)
	return n, err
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

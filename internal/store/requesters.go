package store

// Who asked for what: each season of a title records the people who asked
// for it through the Seerr API, and the owner, who wants what they added
// in the web UI, from a list or on the command line. A person may remove a
// season only they asked for, and the files of every season they asked
// for count towards their space. Seasons are numbered as TheTVDB numbers
// them (Item.TVDB), as the web UI shows them; a movie is season 0.

import "slices"

const (
	// Owner is the user id the owner's wishes are recorded under.
	Owner int64 = 0
	// WholeTitle is the season that stands for all of a title's seasons.
	WholeTitle = -1
)

// AddSeasonRequests records that a user asked for seasons of a title.
func (s *Store) AddSeasonRequests(mediaID, userID int64, seasons []int) error {
	for _, n := range seasons {
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO season_requests (media_id, season, user_id) VALUES (?, ?, ?)`,
			mediaID, n, userID); err != nil {
			return err
		}
	}
	return nil
}

// HandOver makes a title just added to the library the requester's alone:
// AddMedia gives every new title to the owner.
func (s *Store) HandOver(mediaID int64) error {
	_, err := s.db.Exec(`DELETE FROM season_requests WHERE media_id = ? AND season = ? AND user_id = ?`, mediaID, WholeTitle, Owner)
	return err
}

// ForgetSeason drops who asked for a season, once nothing of it is wanted.
func (s *Store) ForgetSeason(mediaID int64, season int) error {
	_, err := s.db.Exec(`DELETE FROM season_requests WHERE media_id = ? AND season = ?`, mediaID, season)
	return err
}

// Withdraw takes back a user's request for a season of a title, or with
// WholeTitle for all of it, leaving everyone else's. A request of theirs for
// the whole title covered the season too: it is replaced by requests for
// the seasons in keep, which the season is left out of.
func (s *Store) Withdraw(mediaID, userID int64, season int, keep []int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if season == WholeTitle {
		if _, err := tx.Exec(`DELETE FROM season_requests WHERE media_id = ? AND user_id = ?`, mediaID, userID); err != nil {
			return err
		}
		return tx.Commit()
	}
	res, err := tx.Exec(`DELETE FROM season_requests WHERE media_id = ? AND season = ? AND user_id = ?`, mediaID, WholeTitle, userID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n > 0 {
		for _, k := range keep {
			if k == season || k == WholeTitle {
				continue
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO season_requests (media_id, season, user_id) VALUES (?, ?, ?)`,
				mediaID, k, userID); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`DELETE FROM season_requests WHERE media_id = ? AND season = ? AND user_id = ?`, mediaID, season, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// Requesters is who asked for each season of each title, by title id.
type Requesters map[int64]map[int][]int64

// Requesters returns who asked for every season in the library.
func (s *Store) Requesters() (Requesters, error) {
	rows, err := s.db.Query(`SELECT media_id, season, user_id FROM season_requests ORDER BY media_id, season, user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Requesters{}
	for rows.Next() {
		var (
			media, user int64
			season      int
		)
		if err := rows.Scan(&media, &season, &user); err != nil {
			return nil, err
		}
		if out[media] == nil {
			out[media] = map[int][]int64{}
		}
		out[media][season] = append(out[media][season], user)
	}
	return out, rows.Err()
}

// Of is who asked for a season of a title, the whole title included.
func (r Requesters) Of(mediaID int64, season int) []int64 {
	users := slices.Clone(r[mediaID][WholeTitle])
	for _, u := range r[mediaID][season] {
		if !slices.Contains(users, u) {
			users = append(users, u)
		}
	}
	return users
}

// Asked reports whether a user asked for anything of a title.
func (r Requesters) Asked(mediaID, userID int64) bool {
	for _, users := range r[mediaID] {
		if slices.Contains(users, userID) {
			return true
		}
	}
	return false
}

// OnlyBy reports whether a user, and nobody else, asked for a season.
func (r Requesters) OnlyBy(mediaID int64, season int, userID int64) bool {
	users := r.Of(mediaID, season)
	return len(users) == 1 && users[0] == userID
}

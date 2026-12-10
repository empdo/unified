package store

import "time"

// subtitlesSchema is part of the first migration, so it must not change; see migrations.
const subtitlesSchema = `
-- When subtitles in a language were last looked for, for movies and episodes
-- without them, so the sites are not asked again too soon.
CREATE TABLE IF NOT EXISTS subtitle_searches (
	item_id     INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
	language    TEXT NOT NULL,
	searched_at TEXT NOT NULL,          -- RFC 3339
	PRIMARY KEY (item_id, language)
);
`

// SubtitleSearched is when subtitles in a language were last looked for, or
// the zero time.
func (s *Store) SubtitleSearched(itemID int64, lang string) time.Time {
	var at string
	warnRead("reading when subtitles were searched", s.db.QueryRow(`SELECT searched_at FROM subtitle_searches WHERE item_id = ? AND language = ?`, itemID, lang).Scan(&at))
	t, _ := time.Parse(time.RFC3339, at)
	return t
}

func (s *Store) SetSubtitleSearched(itemID int64, lang string, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO subtitle_searches (item_id, language, searched_at) VALUES (?, ?, ?)
		ON CONFLICT (item_id, language) DO UPDATE SET searched_at = excluded.searched_at`,
		itemID, lang, at.UTC().Format(time.RFC3339))
	return err
}

// ImportedItems lists the movies and episodes in the library, newest first.
func (s *Store) ImportedItems() ([]Item, error) {
	items, err := s.queryItems(`state = ? AND path != ''`, Imported)
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	return items, err
}

// DownloadName is the name of the release a download was, or "".
func (s *Store) DownloadName(id int64) string {
	var name string
	warnRead("reading a download's name", s.db.QueryRow(`SELECT name FROM downloads WHERE id = ?`, id).Scan(&name))
	return name
}

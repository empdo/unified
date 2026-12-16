package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"strings"
)

// StreamToken returns the secret in a download's stream links, making one
// the first time. Whoever has a link may play the download's files without
// signing in, so it is long and random; it works for as long as the
// download is in the torrent client.
func (s *Store) StreamToken(downloadID int64) (string, error) {
	b := make([]byte, 24)
	rand.Read(b)
	// One made already stays, as when two pages ask at once.
	if _, err := s.db.Exec(`UPDATE downloads SET stream_token = ? WHERE id = ? AND stream_token = ''`,
		hex.EncodeToString(b), downloadID); err != nil {
		return "", err
	}
	var token string
	err := s.db.QueryRow(`SELECT stream_token FROM downloads WHERE id = ?`, downloadID).Scan(&token)
	return token, err
}

// DownloadByStreamToken returns the download a stream link is for, or
// sql.ErrNoRows when no download has that token.
func (s *Store) DownloadByStreamToken(token string) (Download, error) {
	if token == "" {
		return Download{}, sql.ErrNoRows
	}
	return s.oneDownload(`stream_token = ?`, token)
}

// DownloadByID returns a download, or sql.ErrNoRows when there is none.
func (s *Store) DownloadByID(id int64) (Download, error) {
	return s.oneDownload(`id = ?`, id)
}

func (s *Store) oneDownload(where string, arg any) (Download, error) {
	rows, err := s.db.Query(downloadColumns+` WHERE `+where, arg)
	if err != nil {
		return Download{}, err
	}
	ds, err := scanDownloads(rows)
	if err != nil {
		return Download{}, err
	}
	if len(ds) == 0 {
		return Download{}, sql.ErrNoRows
	}
	return ds[0], nil
}

// SetStrmFiles records the .strm files a download put in the library; nil
// when it has none (left).
func (s *Store) SetStrmFiles(downloadID int64, paths []string) error {
	_, err := s.db.Exec(`UPDATE downloads SET strm_files = ? WHERE id = ?`, strings.Join(paths, "\n"), downloadID)
	return err
}

// StrmFiles returns, by download, the .strm files downloads put in the
// library that are still there.
func (s *Store) StrmFiles() (map[int64][]string, error) {
	rows, err := s.db.Query(`SELECT id, strm_files FROM downloads WHERE strm_files != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var id int64
		var paths string
		if err := rows.Scan(&id, &paths); err != nil {
			return nil, err
		}
		out[id] = strings.Split(paths, "\n")
	}
	return out, rows.Err()
}

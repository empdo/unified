// Package store is the SQLite-backed library: media, the items (movies or
// episodes) that belong to them, and the downloads that fetch them.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Item states.
const (
	Ignored     = "ignored"
	Wanted      = "wanted"
	Downloading = "downloading"
	Imported    = "imported"
)

// Download states.
const (
	Active = "downloading"
	Done   = "done"
	Failed = "failed"
)

// schema is part of the first migration, so it must not change; to change the
// schema, add a migration (see migrations).
const schema = `
CREATE TABLE IF NOT EXISTS media (
	id      INTEGER PRIMARY KEY,
	kind    TEXT NOT NULL,            -- 'movie' or 'show'
	tmdb_id INTEGER NOT NULL,
	title   TEXT NOT NULL,
	year    INTEGER NOT NULL,
	poster   TEXT NOT NULL DEFAULT '',  -- TMDB image path, e.g. /abc.jpg
	overview TEXT NOT NULL DEFAULT '',
	aliases  TEXT NOT NULL DEFAULT '',  -- other release titles, one per line
	profile  TEXT NOT NULL DEFAULT '',  -- quality profile id; '' is the default
	folder   TEXT NOT NULL DEFAULT '',  -- its folder in the library, once it has one
	UNIQUE (kind, tmdb_id)
);
-- A movie has exactly one item (season 0, episode 0); a show has one per episode.
CREATE TABLE IF NOT EXISTS items (
	id          INTEGER PRIMARY KEY,
	media_id    INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
	season      INTEGER NOT NULL,
	episode     INTEGER NOT NULL,
	title       TEXT NOT NULL DEFAULT '',
	air_date    TEXT NOT NULL DEFAULT '',
	state       TEXT NOT NULL,
	download_id INTEGER,
	path        TEXT NOT NULL DEFAULT '',
	-- How releases number the episode, when that differs from TMDB; 0 otherwise.
	scene_season  INTEGER NOT NULL DEFAULT 0,
	scene_episode INTEGER NOT NULL DEFAULT 0,
	-- 1 while wanted again for a release better than its file.
	upgrade INTEGER NOT NULL DEFAULT 0,
	-- The numbering TheTVDB uses, when it differs from TMDB's; 0 otherwise.
	tvdb_season  INTEGER NOT NULL DEFAULT 0,
	tvdb_episode INTEGER NOT NULL DEFAULT 0,
	UNIQUE (media_id, season, episode)
);
CREATE TABLE IF NOT EXISTS downloads (
	id       INTEGER PRIMARY KEY,
	infohash TEXT NOT NULL UNIQUE,
	name     TEXT NOT NULL,
	source   TEXT NOT NULL,           -- magnet URI or path to a saved .torrent
	state    TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS blocklist (name TEXT PRIMARY KEY);
-- What happened, kept after the media it was about is removed.
CREATE TABLE IF NOT EXISTS history (
	id       INTEGER PRIMARY KEY,
	at       TEXT NOT NULL,           -- RFC 3339
	event    TEXT NOT NULL,           -- see the Event constants
	media_id INTEGER NOT NULL DEFAULT 0,
	title    TEXT NOT NULL DEFAULT '', -- what it was about: "Severance S02E03"
	detail   TEXT NOT NULL DEFAULT ''  -- the release, file or reason
);
CREATE INDEX IF NOT EXISTS history_media ON history (media_id, id);
CREATE INDEX IF NOT EXISTS history_event ON history (event, at);
-- Running totals, such as the bytes downloaded and uploaded over all runs.
CREATE TABLE IF NOT EXISTS counters (name TEXT PRIMARY KEY, value INTEGER NOT NULL);
-- Watchlists and lists whose movies and shows are added to the library.
CREATE TABLE IF NOT EXISTS lists (
	id         INTEGER PRIMARY KEY,
	kind       TEXT NOT NULL,           -- see the List constants
	source     TEXT NOT NULL,           -- Trakt user, user/list, or TMDB list id
	name       TEXT NOT NULL DEFAULT '',
	want       TEXT NOT NULL,           -- all, first (season) or none
	synced_at  TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	UNIQUE (kind, source)
);
-- Entries of a list already handled, so what is removed from the library
-- is not added again by the next sync.
CREATE TABLE IF NOT EXISTS list_seen (
	list_id INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
	kind    TEXT NOT NULL,
	tmdb_id INTEGER NOT NULL,
	PRIMARY KEY (list_id, kind, tmdb_id)
);
`

type Media struct {
	ID       int64
	Kind     string
	TMDBID   int
	Title    string
	Year     int
	Poster   string
	Overview string
	Aliases  []string
	// Its quality profile; "" for the default one.
	Profile string
	// Its folder in the library, where its files go; "" until it has one.
	Folder string
	// Its ids on TheTVDB (shows only) and IMDb ("tt0133093"); zero until
	// looked up, or when TMDB does not know them.
	TVDBID int
	IMDBID string
	// A movie's runtime in minutes, or for a show what TMDB gives for its
	// episodes in general, which an episode without a runtime of its own
	// has; 0 when unknown.
	Runtime int
}

func (m Media) IsShow() bool { return m.Kind == "show" }

type Item struct {
	ID       int64
	MediaID  int64
	Season   int
	Episode  int
	Title    string
	AirDate  string
	State    string
	Path     string
	Download sql.NullInt64
	// The numbering releases use when it differs from TMDB's; see Scene.
	SceneSeason  int
	SceneEpisode int
	// The absolute number releases use, from TheXEM; 0 when it has none,
	// and the item is counted in order (see library.SceneWant).
	SceneAbsolute int
	// Wanted again, while its file stays, for a better release.
	Upgrade bool
	// The numbering TheTVDB uses when it differs from TMDB's, as for much
	// anime, which TMDB keeps in one long season; see TVDB.
	TVDBSeason  int
	TVDBEpisode int
	// While wanted: how many searches in a row found nothing to grab, and
	// when the last of them was. Becoming wanted, or being grabbed, starts
	// the count again.
	SearchMisses int
	SearchedAt   time.Time
	// Its runtime in minutes; 0 when unknown.
	Runtime int
}

// TVDB returns the season and episode TheTVDB, and Jellyfin with its TVDB
// metadata, numbers the item by: TMDB's unless they differ.
func (i Item) TVDB() (season, episode int) {
	if i.TVDBSeason == 0 && i.TVDBEpisode == 0 {
		return i.Season, i.Episode
	}
	return i.TVDBSeason, i.TVDBEpisode
}

// Scene returns the season and episode releases use for the item, which are
// TMDB's unless the show has a scene mapping.
func (i Item) Scene() (season, episode int) {
	if i.SceneSeason == 0 && i.SceneEpisode == 0 {
		return i.Season, i.Episode
	}
	return i.SceneSeason, i.SceneEpisode
}

type Download struct {
	ID       int64
	InfoHash string
	Name     string
	Source   string
	State    string
	// Bytes of torrent data downloaded and uploaded, over all runs.
	Downloaded int64
	Uploaded   int64
	// A finished download that still seeds, also after a restart, until it
	// reaches the seed ratio or is removed.
	Seeding    bool
	FinishedAt time.Time
	// The indexer it was grabbed from, by name; "" when not known.
	Indexer string
}

type Store struct {
	db *sql.DB
	// The data directory, where backups go.
	dir string
	// Whether Open created the database, as on a new install.
	created bool
}

// An Option changes how Open opens the database.
type Option func(*openOptions)

type openOptions struct{ noBackup bool }

// WithoutBackups makes Open skip the backup it otherwise makes before
// migrating a database that has data.
func WithoutBackups() Option { return func(o *openOptions) { o.noBackup = true } }

func Open(dataDir string, opts ...Option) (*Store, error) {
	var o openOptions
	for _, opt := range opts {
		opt(&o)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "unified.db")
	_, err := os.Stat(path)
	created := errors.Is(err, os.ErrNotExist)
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	st := &Store{db: db, dir: dataDir, created: created}
	if !o.noBackup {
		if err := st.backupBeforeMigrating(migrations); err != nil {
			db.Close()
			return nil, err
		}
	}
	if err := migrate(db, migrations); err != nil {
		db.Close()
		return nil, err
	}
	return st, nil
}

func (s *Store) Close() error { return s.db.Close() }

// warnRead logs a read that failed for another reason than finding
// nothing, where the caller can only go on with a zero answer: an empty
// count, a zero time, an id of 0.
func warnRead(what string, err error) {
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Warn(fmt.Sprintf("database: %s: %v", what, err))
	}
}

// AddMedia inserts the media if it is new, or refreshes its details, and
// returns its id either way.
func (s *Store) AddMedia(m Media) (int64, error) {
	var known int64
	s.db.QueryRow(`SELECT id FROM media WHERE kind = ? AND tmdb_id = ?`, m.Kind, m.TMDBID).Scan(&known)
	// An existing one keeps its profile; SetProfile changes it.
	_, err := s.db.Exec(`INSERT INTO media (kind, tmdb_id, title, year, poster, overview, profile) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, tmdb_id) DO UPDATE SET
			title = excluded.title, year = excluded.year,
			poster = excluded.poster, overview = excluded.overview`,
		m.Kind, m.TMDBID, m.Title, m.Year, m.Poster, m.Overview, m.Profile)
	if err != nil {
		return 0, err
	}
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM media WHERE kind = ? AND tmdb_id = ?`, m.Kind, m.TMDBID).Scan(&id); err != nil {
		return 0, err
	}
	// A new title is the owner's, unless a request hands it over (HandOver).
	if known == 0 {
		if err := s.AddSeasonRequests(id, Owner, []int{WholeTitle}); err != nil {
			return id, err
		}
	}
	return id, nil
}

// SetFolder records a movie's or show's folder in the library.
func (s *Store) SetFolder(id int64, folder string) error {
	_, err := s.db.Exec(`UPDATE media SET folder = ? WHERE id = ?`, folder, id)
	return err
}

// SetExternalIDs records a movie's or show's ids on TheTVDB and IMDb.
func (s *Store) SetExternalIDs(id int64, tvdb int, imdb string) error {
	_, err := s.db.Exec(`UPDATE media SET tvdb_id = ?, imdb_id = ? WHERE id = ?`, tvdb, imdb, id)
	return err
}

// SetRuntimes records a movie's runtime, or a show's general episode runtime
// and the runtimes of its episodes by season and episode, in minutes. A
// runtime of 0 keeps what is known.
func (s *Store) SetRuntimes(id int64, runtime int, episodes map[[2]int]int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if runtime > 0 {
		if _, err := tx.Exec(`UPDATE media SET runtime = ? WHERE id = ?`, runtime, id); err != nil {
			return err
		}
	}
	for k, minutes := range episodes {
		if minutes <= 0 {
			continue
		}
		if _, err := tx.Exec(`UPDATE items SET runtime = ? WHERE media_id = ? AND season = ? AND episode = ?`, minutes, id, k[0], k[1]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetProfile gives a movie or show a quality profile; "" is the default.
func (s *Store) SetProfile(id int64, profile string) error {
	_, err := s.db.Exec(`UPDATE media SET profile = ? WHERE id = ?`, profile, id)
	return err
}

// SetArt fills in the poster and overview of media added before they were stored.
func (s *Store) SetArt(id int64, poster, overview string) error {
	_, err := s.db.Exec(`UPDATE media SET poster = ?, overview = ? WHERE id = ?`, poster, overview, id)
	return err
}

// UpsertItem adds an item, or refreshes its metadata. An existing item only
// changes state when it goes from ignored to wanted.
func (s *Store) UpsertItem(mediaID int64, season, episode int, title, airDate string, want bool) error {
	state := Ignored
	if want {
		state = Wanted
	}
	_, err := s.db.Exec(`INSERT INTO items (media_id, season, episode, title, air_date, state) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (media_id, season, episode) DO UPDATE SET
			title = excluded.title,
			air_date = excluded.air_date,
			search_misses = CASE WHEN items.state = 'ignored' AND excluded.state = 'wanted' THEN 0 ELSE items.search_misses END,
			state = CASE WHEN items.state = 'ignored' AND excluded.state = 'wanted' THEN 'wanted' ELSE items.state END`,
		mediaID, season, episode, title, airDate, state)
	return err
}

// notWanted is the state of an item no longer wanted: in the library when it
// has a file, as one wanted in better quality has, else ignored.
const notWanted = `CASE WHEN path != '' THEN 'imported' ELSE 'ignored' END, upgrade = 0`

// SetSeasonWanted wants every ignored episode of a season, or with want
// false, stops wanting the ones not yet grabbed.
func (s *Store) SetSeasonWanted(mediaID int64, season int, want bool) error {
	var err error
	if want {
		_, err = s.db.Exec(`UPDATE items SET state = 'wanted', search_misses = 0 WHERE media_id = ? AND season = ? AND state = 'ignored'`, mediaID, season)
	} else {
		_, err = s.db.Exec(`UPDATE items SET state = `+notWanted+` WHERE media_id = ? AND season = ? AND state = 'wanted'`, mediaID, season)
	}
	return err
}

// SetItemWanted wants an ignored item, or with want false, stops wanting it
// if it has not been grabbed yet.
func (s *Store) SetItemWanted(itemID int64, want bool) error {
	var err error
	if want {
		_, err = s.db.Exec(`UPDATE items SET state = 'wanted', search_misses = 0 WHERE id = ? AND state = 'ignored'`, itemID)
	} else {
		_, err = s.db.Exec(`UPDATE items SET state = `+notWanted+` WHERE id = ? AND state = 'wanted'`, itemID)
	}
	return err
}

// WantUpgrade wants items in the library again, for a release better than
// their file. The file stays theirs until a better one is imported.
func (s *Store) WantUpgrade(ids []int64) error {
	for _, id := range ids {
		if _, err := s.db.Exec(`UPDATE items SET state = 'wanted', upgrade = 1, search_misses = 0 WHERE id = ? AND state = 'imported' AND path != ''`, id); err != nil {
			return err
		}
	}
	return nil
}

// SetScene records how releases name a show: other titles, and for each
// episode (keyed by TMDB season and episode) the scene numbering, TheTVDB's
// and the scene's absolute number. Episodes left out of the maps lose any
// earlier numbering.
func (s *Store) SetScene(mediaID int64, aliases []string, numbers, tvdb map[[2]int][2]int, absolute map[[2]int]int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE media SET aliases = ? WHERE id = ?`, strings.Join(aliases, "\n"), mediaID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE items SET scene_season = 0, scene_episode = 0, tvdb_season = 0, tvdb_episode = 0, scene_absolute = 0 WHERE media_id = ?`, mediaID); err != nil {
		return err
	}
	for tmdb, n := range tvdb {
		if _, err := tx.Exec(`UPDATE items SET tvdb_season = ?, tvdb_episode = ? WHERE media_id = ? AND season = ? AND episode = ?`,
			n[0], n[1], mediaID, tmdb[0], tmdb[1]); err != nil {
			return err
		}
	}
	for tmdb, n := range absolute {
		if _, err := tx.Exec(`UPDATE items SET scene_absolute = ? WHERE media_id = ? AND season = ? AND episode = ?`,
			n, mediaID, tmdb[0], tmdb[1]); err != nil {
			return err
		}
	}
	for tmdb, scene := range numbers {
		if _, err := tx.Exec(`UPDATE items SET scene_season = ?, scene_episode = ? WHERE media_id = ? AND season = ? AND episode = ?`,
			scene[0], scene[1], mediaID, tmdb[0], tmdb[1]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const mediaCols = `id, kind, tmdb_id, title, year, poster, overview, aliases, profile, folder, tvdb_id, imdb_id, runtime`

func scanMedia(row interface{ Scan(...any) error }) (Media, error) {
	var m Media
	var aliases string
	err := row.Scan(&m.ID, &m.Kind, &m.TMDBID, &m.Title, &m.Year, &m.Poster, &m.Overview, &aliases, &m.Profile, &m.Folder, &m.TVDBID, &m.IMDBID, &m.Runtime)
	if aliases != "" {
		m.Aliases = strings.Split(aliases, "\n")
	}
	return m, err
}

func (s *Store) Media(id int64) (Media, error) {
	return scanMedia(s.db.QueryRow(`SELECT `+mediaCols+` FROM media WHERE id = ?`, id))
}

func (s *Store) AllMedia() ([]Media, error) {
	rows, err := s.db.Query(`SELECT ` + mediaCols + ` FROM media ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Media
	for rows.Next() {
		m, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) RemoveMedia(id int64) error {
	_, err := s.db.Exec(`DELETE FROM media WHERE id = ?`, id)
	return err
}

const itemCols = `id, media_id, season, episode, title, air_date, state, path, download_id, scene_season, scene_episode, upgrade, tvdb_season, tvdb_episode, search_misses, searched_at, scene_absolute, runtime`

func (s *Store) queryItems(where string, args ...any) ([]Item, error) {
	rows, err := s.db.Query(`SELECT `+itemCols+` FROM items WHERE `+where+` ORDER BY media_id, season, episode`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var i Item
		var searched string
		if err := rows.Scan(&i.ID, &i.MediaID, &i.Season, &i.Episode, &i.Title, &i.AirDate, &i.State, &i.Path, &i.Download, &i.SceneSeason, &i.SceneEpisode, &i.Upgrade, &i.TVDBSeason, &i.TVDBEpisode, &i.SearchMisses, &searched, &i.SceneAbsolute, &i.Runtime); err != nil {
			return nil, err
		}
		if searched != "" {
			i.SearchedAt, _ = time.Parse(time.RFC3339, searched)
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) Items(mediaID int64) ([]Item, error) {
	return s.queryItems(`media_id = ?`, mediaID)
}

// EpisodesAiring returns the episodes of shows that air from one date to
// another, both included ("2006-01-02"), in the order they air.
func (s *Store) EpisodesAiring(from, to string) ([]Item, error) {
	items, err := s.queryItems(`air_date != '' AND air_date >= ? AND air_date <= ?
		AND media_id IN (SELECT id FROM media WHERE kind = 'show')`, from, to)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(a, b int) bool { return items[a].AirDate < items[b].AirDate })
	return items, nil
}

// WantedItems returns wanted items that should exist by now: every wanted
// movie, and wanted episodes whose air date has passed.
func (s *Store) WantedItems() ([]Item, error) {
	today := time.Now().Format("2006-01-02")
	return s.queryItems(`state = 'wanted' AND (
		(season = 0 AND episode = 0) OR (air_date != '' AND air_date <= ?))`, today)
}

// ItemsOfDownload lists the items a download brought, whatever their state.
func (s *Store) ItemsOfDownload(downloadID int64) ([]Item, error) {
	return s.queryItems(`download_id = ?`, downloadID)
}

func (s *Store) DownloadItems(downloadID int64) ([]Item, error) {
	return s.queryItems(`download_id = ? AND state = 'downloading'`, downloadID)
}

// CreateDownload records a grabbed release and moves its items to downloading.
func (s *Store) CreateDownload(infohash, name, source string, itemIDs []int64) (Download, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Download{}, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO downloads (infohash, name, source, state) VALUES (?, ?, ?, ?)`,
		infohash, name, source, Active)
	if err != nil {
		return Download{}, err
	}
	id, _ := res.LastInsertId()
	if err := takeItems(tx, id, itemIDs); err != nil {
		return Download{}, err
	}
	return Download{ID: id, InfoHash: infohash, Name: name, Source: source, State: Active}, tx.Commit()
}

// ErrItemDownloading is returned when a grab is for an item that another
// download has taken already: an item downloads one release at a time.
var ErrItemDownloading = errors.New("already downloading; mark that download as failed first")

// takeItems moves items to downloading, for download id. Should one be
// downloading already, from another release, it returns ErrItemDownloading,
// and the caller rolls back the whole grab. An item that is gone, removed
// from the library meanwhile, is passed over.
func takeItems(tx *sql.Tx, id int64, itemIDs []int64) error {
	for _, item := range itemIDs {
		// Should it fail, the next release is looked for at once.
		res, err := tx.Exec(`UPDATE items SET state = ?, download_id = ?, search_misses = 0 WHERE id = ? AND state != ?`,
			Downloading, id, item, Downloading)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n > 0 {
			continue
		}
		var taken bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM items WHERE id = ? AND state = ?)`, item, Downloading).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrItemDownloading
		}
	}
	return nil
}

// ErrDownloading is returned by RestartDownload for a download that is
// downloading, or waiting in line to.
var ErrDownloading = errors.New("this torrent is downloading right now")

// RestartDownload has a download that ended (done, failed or cancelled)
// download again, for the given items, as a release grabbed anew. A torrent
// keeps one record, as its info hash is unique: the new grab takes it over,
// with the release name and source given, and keeps what it transferred
// before, as seeding counts that towards the ratio. It stops seeding, if it
// did.
func (s *Store) RestartDownload(id int64, name, source string, itemIDs []int64) (Download, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Download{}, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE downloads SET name = ?, source = ?, state = ?, seeding = 0, finished_at = '', indexer = ''
		WHERE id = ? AND state != ?`, name, source, Active, id, Active)
	if err != nil {
		return Download{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return Download{}, err
	} else if n == 0 {
		return Download{}, ErrDownloading
	}
	if err := takeItems(tx, id, itemIDs); err != nil {
		return Download{}, err
	}
	rows, err := tx.Query(downloadColumns+` WHERE id = ?`, id)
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
	return ds[0], tx.Commit()
}

// DownloadByInfoHash returns the download of a torrent, or sql.ErrNoRows
// when it was never grabbed.
func (s *Store) DownloadByInfoHash(infohash string) (Download, error) {
	rows, err := s.db.Query(downloadColumns+` WHERE infohash = ?`, strings.ToLower(infohash))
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

// Downloads returns the downloads, oldest first: all of them, or only those
// still downloading.
func (s *Store) Downloads(onlyActive bool) ([]Download, error) {
	if onlyActive {
		return s.queryDownloads(`state = 'downloading'`)
	}
	return s.queryDownloads(`1`)
}

// RecentInactive returns the latest n downloads that are not downloading,
// newest first. It reads only those rows, so it stays quick as the history
// of downloads grows.
func (s *Store) RecentInactive(n int) ([]Download, error) {
	rows, err := s.db.Query(downloadColumns+` WHERE state != 'downloading' ORDER BY id DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	return scanDownloads(rows)
}

// FinishedSince returns the finished downloads that finished at about the
// given time or later, oldest first. The time is compared as text, which is
// off by a few hours when the clock's offset changed, so the cut is
// loosened by a day; callers that need it exact check the time themselves.
func (s *Store) FinishedSince(since time.Time) ([]Download, error) {
	rows, err := s.db.Query(downloadColumns+` WHERE state = 'done' AND finished_at >= ? ORDER BY id`,
		since.Add(-24*time.Hour).Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	return scanDownloads(rows)
}

// SeedingDownloads returns the finished downloads that should still seed.
func (s *Store) SeedingDownloads() ([]Download, error) {
	return s.queryDownloads(`state = 'done' AND seeding = 1`)
}

const downloadColumns = `SELECT id, infohash, name, source, state, downloaded, uploaded, seeding, finished_at, indexer FROM downloads`

func (s *Store) queryDownloads(where string) ([]Download, error) {
	rows, err := s.db.Query(downloadColumns + ` WHERE ` + where + ` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return scanDownloads(rows)
}

// scanDownloads reads the rows of a downloads query and closes them.
func scanDownloads(rows *sql.Rows) ([]Download, error) {
	defer rows.Close()
	var out []Download
	for rows.Next() {
		var d Download
		var finished string
		if err := rows.Scan(&d.ID, &d.InfoHash, &d.Name, &d.Source, &d.State, &d.Downloaded, &d.Uploaded, &d.Seeding, &finished, &d.Indexer); err != nil {
			return nil, err
		}
		d.FinishedAt, _ = time.Parse(time.RFC3339, finished)
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetTransferred records how much a download has downloaded and uploaded
// over all runs.
func (s *Store) SetTransferred(id, downloaded, uploaded int64) error {
	_, err := s.db.Exec(`UPDATE downloads SET downloaded = ?, uploaded = ? WHERE id = ?`, downloaded, uploaded, id)
	return err
}

// SetIndexer records the indexer a download was grabbed from.
func (s *Store) SetIndexer(id int64, indexer string) error {
	_, err := s.db.Exec(`UPDATE downloads SET indexer = ? WHERE id = ?`, indexer, id)
	return err
}

// SetSeeding records whether a finished download still seeds.
func (s *Store) SetSeeding(id int64, seeding bool) error {
	_, err := s.db.Exec(`UPDATE downloads SET seeding = ? WHERE id = ?`, seeding, id)
	return err
}

// SetSource replaces a download's magnet URI with a saved .torrent file.
func (s *Store) SetSource(id int64, source string) error {
	_, err := s.db.Exec(`UPDATE downloads SET source = ? WHERE id = ?`, source, id)
	return err
}

// Counter names.
const (
	TotalDownloaded = "downloaded"
	TotalUploaded   = "uploaded"
)

// AddCounters adds to running totals.
func (s *Store) AddCounters(add map[string]int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for name, n := range add {
		if _, err := tx.Exec(`INSERT INTO counters (name, value) VALUES (?, ?)
			ON CONFLICT (name) DO UPDATE SET value = value + excluded.value`, name, n); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Counter returns a running total, 0 when nothing was added to it.
func (s *Store) Counter(name string) int64 {
	var n int64
	warnRead("reading the counter "+name, s.db.QueryRow(`SELECT value FROM counters WHERE name = ?`, name).Scan(&n))
	return n
}

// DownloadMedia returns the movie or show a download brought files for, 0
// when none of its items are left.
func (s *Store) DownloadMedia(downloadID int64) int64 {
	var id int64
	warnRead("finding a download's movie or show", s.db.QueryRow(`SELECT media_id FROM items WHERE download_id = ? LIMIT 1`, downloadID).Scan(&id))
	return id
}

func (s *Store) HasInfoHash(infohash string) bool {
	var n int
	warnRead("looking up a torrent", s.db.QueryRow(`SELECT COUNT(*) FROM downloads WHERE infohash = ?`, strings.ToLower(infohash)).Scan(&n))
	return n > 0
}

func (s *Store) SetImported(itemID int64, path string) error {
	_, err := s.db.Exec(`UPDATE items SET state = ?, path = ?, upgrade = 0 WHERE id = ?`, Imported, path, itemID)
	return err
}

// FinishDownload marks the download done. Items it was meant to provide but
// that were not imported go back to wanted.
func (s *Store) FinishDownload(id int64) error {
	if err := s.closeDownload(id, Done, nil); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE downloads SET finished_at = ? WHERE id = ?`, time.Now().Format(time.RFC3339), id)
	return err
}

// CancelDownload stops a download without blocklisting the release.
func (s *Store) CancelDownload(id int64) error {
	return s.closeDownload(id, Failed, nil)
}

// ClearItems forgets the files of a movie or show and stops wanting all of
// it, after they were deleted from disk.
func (s *Store) ClearItems(mediaID int64) error {
	_, err := s.db.Exec(`UPDATE items SET state = ?, path = '', download_id = NULL WHERE media_id = ?`, Ignored, mediaID)
	return err
}

// ClearItemsByID forgets the files of some items and stops wanting them,
// after their files were deleted from disk.
func (s *Store) ClearItemsByID(ids []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE items SET state = ?, path = '', download_id = NULL WHERE id = ?`, Ignored, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CancelItems stops wanting items whose downloads were cancelled. Items
// that were being replaced keep the file they had.
func (s *Store) CancelItems(ids []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE items SET state = CASE WHEN path != '' THEN ? ELSE ? END, download_id = NULL, upgrade = 0 WHERE id = ?`,
			Imported, Ignored, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ItemPaths returns the library files items have, mapped to their items.
func (s *Store) ItemPaths() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT path, id FROM items WHERE path != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var path string
		var id int64
		if err := rows.Scan(&path, &id); err != nil {
			return nil, err
		}
		out[path] = id
	}
	return out, rows.Err()
}

// Item returns one item.
func (s *Store) Item(id int64) (Item, error) {
	items, err := s.queryItems(`id = ?`, id)
	if err != nil {
		return Item{}, err
	}
	if len(items) == 0 {
		return Item{}, sql.ErrNoRows
	}
	return items[0], nil
}

// SearchMissed records that a search for wanted items found nothing to grab.
func (s *Store) SearchMissed(ids []int64, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE items SET search_misses = search_misses + 1, searched_at = ? WHERE id = ? AND state = 'wanted'`,
			at.UTC().Format(time.RFC3339), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FailDownload blocklists the release, saying why, until a time (the zero
// time for good), and returns its items to wanted.
func (s *Store) FailDownload(id int64, reason string, until time.Time) error {
	return s.closeDownload(id, Failed, &BlockEntry{Reason: reason, Until: until})
}

// BlockEntry is a release on the blocklist: never grabbed by itself while
// it is there.
type BlockEntry struct {
	Name   string
	Reason string    // "" for entries from before reasons were kept
	At     time.Time // zero for entries from before times were kept
	Until  time.Time // zero for good
}

func (s *Store) closeDownload(id int64, state string, block *BlockEntry) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if block != nil {
		// A release failing again is blocked anew, for the new reason.
		until := ""
		if !block.Until.IsZero() {
			until = block.Until.UTC().Format(time.RFC3339)
		}
		if _, err := tx.Exec(`INSERT INTO blocklist (name, blocked_at, reason, expires_at)
			SELECT name, ?, ?, ? FROM downloads WHERE id = ?
			ON CONFLICT (name) DO UPDATE SET blocked_at = excluded.blocked_at, reason = excluded.reason, expires_at = excluded.expires_at`,
			time.Now().UTC().Format(time.RFC3339), block.Reason, until, id); err != nil {
			return err
		}
	}
	// Back to wanted, but for a file that stays unless being upgraded, as
	// a PROPER of it, which failing just leaves.
	if _, err := tx.Exec(`UPDATE items SET state = CASE WHEN path = '' OR upgrade = 1 THEN 'wanted' ELSE 'imported' END,
		download_id = NULL WHERE download_id = ? AND state = 'downloading'`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE downloads SET state = ? WHERE id = ?`, state, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Blocked reports whether a release is on the blocklist and has not expired.
func (s *Store) Blocked(name string) bool {
	var n int
	warnRead("checking the blocklist", s.db.QueryRow(`SELECT COUNT(*) FROM blocklist WHERE name = ? AND (expires_at = '' OR expires_at > ?)`,
		name, time.Now().UTC().Format(time.RFC3339)).Scan(&n))
	return n > 0
}

// Blocklist lists the releases blocked, newest first, and forgets those
// whose time is up.
func (s *Store) Blocklist() ([]BlockEntry, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.Exec(`DELETE FROM blocklist WHERE expires_at != '' AND expires_at <= ?`, now); err != nil {
		return nil, err
	}
	// Entries without a time, from before times were kept, come last.
	rows, err := s.db.Query(`SELECT name, reason, blocked_at, expires_at FROM blocklist ORDER BY blocked_at DESC, rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BlockEntry
	for rows.Next() {
		var e BlockEntry
		var at, until string
		if err := rows.Scan(&e.Name, &e.Reason, &at, &until); err != nil {
			return nil, err
		}
		e.At, _ = time.Parse(time.RFC3339, at)
		e.Until, _ = time.Parse(time.RFC3339, until)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Unblock takes releases off the blocklist, so they may be grabbed again.
func (s *Store) Unblock(names []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, n := range names {
		if _, err := tx.Exec(`DELETE FROM blocklist WHERE name = ?`, n); err != nil {
			return err
		}
	}
	return tx.Commit()
}

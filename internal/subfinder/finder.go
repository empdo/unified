// Package subfinder looks for subtitles for what is in the library, as
// Bazarr does: right after an import, and again now and then while a wanted
// language is missing, unified looks for subtitles on OpenSubtitles.com, then
// on Subdl when it has none, and saves the best match next to the video.
// Languages a video already has, in a file next to it or as a track inside
// an MKV, count as there.
package subfinder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"unified/internal/config"
	"unified/internal/importer"
	"unified/internal/library"
	"unified/internal/store"
	"unified/internal/subtitles"
	"unified/internal/tmdb"
)

const (
	// How long a language that was not found waits before being looked for
	// again, and how often the library is gone through (SweepEvery).
	retryAfter    = 24 * time.Hour
	SweepInterval = 6 * time.Hour
	// Items looked at per sweep, to stay well inside the sites' limits.
	sweepMax = 60
)

// Finder finds subtitles, and keeps what it learns on the way: the sites
// that are out of downloads, the IMDb ids and embedded tracks looked up,
// and the latest search per movie or show.
type Finder struct {
	cfg         func() *config.Config
	st          *store.Store
	logf, warnf func(format string, args ...any)
	// Changed, when set, is told the subtitle files saved, for Jellyfin; it
	// must not block, and is set before the finder is used.
	Changed func(paths []string)

	mu sync.Mutex
	// Sites out of downloads, until when.
	blocked map[string]time.Time
	// The OpenSubtitles client, kept for its login while the account is
	// the same.
	os     *subtitles.OpenSubtitles
	osAuth string
	imdb   map[string]string // by "movie:603"
	tracks map[string]embeddedTracks
	// The latest search for missing subtitles of each movie or show.
	jobs map[int64]*Job

	sweeping sync.Mutex
}

// embeddedTracks are the subtitle tracks inside a file, as it was when read.
type embeddedTracks struct {
	size    int64
	modTime time.Time
	tracks  []subtitles.Track
}

func New(cfg func() *config.Config, st *store.Store, logf, warnf func(string, ...any)) *Finder {
	return &Finder{
		cfg: cfg, st: st, logf: logf, warnf: warnf,
		blocked: map[string]time.Time{}, imdb: map[string]string{}, tracks: map[string]embeddedTracks{},
		jobs: map[int64]*Job{},
	}
}

// Languages are the wanted ones, cleaned up; none turns subtitles off.
func (s *Finder) Languages() []string {
	var out []string
	for _, l := range s.cfg().Subtitles.Languages {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" && !contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Providers are the sites that are set up, in the order they are tried.
func (s *Finder) Providers() []subtitles.Provider {
	c := s.cfg().Subtitles
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []subtitles.Provider
	if c.OpenSubtitlesKey != "" {
		auth := c.OpenSubtitlesKey + "\x00" + c.OpenSubtitlesUser + "\x00" + c.OpenSubtitlesPassword
		if s.os == nil || s.osAuth != auth {
			s.os, s.osAuth = subtitles.NewOpenSubtitles(c.OpenSubtitlesKey, c.OpenSubtitlesUser, c.OpenSubtitlesPassword), auth
		}
		out = append(out, s.os)
	}
	if c.SubdlKey != "" {
		out = append(out, subtitles.NewSubdl(c.SubdlKey))
	}
	return out
}

func (s *Finder) isBlocked(p subtitles.Provider) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.blocked[p.Name()])
}

func (s *Finder) block(e *subtitles.QuotaError) {
	s.mu.Lock()
	s.blocked[e.Provider] = e.Until
	s.mu.Unlock()
	s.warnf("subtitles: %v", e)
}

// Have lists the subtitles a movie or episode has, in files next to it and
// inside it.
func (s *Finder) Have(it store.Item) []subtitles.Track {
	if it.Path == "" {
		return nil
	}
	return append(subtitles.Sidecars(it.Path), s.embedded(it.Path)...)
}

// embedded reads a file's subtitle tracks once per version of the file.
func (s *Finder) embedded(path string) []subtitles.Track {
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	e, ok := s.tracks[path]
	s.mu.Unlock()
	if ok && e.size == fi.Size() && e.modTime.Equal(fi.ModTime()) {
		return e.tracks
	}
	tracks, err := subtitles.Embedded(path)
	if err != nil {
		tracks = nil // unreadable: as though it had none
	}
	s.mu.Lock()
	s.tracks[path] = embeddedTracks{fi.Size(), fi.ModTime(), tracks}
	s.mu.Unlock()
	return tracks
}

// fileGone reports why a movie's or episode's file is not where the library
// has it, as when it was moved or renamed outside unified, or "" when it is.
func fileGone(m store.Media, it store.Item) string {
	if _, err := os.Stat(it.Path); err != nil {
		return fmt.Sprintf("the file of %s is no longer at %s; scan the library folders or download it again",
			library.Describe(m, []store.Item{it}), it.Path)
	}
	return ""
}

// Missing lists the wanted languages a movie or episode has no subtitle in.
// A file that is gone needs none.
func (s *Finder) Missing(it store.Item) []string {
	if it.Path == "" {
		return nil
	}
	if _, err := os.Stat(it.Path); err != nil {
		return nil
	}
	return subtitles.Missing(s.Languages(), s.Have(it))
}

// query describes a movie or episode to the sites.
func (s *Finder) query(m store.Media, it store.Item, langs []string) subtitles.Query {
	// Searched by IMDb's numbering, which splits anime into seasons as
	// TVDB does where TMDB keeps one long season.
	season, number := it.TVDB()
	q := subtitles.Query{
		Episode: m.IsShow(), Title: m.Title, Year: m.Year, TMDBID: m.TMDBID,
		Season: season, Number: number, Languages: langs,
	}
	key := fmt.Sprintf("%s:%d", m.Kind, m.TMDBID)
	s.mu.Lock()
	imdb, ok := s.imdb[key]
	s.mu.Unlock()
	if !ok {
		var err error
		if imdb, err = tmdb.New(s.cfg().TMDBKey).IMDBID(m.Kind, m.TMDBID); err == nil {
			s.mu.Lock()
			s.imdb[key] = imdb
			s.mu.Unlock()
		}
	}
	q.IMDBID = imdb
	q.Hash, _ = subtitles.Hash(it.Path)
	if it.Download.Valid {
		q.Release = s.st.DownloadName(it.Download.Int64)
	}
	return q
}

// Search asks every site for subtitles in a language, best first, and says
// which sites could not be asked.
func (s *Finder) Search(ctx context.Context, m store.Media, it store.Item, lang string) ([]subtitles.Result, []string) {
	q := s.query(m, it, []string{lang})
	var out []subtitles.Result
	var errs []string
	for _, p := range s.Providers() {
		rs, err := p.Search(ctx, q)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		for _, r := range rs {
			if r.Language == lang {
				out = append(out, r)
			}
		}
	}
	return subtitles.Rank(q, out), errs
}

// Fetch downloads a subtitle and saves it next to the video.
func (s *Finder) Fetch(ctx context.Context, m store.Media, it store.Item, r subtitles.Result) (string, error) {
	if it.Path == "" {
		return "", errors.New("not in the library")
	}
	// Before downloading, which counts against the site's daily limit.
	if gone := fileGone(m, it); gone != "" {
		return "", errors.New(gone)
	}
	var p subtitles.Provider
	for _, x := range s.Providers() {
		if x.Name() == r.Provider {
			p = x
		}
	}
	if p == nil {
		return "", fmt.Errorf("%s is not set up", r.Provider)
	}
	if importer.LanguageCode(r.Language) != r.Language {
		return "", fmt.Errorf("unknown language %q", r.Language)
	}
	name, data, err := p.Download(ctx, r)
	var qe *subtitles.QuotaError
	if errors.As(err, &qe) {
		s.block(qe)
	}
	if err != nil {
		return "", err
	}
	file, err := subtitles.Save(it.Path, r.Language, r.HI, name, data)
	if err != nil {
		return "", err
	}
	if s.Changed != nil {
		s.Changed([]string{filepath.Join(filepath.Dir(it.Path), file)})
	}
	title := library.Describe(m, []store.Item{it})
	s.logf("subtitles: saved %s for %s from %s", file, title, r.Provider)
	if err := s.st.AddEvent(store.EventSubtitle, m.ID, title, fmt.Sprintf("%s from %s: %s", strings.ToUpper(r.Language), r.Provider, r.Release)); err != nil {
		s.warnf("subtitles: could not add to the history: %v", err)
	}
	return file, nil
}

// FindMissing looks for subtitles in the wanted languages a movie or episode
// lacks, and saves the best of each: from OpenSubtitles, or from the next site
// when it has none or no downloads left. It returns the languages found.
//
// stage, when given, is told what it is doing: "searching OpenSubtitles".
func (s *Finder) FindMissing(ctx context.Context, m store.Media, it store.Item, stage func(string)) ([]string, error) {
	if stage == nil {
		stage = func(string) {}
	}
	if gone := fileGone(m, it); gone != "" {
		return nil, errors.New(gone)
	}
	missing := s.Missing(it)
	if len(missing) == 0 {
		return nil, nil
	}
	providers := s.Providers()
	if len(providers) == 0 {
		return nil, errors.New("no subtitle site is set up")
	}
	q := s.query(m, it, missing)
	var found []string
	var lastErr error
	for _, p := range providers {
		if len(found) == len(missing) || ctx.Err() != nil {
			break
		}
		if s.isBlocked(p) {
			continue
		}
		var still []string
		for _, l := range missing {
			if !contains(found, l) {
				still = append(still, l)
			}
		}
		q.Languages = still
		stage("searching " + p.Name())
		rs, err := p.Search(ctx, q)
		if err != nil {
			lastErr = err
			continue
		}
		rs = subtitles.Rank(q, rs)
	languages:
		for _, lang := range still {
			tries := 0
			for _, r := range rs {
				if r.Language != lang || r.Score < 0 {
					continue
				}
				stage("downloading " + strings.ToUpper(lang) + " from " + p.Name())
				if _, err := s.Fetch(ctx, m, it, r); err == nil {
					found = append(found, lang)
					continue languages
				} else {
					lastErr = err
					var qe *subtitles.QuotaError
					if errors.As(err, &qe) {
						break languages // on to the next site
					}
				}
				// A broken file or two, then give the language up here.
				if tries++; tries == 2 {
					break
				}
			}
		}
	}
	now := time.Now()
	for _, l := range missing {
		if !contains(found, l) {
			// Unsaved, it is looked for again at the next sweep rather than
			// a day later: wasteful, not wrong.
			if err := s.st.SetSubtitleSearched(it.ID, l, now); err != nil {
				s.warnf("subtitles: could not save when %s was searched: %v", library.Describe(m, []store.Item{it}), err)
			}
		}
	}
	if len(found) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return found, nil
}

// Job is a search for the missing subtitles of some of a movie's or
// show's items, for its page to follow.
type Job struct {
	MediaID int64  `json:"mediaId"`
	What    string `json:"what"` // "the movie", "the show", "season 2", "S01E02"
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	// Subtitles saved, and items the sites could not be asked for.
	Found  int `json:"found"`
	Failed int `json:"failed"`
	// What it is doing now: "S01E03: searching OpenSubtitles".
	Now       string    `json:"now,omitempty"`
	LastError string    `json:"lastError,omitempty"`
	Running   bool      `json:"running"`
	Started   time.Time `json:"started"`
	Finished  time.Time `json:"finished,omitzero"`
}

// How long a finished search stays on its page.
const jobKept = 15 * time.Minute

// Job is the latest search for a movie's or show's subtitles, while running
// and for a while after, or nil.
func (s *Finder) Job(mediaID int64) *Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[mediaID]
	if j == nil || (!j.Running && time.Since(j.Finished) > jobKept) {
		return nil
	}
	c := *j
	return &c
}

// ItemLabel names an item within its movie or show: "S01E02", or "" for a
// movie.
func ItemLabel(m store.Media, it store.Item) string {
	if !m.IsShow() {
		return ""
	}
	return fmt.Sprintf("S%02dE%02d", it.Season, it.Episode)
}

// Start begins looking for the missing subtitles of some items of a movie
// or show in the background, unless a search for it is running already;
// either way it returns that search.
func (s *Finder) Start(m store.Media, items []store.Item, what string) (*Job, bool) {
	s.mu.Lock()
	if j := s.jobs[m.ID]; j != nil && j.Running {
		c := *j
		s.mu.Unlock()
		return &c, false
	}
	j := &Job{MediaID: m.ID, What: what, Total: len(items), Running: true, Started: time.Now()}
	s.jobs[m.ID] = j
	c := *j
	s.mu.Unlock()
	go s.run(context.Background(), m, items, j)
	return &c, true
}

func (s *Finder) update(j *Job, change func(*Job)) {
	s.mu.Lock()
	change(j)
	s.mu.Unlock()
}

func (s *Finder) run(ctx context.Context, m store.Media, items []store.Item, j *Job) {
	for _, it := range items {
		label := ItemLabel(m, it)
		stage := func(what string) {
			s.update(j, func(j *Job) {
				j.Now = strings.TrimPrefix(label+": "+what, ": ")
			})
		}
		stage("looking")
		found, err := s.FindMissing(ctx, m, it, stage)
		if err != nil {
			s.warnf("subtitles for %s: %v", library.Describe(m, []store.Item{it}), err)
		}
		s.update(j, func(j *Job) {
			j.Done++
			j.Found += len(found)
			if err != nil {
				j.Failed++
				j.LastError = err.Error()
			}
		})
	}
	s.update(j, func(j *Job) {
		j.Running, j.Now, j.Finished = false, "", time.Now()
	})
}

// FindForItems looks for missing subtitles of some movies or episodes, as
// after an import: a search per movie or show, which its page shows.
func (s *Finder) FindForItems(ctx context.Context, ids []int64) {
	if len(s.Languages()) == 0 {
		return
	}
	byMedia := map[int64][]store.Item{}
	var order []int64
	for _, id := range ids {
		it, err := s.st.Item(id)
		if err != nil || len(s.Missing(it)) == 0 {
			continue
		}
		if byMedia[it.MediaID] == nil {
			order = append(order, it.MediaID)
		}
		byMedia[it.MediaID] = append(byMedia[it.MediaID], it)
	}
	for _, mid := range order {
		m, err := s.st.Media(mid)
		if err != nil {
			continue
		}
		items := byMedia[mid]
		what := "the movie"
		if m.IsShow() {
			what = ItemLabel(m, items[0])
			if len(items) > 1 {
				what = fmt.Sprintf("%d new episodes", len(items))
			}
		}
		s.mu.Lock()
		busy := s.jobs[mid] != nil && s.jobs[mid].Running
		j := &Job{MediaID: mid, What: what, Total: len(items), Running: true, Started: time.Now()}
		if !busy {
			s.jobs[mid] = j
		}
		s.mu.Unlock()
		if busy {
			// A search of its own is running: look without showing it.
			j = &Job{}
		}
		s.run(ctx, m, items, j)
	}
}

// sweep looks again for the subtitles still missing in the library, for
// those not looked for in a day, newest first.
func (s *Finder) sweep(ctx context.Context) {
	if !s.sweeping.TryLock() {
		return
	}
	defer s.sweeping.Unlock()
	langs := s.Languages()
	if len(langs) == 0 || len(s.Providers()) == 0 {
		return
	}
	items, err := s.st.ImportedItems()
	if err != nil {
		s.warnf("subtitles: %v", err)
		return
	}
	done := 0
	for _, it := range items {
		if done >= sweepMax || ctx.Err() != nil {
			return
		}
		due := false
		for _, l := range s.Missing(it) {
			due = due || time.Since(s.st.SubtitleSearched(it.ID, l)) > retryAfter
		}
		if !due {
			continue
		}
		done++
		s.FindForItems(ctx, []int64{it.ID})
		// Gently: the sites limit requests per second.
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return
		}
	}
}

// SweepEvery goes through the library a few minutes after starting, then
// every interval.
func (s *Finder) SweepEvery(ctx context.Context, interval time.Duration) {
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.sweep(ctx)
			timer.Reset(interval)
		}
	}
}

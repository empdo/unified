package main

// Subtitles for what is in the library, as Bazarr does: right after an
// import, and again now and then while a wanted language is missing, unified
// looks for subtitles on OpenSubtitles.com, then on Subdl when it has none,
// and saves the best match next to the video. Languages a video already has,
// in a file next to it or as a track inside an MKV, count as there.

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
	"unified/internal/store"
	"unified/internal/subtitles"
	"unified/internal/tmdb"
)

const (
	// How long a language that was not found waits before being looked for
	// again, and how often the library is gone through.
	subtitleRetry = 24 * time.Hour
	subtitleSweep = 6 * time.Hour
	// Items looked at per sweep, to stay well inside the sites' limits.
	subtitleSweepMax = 60
)

type subtitler struct {
	cfg  func() *config.Config
	st   *store.Store
	logf func(format string, args ...any)
	// Told the subtitle files saved, for Jellyfin; it must not block.
	changed func(paths []string)

	mu sync.Mutex
	// Sites out of downloads, until when.
	blocked map[string]time.Time
	// The OpenSubtitles client, kept for its login while the account is
	// the same.
	os     *subtitles.OpenSubtitles
	osAuth string
	imdb   map[string]string // by "movie:603"
	tracks map[string]embeddedTracks

	sweeping sync.Mutex
}

// embeddedTracks are the subtitle tracks inside a file, as it was when read.
type embeddedTracks struct {
	size    int64
	modTime time.Time
	tracks  []subtitles.Track
}

func newSubtitler(cfg func() *config.Config, st *store.Store, logf func(string, ...any)) *subtitler {
	return &subtitler{
		cfg: cfg, st: st, logf: logf,
		blocked: map[string]time.Time{}, imdb: map[string]string{}, tracks: map[string]embeddedTracks{},
	}
}

// languages are the wanted ones, cleaned up; none turns subtitles off.
func (s *subtitler) languages() []string {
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

// providers are the sites that are set up, in the order they are tried.
func (s *subtitler) providers() []subtitles.Provider {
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

func (s *subtitler) isBlocked(p subtitles.Provider) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.blocked[p.Name()])
}

func (s *subtitler) block(e *subtitles.QuotaError) {
	s.mu.Lock()
	s.blocked[e.Provider] = e.Until
	s.mu.Unlock()
	s.logf("subtitles: %v", e)
}

// Have lists the subtitles a movie or episode has, in files next to it and
// inside it.
func (s *subtitler) Have(it store.Item) []subtitles.Track {
	if it.Path == "" {
		return nil
	}
	return append(subtitles.Sidecars(it.Path), s.embedded(it.Path)...)
}

// embedded reads a file's subtitle tracks once per version of the file.
func (s *subtitler) embedded(path string) []subtitles.Track {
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
			describe(m, []store.Item{it}), it.Path)
	}
	return ""
}

// Missing lists the wanted languages a movie or episode has no subtitle in.
// A file that is gone needs none.
func (s *subtitler) Missing(it store.Item) []string {
	if it.State != store.Imported || it.Path == "" {
		return nil
	}
	if _, err := os.Stat(it.Path); err != nil {
		return nil
	}
	return subtitles.Missing(s.languages(), s.Have(it))
}

// query describes a movie or episode to the sites.
func (s *subtitler) query(m store.Media, it store.Item, langs []string) subtitles.Query {
	q := subtitles.Query{
		Episode: m.IsShow(), Title: m.Title, Year: m.Year, TMDBID: m.TMDBID,
		Season: it.Season, Number: it.Episode, Languages: langs,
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
func (s *subtitler) Search(ctx context.Context, m store.Media, it store.Item, lang string) ([]subtitles.Result, []string) {
	q := s.query(m, it, []string{lang})
	var out []subtitles.Result
	var errs []string
	for _, p := range s.providers() {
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
func (s *subtitler) Fetch(ctx context.Context, m store.Media, it store.Item, r subtitles.Result) (string, error) {
	if it.Path == "" {
		return "", errors.New("not in the library")
	}
	// Before downloading, which counts against the site's daily limit.
	if gone := fileGone(m, it); gone != "" {
		return "", errors.New(gone)
	}
	var p subtitles.Provider
	for _, x := range s.providers() {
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
	if s.changed != nil {
		s.changed([]string{filepath.Join(filepath.Dir(it.Path), file)})
	}
	title := describe(m, []store.Item{it})
	s.logf("subtitles: saved %s for %s from %s", file, title, r.Provider)
	s.st.AddEvent(store.EventSubtitle, m.ID, title, fmt.Sprintf("%s from %s: %s", strings.ToUpper(r.Language), r.Provider, r.Release))
	return file, nil
}

// FindMissing looks for subtitles in the wanted languages a movie or episode
// lacks, and saves the best of each: from OpenSubtitles, or from the next site
// when it has none or no downloads left. It returns the languages found.
func (s *subtitler) FindMissing(ctx context.Context, m store.Media, it store.Item) ([]string, error) {
	if gone := fileGone(m, it); gone != "" {
		return nil, errors.New(gone)
	}
	missing := s.Missing(it)
	if len(missing) == 0 {
		return nil, nil
	}
	providers := s.providers()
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
			s.st.SetSubtitleSearched(it.ID, l, now)
		}
	}
	if len(found) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return found, nil
}

// findForItems looks for missing subtitles of some movies or episodes, one
// after another, as after an import.
func (s *subtitler) findForItems(ctx context.Context, ids []int64) {
	if len(s.languages()) == 0 {
		return
	}
	for _, id := range ids {
		it, err := s.st.Item(id)
		if err != nil {
			continue
		}
		m, err := s.st.Media(it.MediaID)
		if err != nil {
			continue
		}
		if _, err := s.FindMissing(ctx, m, it); err != nil {
			s.logf("subtitles for %s: %v", describe(m, []store.Item{it}), err)
		}
	}
}

// sweep looks again for the subtitles still missing in the library, for
// those not looked for in a day, newest first.
func (s *subtitler) sweep(ctx context.Context) {
	if !s.sweeping.TryLock() {
		return
	}
	defer s.sweeping.Unlock()
	langs := s.languages()
	if len(langs) == 0 || len(s.providers()) == 0 {
		return
	}
	items, err := s.st.ImportedItems()
	if err != nil {
		s.logf("subtitles: %v", err)
		return
	}
	done := 0
	for _, it := range items {
		if done >= subtitleSweepMax || ctx.Err() != nil {
			return
		}
		due := false
		for _, l := range s.Missing(it) {
			due = due || time.Since(s.st.SubtitleSearched(it.ID, l)) > subtitleRetry
		}
		if !due {
			continue
		}
		done++
		s.findForItems(ctx, []int64{it.ID})
		// Gently: the sites limit requests per second.
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return
		}
	}
}

// sweepEvery goes through the library a few minutes after starting, then
// every interval.
func (s *subtitler) sweepEvery(ctx context.Context, interval time.Duration) {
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

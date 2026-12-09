// Package subtitles finds subtitles for movies and episodes on subtitle
// sites (OpenSubtitles.com, Subdl), tells which languages a video already
// has, in files next to it or as tracks inside it, and saves new ones.
package subtitles

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"unified/internal/importer"
	"unified/internal/release"
)

// Query is what to find subtitles for.
type Query struct {
	Episode   bool   // an episode of a show, else a movie
	Title     string // the movie's or show's
	Year      int
	IMDBID    string // "tt0133093": the movie's, or the show's for an episode
	TMDBID    int    // the movie's, or the show's for an episode
	Season    int
	Number    int // the episode's number
	Languages []string
	// The video's OpenSubtitles hash and the name of the release it came
	// from, to find subtitles made for this very file.
	Hash    string
	Release string
}

// Result is one subtitle a site has.
type Result struct {
	Provider string `json:"provider"`
	// What the provider needs to download it again; opaque to others.
	ID       string `json:"id"`
	Language string `json:"language"`
	Release  string `json:"release"`
	HI       bool   `json:"hearingImpaired"`
	// Only for the parts in another language than the rest of the video.
	Forced bool `json:"forced"`
	// Made for a file with the same OpenSubtitles hash, so in sync with it.
	HashMatch bool `json:"hashMatch"`
	Downloads int  `json:"downloads"`
	Season    int  `json:"season,omitempty"`
	Episode   int  `json:"episode,omitempty"`
	Score     int  `json:"score"`
}

// Provider is a subtitle site.
type Provider interface {
	Name() string
	Search(ctx context.Context, q Query) ([]Result, error)
	// Download returns the subtitle file, with a name whose extension tells
	// its format.
	Download(ctx context.Context, r Result) (name string, data []byte, err error)
}

// QuotaError is a site refusing more downloads for now.
type QuotaError struct {
	Provider string
	Until    time.Time
}

func (e *QuotaError) Error() string {
	return fmt.Sprintf("%s: download limit reached until %s", e.Provider, e.Until.Local().Format("Jan 2 15:04"))
}

// ErrNotConfigured is a site without the key or account it needs.
var ErrNotConfigured = errors.New("not set up")

// Score rates how well a result fits the video: in sync for certain when
// made for a file with the same hash, likely when made for the same
// release group and source. Results for another episode, or forced ones,
// score below zero.
func Score(q Query, r Result) int {
	if r.Forced {
		return -1
	}
	if q.Episode && ((r.Season != 0 && r.Season != q.Season) || (r.Episode != 0 && r.Episode != q.Number)) {
		return -1
	}
	score := 0
	if r.HashMatch {
		score += 100
	}
	if q.Release != "" && r.Release != "" {
		want, got := release.Parse(q.Release), release.Parse(r.Release)
		same := func(a, b string) bool { return a != "" && strings.EqualFold(a, b) }
		if same(want.Group, got.Group) {
			score += 30
		}
		if same(want.Source, got.Source) {
			score += 10
		}
		if same(want.Resolution, got.Resolution) {
			score += 5
		}
	}
	// Plain subtitles over ones with sound descriptions, all else equal.
	if !r.HI {
		score += 2
	}
	return score
}

// Rank scores the results and orders them best first, most downloaded
// first among equals.
func Rank(q Query, rs []Result) []Result {
	for i := range rs {
		rs[i].Score = Score(q, rs[i])
	}
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].Score != rs[j].Score {
			return rs[i].Score > rs[j].Score
		}
		return rs[i].Downloads > rs[j].Downloads
	})
	return rs
}

// Track is a subtitle a video has, in a file next to it or inside it.
type Track struct {
	Language string `json:"language"` // ISO 639-1; "" when unknown
	HI       bool   `json:"hearingImpaired"`
	Forced   bool   `json:"forced"`
	// The file's name next to the video; "" for a track inside it.
	File string `json:"file,omitempty"`
}

// Sidecars lists the subtitle files named after a video, with the language
// and tags their names carry, as in "Movie (2020).sv.sdh.srt".
func Sidecars(video string) []Track {
	stem := strings.TrimSuffix(filepath.Base(video), filepath.Ext(video)) + "."
	entries, _ := os.ReadDir(filepath.Dir(video))
	var out []Track
	for _, e := range entries {
		n := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(n, stem) || !importer.IsSubtitle(n) {
			continue
		}
		t := Track{File: n}
		tags := strings.TrimSuffix(strings.TrimPrefix(n, stem), filepath.Ext(n))
		for _, w := range strings.FieldsFunc(tags, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			switch w = strings.ToLower(w); {
			case w == "forced" || w == "foreign":
				t.Forced = true
			case w == "sdh" || w == "hi" || w == "cc":
				t.HI = true
			case t.Language == "" && importer.LanguageCode(w) != "":
				t.Language = importer.LanguageCode(w)
			}
		}
		out = append(out, t)
	}
	return out
}

// Missing returns the wanted languages a video has no full subtitle for;
// forced ones, which cover only some lines, don't count.
func Missing(wanted []string, have []Track) []string {
	var out []string
	for _, lang := range wanted {
		found := false
		for _, t := range have {
			found = found || (t.Language == lang && !t.Forced)
		}
		if !found {
			out = append(out, lang)
		}
	}
	return out
}

// FileName is the name a subtitle is saved under next to its video:
// "Movie (2020).sv.srt", "Show - S01E02.en.sdh.srt".
func FileName(video, lang string, hi bool, ext string) string {
	name := strings.TrimSuffix(filepath.Base(video), filepath.Ext(video)) + "." + lang
	if hi {
		name += ".sdh"
	}
	return name + strings.ToLower(ext)
}

// Text formats media players read as text; image formats such as VobSub
// come as pairs of files and are left out.
var textExts = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".vtt": true}

// Save writes a downloaded subtitle next to its video as UTF-8, replacing
// one of the same name, and returns the file's name.
func Save(video, lang string, hi bool, name string, data []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if !textExts[ext] {
		return "", fmt.Errorf("unsupported subtitle format %q", ext)
	}
	file := FileName(video, lang, hi, ext)
	tmp, err := os.CreateTemp(filepath.Dir(video), ".subtitle-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(toUTF8(data)); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	os.Chmod(tmp.Name(), 0o644)
	return file, os.Rename(tmp.Name(), filepath.Join(filepath.Dir(video), file))
}

// toUTF8 converts subtitles in Windows-1252, as many older Swedish and other
// European ones are, to UTF-8, and drops a byte order mark.
func toUTF8(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if utf8.Valid(data) {
		return data
	}
	if out, err := charmap.Windows1252.NewDecoder().Bytes(data); err == nil {
		return out
	}
	return data
}

var episodeName = regexp.MustCompile(`(?i)s(\d{1,2})[ ._-]?e(\d{1,3})|(\d{1,2})x(\d{2,3})`)

// fromZip picks the subtitle for an episode, or for a movie the first, out
// of an archive a site sent.
func fromZip(data []byte, season, episode int) (name string, out []byte, err error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", nil, fmt.Errorf("not a zip archive: %w", err)
	}
	var pick *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !textExts[strings.ToLower(filepath.Ext(f.Name))] {
			continue
		}
		if episode > 0 {
			if m := episodeName.FindStringSubmatch(filepath.Base(f.Name)); m != nil {
				s, e := atoi(m[1]+m[3]), atoi(m[2]+m[4])
				if s == season && e == episode {
					pick = f
					break
				}
				continue
			}
		}
		if pick == nil {
			pick = f
		}
	}
	if pick == nil {
		return "", nil, errors.New("no subtitle file in the archive")
	}
	rc, err := pick.Open()
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()
	out, err = io.ReadAll(io.LimitReader(rc, 20<<20))
	return pick.Name, out, err
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// Package importer places finished downloads into the library by hardlink,
// so the torrent can keep seeding from the download directory.
package importer

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"unified/internal/config"
	"unified/internal/release"
	"unified/internal/store"
)

// File is one file of a finished download, with Path relative to the
// download directory.
type File struct {
	Path string
	Size int64
}

type Result struct {
	ItemID int64
	Dest   string
	// The movie's or show's folder in the library.
	Root string
}

var videoExts = map[string]bool{
	".mkv": true, ".mp4": true, ".avi": true, ".m4v": true, ".mov": true, ".wmv": true, ".ts": true, ".webm": true,
}

var subtitleExts = map[string]bool{
	".srt": true, ".ass": true, ".ssa": true, ".sub": true, ".idx": true, ".vtt": true, ".sup": true,
}

// Extensions of programs and scripts, which a film or episode never comes
// with: fake releases on public trackers carry them.
var dangerousExts = map[string]bool{
	".exe": true, ".scr": true, ".lnk": true, ".bat": true, ".cmd": true, ".com": true, ".pif": true,
	".msi": true, ".vbs": true, ".vbe": true, ".js": true, ".jse": true, ".wsf": true, ".ps1": true,
	".jar": true, ".apk": true, ".dmg": true, ".app": true, ".hta": true, ".cpl": true, ".reg": true,
}

// Smallest real programs, and videos: a fake's "codec" installer is
// bigger, its "film" smaller. Old RARBG releases carry a harmless marker
// program of a few hundred bytes, which a real release may have.
const (
	bigProgram = 1 << 20
	tinyVideo  = 20 << 20
)

// Check tells why a torrent's files are a fake rather than a film or
// episodes, or "" when they look real: a program dressed up as a video
// ("Film.mkv.exe"), a real program such as a "codec" installer, or no video
// of any size but samples, as with only archives. Unified never runs what
// it downloads; it is the fake it should not wait for.
func Check(files []File) string {
	videos, samples := 0, 0
	for _, f := range files {
		base := strings.ToLower(filepath.Base(f.Path))
		ext := filepath.Ext(base)
		if dangerousExts[ext] {
			if videoExts[filepath.Ext(strings.TrimSuffix(base, ext))] {
				return "a program dressed up as a video (" + filepath.Base(f.Path) + ")"
			}
			if f.Size >= bigProgram {
				return "it contains a program (" + filepath.Base(f.Path) + ")"
			}
			continue
		}
		if videoExts[ext] {
			switch {
			case !IsVideo(f.Path):
				samples++
			case f.Size >= tinyVideo || f.Size == 0:
				videos++
			}
		}
	}
	switch {
	case videos > 0:
		return ""
	case samples > 0:
		return "it has only a sample"
	}
	return "it has no video file"
}

// Skip tells which of a download's files it need not download for the
// given items, by their place in files: in a season pack grabbed for some
// of its episodes, the videos of the others, which are in the library
// already or not wanted, and the subtitles named after those episodes.
// Import would leave them alone. Only files named as another episode, with
// a season and an episode number, are skipped; anything else, such as
// samples, extras, or files named by absolute number, is downloaded as
// before. It returns nil when every file is to be downloaded: for a movie,
// a pack wanted whole, or a pack with no video of any of the items, which
// fails as such once it is downloaded.
func Skip(m store.Media, items []store.Item, torrentName string, files []File) []bool {
	if !m.IsShow() {
		return nil
	}
	videos := 0
	for _, f := range files {
		if IsVideo(f.Path) {
			videos++
		}
	}
	wanted := func(season, episode int) bool {
		for _, it := range items {
			if s, e := it.Scene(); s == season && e == episode {
				return true
			}
		}
		return false
	}
	skip := make([]bool, len(files))
	hit, some := false, false
	for i, f := range files {
		var info release.Info
		switch {
		case IsVideo(f.Path):
			if slices.ContainsFunc(items, func(it store.Item) bool { return matches(m, it, f, torrentName, videos) }) {
				hit = true
				continue
			}
			info = release.Parse(filepath.Base(f.Path))
		case subtitleExts[strings.ToLower(filepath.Ext(f.Path))]:
			info = subtitleEpisode(f.Path)
		default:
			continue
		}
		if info.Season != 0 && info.Episode != 0 && !wanted(info.Season, info.Episode) {
			skip[i], some = true, true
		}
	}
	if !hit || !some {
		return nil
	}
	return skip
}

// IsVideo reports whether a file is a video, not counting samples.
func IsVideo(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	return videoExts[filepath.Ext(base)] && !strings.Contains(base, "sample")
}

// Placement is where Import puts a download's video for an item.
type Placement struct {
	Result
	// The video's place in the download's files.
	File int
}

// Plan tells which of a download's videos Import would place for each of
// the given items, and where, without placing anything: for each item that
// one of them matches, in the order of items.
func Plan(cfg *config.Config, m store.Media, items []store.Item, torrentName string, files []File) []Placement {
	videos := 0
	for _, f := range files {
		if IsVideo(f.Path) {
			videos++
		}
	}
	// The largest matching file for each item.
	chosen := map[int64]int{}
	for i, v := range files {
		if !IsVideo(v.Path) {
			continue
		}
		for _, it := range items {
			if j, ok := chosen[it.ID]; matches(m, it, v, torrentName, videos) && (!ok || v.Size >= files[j].Size) {
				chosen[it.ID] = i
			}
		}
	}
	var out []Placement
	for _, it := range items {
		i, ok := chosen[it.ID]
		if !ok {
			continue
		}
		dest, root := destination(cfg, m, it, filepath.Ext(files[i].Path), torrentName)
		out = append(out, Placement{Result: Result{ItemID: it.ID, Dest: dest, Root: root}, File: i})
	}
	return out
}

// Import links the video files that match the given items into the library,
// along with the subtitle files that come with them, and reports which items
// were satisfied.
func Import(cfg *config.Config, m store.Media, items []store.Item, torrentName string, files []File) ([]Result, error) {
	plan := Plan(cfg, m, items, torrentName, files)
	chosen := map[int64]File{}
	for _, p := range plan {
		chosen[p.ItemID] = files[p.File]
	}
	subs := subtitlesFor(m, items, chosen, files)

	var out []Result
	for _, p := range plan {
		it, v, dest, root := p.ItemID, files[p.File], p.Dest, p.Root
		if err := link(filepath.Join(cfg.DownloadDir, v.Path), dest); err != nil {
			return out, fmt.Errorf("importing %s: %w", v.Path, err)
		}
		stem := strings.TrimSuffix(dest, filepath.Ext(dest))
		taken := map[string]bool{}
		for _, sub := range subs[it] {
			name := subtitleName(stem, v.Path, sub.Path, taken)
			if err := link(filepath.Join(cfg.DownloadDir, sub.Path), name); err != nil {
				return out, fmt.Errorf("importing %s: %w", sub.Path, err)
			}
		}
		// Subtitles of whatever this replaced would be out of sync with it.
		// They go only now, so that an import failing on its subtitles leaves
		// them with the old video, which stays when its name differs.
		for _, old := range sidecars(dest) {
			if !taken[old] {
				os.Remove(old)
			}
		}
		out = append(out, Result{ItemID: it, Dest: dest, Root: root})
	}
	return out, nil
}

// subtitlesFor assigns the download's subtitle files to the items whose
// video was chosen. A subtitle belongs to a video when it is named after it
// in the same directory (Movie.mkv, Movie.en.srt), or, for a show, when its
// name or directory names the episode (Subs/Show.S01E02/2_English.srt).
// When only one video was chosen, every other subtitle goes with it.
func subtitlesFor(m store.Media, items []store.Item, chosen map[int64]File, files []File) map[int64][]File {
	out := map[int64][]File{}
	for _, f := range files {
		if !subtitleExts[strings.ToLower(filepath.Ext(f.Path))] {
			continue
		}
		if id, ok := subtitleItem(m, items, chosen, f); ok {
			out[id] = append(out[id], f)
		}
	}
	return out
}

// subtitleEpisode is the episode a subtitle file names, in its name or its
// directory's (Subs/Show.S01E02/2_English.srt); Episode is 0 when neither
// names one.
func subtitleEpisode(path string) release.Info {
	info := release.Parse(filepath.Base(path))
	if info.Episode == 0 {
		info = release.Parse(filepath.Base(filepath.Dir(path)))
	}
	return info
}

func subtitleItem(m store.Media, items []store.Item, chosen map[int64]File, sub File) (int64, bool) {
	for id, v := range chosen {
		stem := strings.TrimSuffix(v.Path, filepath.Ext(v.Path))
		if strings.HasPrefix(sub.Path, stem+".") {
			return id, true
		}
	}
	if m.IsShow() {
		if info := subtitleEpisode(sub.Path); info.Episode != 0 {
			for _, it := range items {
				season, episode := it.Scene()
				if _, ok := chosen[it.ID]; ok && info.Season == season && info.Episode == episode {
					return it.ID, true
				}
			}
			return 0, false
		}
	}
	if len(chosen) == 1 {
		for id := range chosen {
			return id, true
		}
	}
	return 0, false
}

// subtitleName names a subtitle after the library video it goes with,
// keeping the language and the forced and hearing-impaired tags found at the
// end of its name, as media servers expect: "Movie (2020).en.forced.srt". A
// name already taken by another subtitle gets a number: "Movie (2020).2.en.srt".
func subtitleName(videoStem, videoPath, subPath string, taken map[string]bool) string {
	ext := strings.ToLower(filepath.Ext(subPath))
	// Tags of a subtitle named after the download's video follow its name.
	from := strings.TrimSuffix(subPath, filepath.Ext(subPath))
	video := strings.TrimSuffix(videoPath, filepath.Ext(videoPath))
	if rest, ok := strings.CutPrefix(from, video+"."); ok {
		from = rest
	} else if from == video {
		from = ""
	} else {
		from = filepath.Base(from)
	}
	words := strings.FieldsFunc(from, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var lang string
	var forced, sdh bool
	// Read tags from the end until something that is not one.
	for i := len(words) - 1; i >= 0; i-- {
		w := strings.ToLower(words[i])
		switch {
		case w == "forced" || w == "foreign":
			forced = true
		case w == "sdh" || w == "hi" || w == "cc":
			sdh = true
		case languages[w] != "" && lang == "":
			lang = languages[w]
		case strings.Trim(w, "0123456789") == "":
			// Track numbers, as in 2_English.srt.
		default:
			i = 0
		}
	}
	tags := ""
	if lang != "" {
		tags += "." + lang
	}
	if sdh {
		tags += ".sdh"
	}
	if forced {
		tags += ".forced"
	}
	name := videoStem + tags + ext
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("%s.%d%s%s", videoStem, n, tags, ext)
	}
	taken[name] = true
	return name
}

// languages maps language names and codes seen in subtitle file names to
// ISO 639-1 codes.
var languages = func() map[string]string {
	m := map[string]string{}
	for _, l := range [][]string{
		{"en", "eng", "english"}, {"sv", "swe", "swedish", "svenska"}, {"no", "nor", "nob", "nb", "norwegian", "norsk"},
		{"da", "dan", "danish", "dansk"}, {"fi", "fin", "finnish", "suomi"}, {"is", "ice", "isl", "icelandic"},
		{"de", "ger", "deu", "german", "deutsch"}, {"fr", "fre", "fra", "french", "francais"},
		{"es", "spa", "spanish", "espanol", "castellano"}, {"it", "ita", "italian", "italiano"},
		{"nl", "dut", "nld", "dutch"}, {"pt", "por", "portuguese", "brazilian"}, {"pl", "pol", "polish"},
		{"ru", "rus", "russian"}, {"uk", "ukr", "ukrainian"}, {"cs", "cze", "ces", "czech"},
		{"sk", "slo", "slk", "slovak"}, {"hu", "hun", "hungarian"}, {"ro", "rum", "ron", "romanian"},
		{"bg", "bul", "bulgarian"}, {"hr", "hrv", "croatian"}, {"sr", "srp", "serbian"}, {"sl", "slv", "slovenian"},
		{"el", "gre", "ell", "greek"}, {"tr", "tur", "turkish"}, {"he", "heb", "hebrew"}, {"ar", "ara", "arabic"},
		{"fa", "per", "fas", "persian"}, {"hi", "hin", "hindi"}, {"ja", "jpn", "japanese"},
		{"zh", "chi", "zho", "chinese"}, {"ko", "kor", "korean"}, {"th", "tha", "thai"},
		{"vi", "vie", "vietnamese"}, {"id", "ind", "indonesian"}, {"ms", "may", "msa", "malay"},
		{"et", "est", "estonian"}, {"lv", "lav", "latvian"}, {"lt", "lit", "lithuanian"},
	} {
		for _, k := range l {
			m[k] = l[0]
		}
	}
	return m
}()

// LanguageCode is the ISO 639-1 code for a language name or code, such as
// "Swedish", "swe" or "sv", or "" when it is not one.
func LanguageCode(word string) string { return languages[strings.ToLower(word)] }

// IsSubtitle reports whether a file name is a subtitle file.
func IsSubtitle(name string) bool { return subtitleExts[strings.ToLower(filepath.Ext(name))] }

// sidecars lists the subtitle files named after a library video.
func sidecars(video string) []string {
	stem := strings.TrimSuffix(filepath.Base(video), filepath.Ext(video)) + "."
	entries, _ := os.ReadDir(filepath.Dir(video))
	var out []string
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && strings.HasPrefix(n, stem) && subtitleExts[strings.ToLower(filepath.Ext(n))] {
			out = append(out, filepath.Join(filepath.Dir(video), n))
		}
	}
	return out
}

func matches(m store.Media, it store.Item, v File, torrentName string, videoCount int) bool {
	if !m.IsShow() {
		return true
	}
	info := release.Parse(filepath.Base(v.Path))
	// A lone file with an uninformative name takes its identity from the torrent.
	if info.Season == 0 && info.Episode == 0 && videoCount == 1 {
		info = release.Parse(torrentName)
	}
	season, episode := it.Scene()
	return info.Season == season && info.Episode == episode
}

// destination is where an item's file goes in the library, and the folder
// of its movie or show there. A movie or show with a folder, as one found by
// a scan, keeps it, and a season keeps its folder; otherwise the naming
// patterns make the names. Release is the name of the release, for the
// quality in names.
func destination(cfg *config.Config, m store.Media, it store.Item, ext, rel string) (dest, root string) {
	n := cfg.Naming.Or(config.DefaultNaming)
	info := release.Parse(rel)
	v := nameValues{
		"Title": m.Title, "Year": "", "EpisodeTitle": it.Title,
		"Resolution": info.Resolution, "Source": info.Source,
		"Quality": strings.TrimSpace(info.Source + " " + info.Resolution),
	}
	if m.Year > 0 {
		v["Year"] = strconv.Itoa(m.Year)
	}
	if !m.IsShow() {
		root = m.Folder
		if root == "" {
			root = filepath.Join(cfg.MoviesDir, render(n.MovieFolder, v, 0, 0))
		}
		return filepath.Join(root, render(n.MovieFile, v, 0, 0)+ext), root
	}
	season, episode := it.Season, it.Episode
	if cfg.EpisodeNumbering == "tvdb" {
		season, episode = it.TVDB()
	}
	root = m.Folder
	if root == "" {
		root = filepath.Join(cfg.TVDir, render(n.ShowFolder, v, season, episode))
	}
	dir := filepath.Join(root, seasonFolder(root, season, render(n.SeasonFolder, v, season, episode)))
	return filepath.Join(dir, render(n.EpisodeFile, v, season, episode)+ext), root
}

type nameValues map[string]string

var nameToken = regexp.MustCompile(`\{(\w+)(?::(0+))?\}`)

// render fills in a naming pattern, then drops what an empty value left:
// empty brackets, and dashes and dots at the ends.
func render(pattern string, v nameValues, season, episode int) string {
	out := nameToken.ReplaceAllStringFunc(pattern, func(tok string) string {
		m := nameToken.FindStringSubmatch(tok)
		num := map[string]int{"Season": season, "Episode": episode}
		if n, ok := num[m[1]]; ok {
			return fmt.Sprintf("%0*d", max(len(m[2]), 1), n)
		}
		val, ok := v[m[1]]
		if !ok {
			return tok // not a name it knows: left as written
		}
		return clean(val)
	})
	for _, empty := range []string{"()", "[]", "{}", "( )", "[ ]"} {
		out = strings.ReplaceAll(out, empty, "")
	}
	out = strings.Join(strings.Fields(out), " ")
	for {
		trimmed := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(out), "-."))
		// A dash with nothing after it, but brackets or another dash.
		trimmed = strings.NewReplacer(" - - ", " - ", " - [", " [", " - (", " (").Replace(trimmed)
		if trimmed == out {
			break
		}
		out = trimmed
	}
	return clean(out)
}

var seasonDir = regexp.MustCompile(`(?i)^(season|series|staffel|säsong|saison|s)([ ._-]*)(\d{1,3})$`)

// seasonFolder is the name of a season's folder in a show's folder: the
// one there already, as "Season 1", "Season 01" or "S01"; else one in the
// style of the show's other season folders; else the pattern's.
func seasonFolder(show string, season int, pattern string) string {
	entries, _ := os.ReadDir(show)
	example := ""
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if season == 0 && strings.EqualFold(name, "Specials") {
			return name
		}
		m := seasonDir.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		if n, _ := strconv.Atoi(m[3]); n == season {
			return name
		}
		if example == "" {
			example = name
		}
	}
	if example == "" {
		return pattern
	}
	m := seasonDir.FindStringSubmatch(example)
	number := strconv.Itoa(season)
	if strings.HasPrefix(m[3], "0") {
		number = fmt.Sprintf("%0*d", len(m[3]), season)
	}
	return m[1] + m[2] + number
}

// clean removes characters that are invalid or awkward in file names.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return -1
		}
		return r
	}, s)
	return strings.TrimRight(strings.TrimSpace(s), ".")
}

// link hardlinks src to dst, falling back to a copy when they are on
// different filesystems. An existing dst is replaced, but only once its
// replacement is complete: the new file is made under a temporary name beside
// dst and renamed over it, so a failed hardlink and copy, as on a full disk,
// leave the file the library had.
func link(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	// Renaming a hardlink over another link to the same file does nothing
	// and would leave the temporary name behind, so a file already in place
	// stays as it is.
	if s, err := os.Stat(src); err == nil {
		if d, err := os.Stat(dst); err == nil && os.SameFile(s, d) {
			return nil
		}
	}
	tmp := tempName(dst)
	if err := linkFile(src, tmp); err != nil {
		tmp = tempName(dst)
		if err := copyFile(src, tmp); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// linkFile makes a hardlink. It is a variable so tests can make it fail, as
// it does across filesystems, to exercise the copy.
var linkFile = os.Link

// tempName is a name beside dst for building its replacement in. The leading
// dot keeps it out of the library scan and media servers, the suffix tells
// what it is should a crash leave it behind, and the random part keeps it from
// meeting a library file or another import's. A long name is shortened so the
// temporary one stays within the file system's limit on name length.
func tempName(dst string) string {
	base := filepath.Base(dst)
	for len(base) > 100 {
		_, size := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-size]
	}
	return filepath.Join(filepath.Dir(dst), "."+base+"."+rand.Text()+".unified-tmp")
}

// copyFile copies src to a new file tmp, synced to disk so that once renamed
// over a library file, a power cut cannot leave a truncated one in its place.
// A failed copy is removed.
func copyFile(src, tmp string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// RemoveReplaced deletes a library file another has replaced, with its
// subtitles. Its copy in the download folder, which may still seed, stays.
// Subtitles named after another video beside it, as when a .mkv replaced a
// .mp4 of the same name, are that video's, the ones Import placed for it, and
// stay too.
func RemoveReplaced(cfg *config.Config, path string) error {
	if within(path, []string{cfg.MoviesDir, cfg.TVDir}) == "" {
		return fmt.Errorf("%s is not in the library folders", path)
	}
	remove := []string{path}
	if !namesake(path) {
		remove = append(sidecars(path), path)
	}
	for _, p := range remove {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// namesake reports whether another video in a library video's folder has its
// name but for the extension, so that subtitles named after one are named
// after the other as well.
func namesake(video string) bool {
	base := filepath.Base(video)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	entries, _ := os.ReadDir(filepath.Dir(video))
	for _, e := range entries {
		n := e.Name()
		ext := filepath.Ext(n)
		if n != base && videoExts[strings.ToLower(ext)] && strings.TrimSuffix(n, ext) == stem {
			return true
		}
	}
	return false
}

// Delete removes library files, with their subtitles, and the download
// directory copies they were linked from, so the space is freed, along with
// downloads (files of torrents still in the client) given separately.
// Directories left empty are removed. Paths outside the library and download
// directories are left alone.
func Delete(cfg *config.Config, library, downloads []string) error {
	roots := []string{cfg.DownloadDir, cfg.MoviesDir, cfg.TVDir}
	library = append([]string(nil), library...)
	for _, p := range library {
		if within(p, roots) != "" {
			library = append(library, sidecars(p)...)
		}
	}
	var linked []os.FileInfo
	for _, p := range library {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			linked = append(linked, fi)
		}
	}
	remove := append(append([]string(nil), library...), downloads...)
	if len(linked) > 0 {
		filepath.WalkDir(cfg.DownloadDir, func(p string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			for _, l := range linked {
				if fi.Size() == l.Size() && os.SameFile(fi, l) {
					remove = append(remove, p)
					break
				}
			}
			return nil
		})
	}

	var errs []error
	for _, p := range remove {
		root := within(p, roots)
		if root == "" {
			errs = append(errs, fmt.Errorf("not deleting %s: outside the library and download directories", p))
			continue
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
			continue
		}
		for dir := filepath.Dir(p); dir != root && within(dir, roots) == root; dir = filepath.Dir(dir) {
			if os.Remove(dir) != nil {
				break // not empty
			}
		}
	}
	return errors.Join(errs...)
}

// within returns the root that contains path, or "" if none does.
func within(path string, roots []string) string {
	for _, root := range roots {
		if root == "" {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return root
		}
	}
	return ""
}

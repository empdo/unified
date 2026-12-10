// Package release parses release names and decides which release to grab.
package release

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/moistari/rls"

	"unified/internal/config"
	"unified/internal/torznab"
)

// Info is the structured form of a release name such as
// "The.Show.S02E05.1080p.WEB-DL.x265-GROUP".
type Info struct {
	Title      string
	Year       int
	Season     int
	Episode    int // 0 with a Season set means a whole-season pack
	Resolution string
	Source     string
	Codec      string
	Group      string
	// HDR10, HDR10+ or HLG, which any HDR screen shows; DV is Dolby Vision,
	// which only Dolby Vision screens show right unless HDR comes with it.
	HDR, DV bool
	// A disc's video and audio as they are, uncompressed: huge.
	Remux bool
	// Languages the release names, as ISO 639-1 codes: of its audio or
	// subtitles, "NORDiC" standing for the Nordic ones.
	Languages []string
	// Dubbed into another language than the original.
	Dubbed bool
	// A PROPER or REPACK: the same release fixed.
	Proper bool
	// The streaming service a WEB release is from, such as AMZN or NF; ""
	// when it names none.
	Service string
	// Upscaled from a lower resolution than its own, or regraded (often
	// SDR passed off as HDR), as its name says.
	Upscaled bool
}

// languageTags are the language words in release names, as the parser
// writes them, and the languages they stand for.
var languageTags = map[string][]string{
	"NORDiC": {"sv", "da", "no", "fi"}, "SWEDiSH": {"sv"}, "DANiSH": {"da"}, "NORWEGiAN": {"no"},
	"FiNNiSH": {"fi"}, "iCELANDiC": {"is"}, "ENGLiSH": {"en"}, "GERMAN": {"de"}, "FRENCH": {"fr"},
	"SPANiSH": {"es"}, "iTALiAN": {"it"}, "DUTCH": {"nl"}, "POLiSH": {"pl"},
}

func Parse(name string) Info {
	r := rls.ParseString(name)
	in := Info{
		Title:      r.Title,
		Year:       r.Year,
		Season:     r.Series,
		Episode:    r.Episode,
		Resolution: r.Resolution,
		Source:     r.Source,
		Codec:      strings.Join(r.Codec, " "),
		Group:      r.Group,
		DV:         slices.Contains(r.HDR, "DV"),
		Remux:      slices.Contains(r.Other, "REMUX"),
		Dubbed:     slices.Contains(r.Language, "DUBBED"),
		Service:    r.Collection,
		Upscaled:   slices.Contains(r.Other, "AI.Upscale"),
	}
	for _, tag := range r.Language {
		for _, l := range languageTags[tag] {
			if !slices.Contains(in.Languages, l) {
				in.Languages = append(in.Languages, l)
			}
		}
	}
	for _, o := range r.Other {
		switch o {
		case "PROPER", "REPACK", "REREPACK", "RERiP":
			in.Proper = true
		}
	}
	// The parser takes "10bit" and "Hi10", colour depth, for HDR10, so the
	// name's own words tell HDR.
	words := strings.FieldsFunc(strings.ToLower(name), func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '+'
	})
	// The group's name, last, is not a tag.
	if n := len(words); n > 0 && r.Group != "" && words[n-1] == strings.ToLower(r.Group) {
		words = words[:n-1]
	}
	// Tags follow the title; words of it, as in "Mad Max", are not tags.
	tags := words
	if n := len(strings.FieldsFunc(r.Title, func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '+'
	})); n <= len(words) {
		tags = words[n:]
	}
	for _, w := range tags {
		switch w {
		case "upscale", "upscaled", "upscaling", "aiupscale", "aiupscaled", "regrade", "regraded":
			in.Upscaled = true
		case "max", "skst", "crav":
			// Services the parser does not know.
			if in.Service == "" {
				in.Service = strings.ToUpper(w)
			}
		}
	}
	for _, w := range words {
		switch w {
		case "hdr", "hdr10", "hdr10+", "hdr10plus", "hdr+", "hlg":
			in.HDR = true
		}
		// "BDRemux", "UHDRemux"
		if strings.HasSuffix(w, "remux") {
			in.Remux = true
		}
		// Swedish subtitles, which the parser does not know.
		if w == "swesub" || w == "swesubs" {
			if !slices.Contains(in.Languages, "sv") {
				in.Languages = append(in.Languages, "sv")
			}
		}
	}
	return in
}

// Copies made before a film's home release: filmed in a cinema (CAM,
// telesync), from a film print (telecine), from screeners sent to critics,
// or from unfinished cuts. They look and sound poor.
var preRelease = map[string]bool{
	"CAM": true, "CAMRiP": true, "HDCAM": true,
	"TS": true, "HDTS": true,
	"TC": true, "HDTC": true,
	"DVDSCR": true, "DVDSCRRiP": true, "BDSCR": true, "WEBSCR": true,
	"PDVD": true, "WORKPRiNT": true,
}

// Want describes what we are looking for. For a show, Episode 0 asks for a
// season pack covering Count episodes. Season and Episode use the numbering
// releases use, which can differ from TMDB's.
type Want struct {
	Title   string
	Aliases []string // other titles releases may use
	Year    int
	Show    bool
	Season  int
	Episode int
	Count   int
	// How long it runs in minutes: the movie, the episode, or all the
	// episodes of a pack together; 0 when not known for all of them.
	Runtime int
	// For one episode, its absolute number in the show, as fansubs of anime
	// number releases ("Show - 28"); 0 when unknown.
	Absolute int
	// Its ids, which indexers that know them can be searched by: TMDB's,
	// TheTVDB's (shows only) and IMDb's ("tt0133093"). Zero when unknown.
	TMDBID int
	TVDBID int
	IMDBID string
	// The file it has already, when one in better quality is wanted: only
	// releases that are better than it are taken. The zero Have when it has
	// none, or its resolution is unknown.
	Have Have
}

// Have describes a file already in the library, to tell whether a release
// would be an upgrade of it.
type Have struct {
	// Resolution is "" when unknown, which means no file to beat.
	Resolution string
	// Source is the release's source word, such as WEB-DL or BluRay; "" when
	// unknown.
	Source string
	// HDR is whether the file is HDR10, HDR10+ or HLG.
	HDR bool
}

// IsBluRay tells whether a source, as Parse names it, is a disc's: BluRay,
// UHD.BluRay, BDRip, BRRip or a BD remux.
func IsBluRay(source string) bool {
	s := strings.ToLower(source)
	return strings.Contains(s, "bluray") || strings.Contains(s, "bdrip") ||
		strings.Contains(s, "brrip") || strings.Contains(s, "bdremux")
}

// services4K are the streaming services that offer 4K, as release names
// name them: a 2160p release from one is the service's own 4K. Anime
// services such as Crunchyroll stream 1080p at most.
var services4K = map[string]bool{
	"AMZN": true, "NF": true, "ATVP": true, "DSNP": true, "DSNY": true, "HMAX": true, "MAX": true,
	"HULU": true, "PMTP": true, "PCOK": true, "ITUNES": true, "STAN": true, "SKST": true, "CRAV": true,
	"MA": true, "VUDU": true,
}

// servicesHD are streaming services that stream 1080p at most, as release
// names name them: a 2160p release from one is an upscale.
var servicesHD = map[string]bool{"CR": true, "FUNI": true, "HIDI": true, "HIDIVE": true, "ADN": true, "VRV": true}

// upscaledFromHD tells whether a release is in 2160p though its service
// streams 1080p at most.
func upscaledFromHD(in Info) bool {
	return strings.EqualFold(in.Resolution, "2160p") && servicesHD[strings.ToUpper(in.Service)]
}

// native4K tells whether a 2160p release shows it was made in 4K: from a
// streaming service that offers 4K, or from a UHD BluRay.
func native4K(in Info) bool {
	return IsBluRay(in.Source) || IsWeb(in.Source) && services4K[strings.ToUpper(in.Service)]
}

// IsWeb tells whether a source, as Parse names it, is a streaming
// service's: WEB, WEB-DL or WEBRip.
func IsWeb(source string) bool {
	return strings.Contains(strings.ToLower(source), "web")
}

// better tells whether a release of resolution rank rank, with have the rank
// of the file's resolution in the quality (-1 when it is not in it),
// improves on the file h under the upgrade options of q. In the same
// resolution it takes a BluRay over a WEB file, or HDR over a file without
// it, when q asks to.
func (h Have) better(q config.Quality, in Info, rank, have int) bool {
	if rank > have {
		return true
	}
	if rank < have {
		return false
	}
	if q.UpgradeToBluRay && IsWeb(h.Source) && IsBluRay(in.Source) {
		return true
	}
	return q.UpgradeToHDR && !h.HDR && in.HDR
}

// Query is the text sent to the indexers.
func (w Want) Query() string { return w.query(w.Title) }

// Queries are the searches to run: one for the title and one per alias
// that differs from it by more than punctuation.
func (w Want) Queries() []string {
	var out []string
	seen := map[string]bool{}
	for _, title := range append([]string{w.Title}, w.Aliases...) {
		if q := w.query(title); !seen[normalize(q)] {
			seen[normalize(q)] = true
			out = append(out, q)
		}
	}
	return out
}

// AbsoluteQueries are the searches for an episode by its absolute number,
// as fansubs of anime are named ("[Group] Show - 05"): one per title, none
// for a movie, a season or an episode without one.
func (w Want) AbsoluteQueries() []string {
	if !w.Show || w.Episode == 0 || w.Absolute == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, title := range append([]string{w.Title}, w.Aliases...) {
		q := fmt.Sprintf("%s %02d", cleanTitle(title), w.Absolute)
		if !seen[normalize(q)] {
			seen[normalize(q)] = true
			out = append(out, q)
		}
	}
	return out
}

// cleanTitle leaves out apostrophes: release names do ("Journeys" for
// "Journey's"), and indexers match words literally, so keeping them finds
// nothing.
func cleanTitle(title string) string {
	return strings.NewReplacer("'", "", "’", "").Replace(title)
}

// sameEpisode tells whether a release is of the season or episode wanted:
// by its season and episode, or with no season, by its absolute number.
func (w Want) sameEpisode(in Info) bool {
	if in.Season == w.Season && in.Episode == w.Episode {
		return true
	}
	return w.Episode > 0 && w.Absolute > 0 && in.Season == 0 && in.Episode == w.Absolute
}

func (w Want) query(title string) string {
	title = cleanTitle(title)
	switch {
	case !w.Show:
		return fmt.Sprintf("%s %d", title, w.Year)
	case w.Episode == 0:
		return fmt.Sprintf("%s S%02d", title, w.Season)
	default:
		return fmt.Sprintf("%s S%02dE%02d", title, w.Season, w.Episode)
	}
}

type Candidate struct {
	torznab.Release
	Info Info
	// Reject is empty for acceptable releases, otherwise the reason.
	Reject string
	score  int
}

// Rank parses and judges every release. Acceptable ones come first, best
// first; rejected ones follow so they can be shown with their reason.
func Rank(q config.Quality, w Want, rels []torznab.Release, blocked func(name string) bool) []Candidate {
	seen := map[string]bool{}
	var out []Candidate
	// The groups with a 2160p release of what is wanted: two or more
	// vouch for each other's being made in 4K, as an upscale is most often
	// one group's.
	groups4K := map[string]bool{}
	for _, r := range rels {
		in := Parse(r.Title)
		if strings.EqualFold(in.Resolution, "2160p") && !in.Upscaled && !upscaledFromHD(in) && in.Group != "" &&
			!blockedGroup(q, in.Group) && sameTitle(w, in) && w.sameEpisode(in) {
			groups4K[strings.ToLower(in.Group)] = true
		}
	}
	for _, r := range rels {
		if seen[r.Title] {
			continue
		}
		seen[r.Title] = true
		c := Candidate{Release: r, Info: Parse(r.Title)}
		// A title ending in a number, like "Blade Runner 2049", can be parsed
		// as a shorter title and a year when the release has no real year.
		if in := c.Info; in.Year != 0 && normalize(fmt.Sprintf("%s %d", in.Title, in.Year)) == normalize(w.Title) {
			c.Info.Title, c.Info.Year = fmt.Sprintf("%s %d", in.Title, in.Year), 0
		}
		c.Reject, c.score = judge(q, w, c, blocked, len(groups4K))
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Reject == "") != (out[j].Reject == "") {
			return out[i].Reject == ""
		}
		return out[i].score > out[j].score
	})
	return out
}

func blockedGroup(q config.Quality, group string) bool {
	return group != "" && slices.ContainsFunc(q.BlockedGroups, func(g string) bool { return strings.EqualFold(g, group) })
}

// tooLarge says why a release of size bytes is larger than the quality
// allows for w, or "" when it is not. A size per minute of runtime decides
// when it is set and the runtime is known, as it fits what the release
// holds; the size per movie or episode is for when either is missing.
func tooLarge(q config.Quality, w Want, size int64) string {
	gb := float64(size) / (1 << 30)
	perMinute := q.MaxMovieMBPerMinute
	if w.Show {
		perMinute = q.MaxEpisodeMBPerMinute
	}
	if perMinute > 0 && w.Runtime > 0 {
		limit := perMinute * float64(w.Runtime) / 1024
		if gb > limit {
			return fmt.Sprintf("too large (%.1f GB > %.1f GB for %d min)", gb, limit, w.Runtime)
		}
		return ""
	}
	limit := q.MaxMovieGB
	if w.Show {
		limit = q.MaxEpisodeGB * float64(max(w.Count, 1))
	}
	if limit > 0 && gb > limit {
		return fmt.Sprintf("too large (%.1f GB > %.1f GB)", gb, limit)
	}
	return ""
}

// judge tells whether a release is acceptable, and how good it is. groups4K
// is how many groups have a 2160p release of what is wanted.
func judge(q config.Quality, w Want, c Candidate, blocked func(string) bool, groups4K int) (reject string, score int) {
	in := c.Info
	if !sameTitle(w, in) {
		return fmt.Sprintf("title %q does not match", in.Title), 0
	}
	if w.Show {
		if !w.sameEpisode(in) {
			return "wrong season/episode", 0
		}
	} else {
		if in.Season != 0 || in.Episode != 0 {
			return "is a TV release", 0
		}
		if in.Year != 0 && (in.Year < w.Year-1 || in.Year > w.Year+1) {
			return fmt.Sprintf("year %d does not match", in.Year), 0
		}
	}

	if preRelease[in.Source] {
		return "a cinema copy or screener (" + in.Source + ")", 0
	}
	if in.Remux {
		return "a remux", 0
	}
	if in.DV && !in.HDR {
		return "Dolby Vision without HDR, which other screens show with wrong colours", 0
	}
	if in.Upscaled {
		return "upscaled or regraded, not made in its resolution", 0
	}
	if upscaledFromHD(in) {
		return "upscaled: 2160p from " + in.Service + ", which streams 1080p at most", 0
	}
	if blockedGroup(q, in.Group) {
		return "from " + in.Group + ", a blocked group", 0
	}

	rank := -1
	for i, res := range q.Resolutions {
		if strings.EqualFold(res, in.Resolution) {
			rank = len(q.Resolutions) - i
		}
	}
	if rank < 0 {
		if in.Resolution == "" {
			return "unknown resolution", 0
		}
		return "resolution " + in.Resolution + " not accepted", 0
	}
	native := strings.EqualFold(in.Resolution, "2160p") && native4K(in)
	if strings.EqualFold(in.Resolution, "2160p") && !native && !q.AllowUnverified4K && groups4K < 2 {
		return "2160p with no sign it was made in 4K: not from a 4K streaming service or a UHD BluRay, and no other group has it in 2160p", 0
	}
	if w.Have.Resolution != "" {
		have := -1
		for i, res := range q.Resolutions {
			if strings.EqualFold(res, w.Have.Resolution) {
				have = len(q.Resolutions) - i
			}
		}
		if !w.Have.better(q, in, rank, have) {
			return "not better than the " + w.Have.Resolution + " file you have", 0
		}
	}

	if why := tooLarge(q, w, c.Size); why != "" {
		return why, 0
	}
	if c.Seeders >= 0 && c.Seeders < q.MinSeeders {
		return fmt.Sprintf("only %d seeders", c.Seeders), 0
	}
	if blocked != nil && blocked(c.Title) {
		return "blocklisted", 0
	}

	// Resolution dominates, then a preferred language, then a 2160p that
	// shows it was made in 4K, then the preferred codec, then HDR, then a
	// PROPER, then seeders. A dub, when avoided, ranks below every release
	// that is not one. Each weight is larger than all the lower ones added
	// together (seeders are capped at 499), so a pile of small things can
	// never outweigh a bigger one.
	const (
		weightProper   = 500
		weightHDR      = 1000
		weightCodec    = 2000
		weightNative   = 4000
		weightLanguage = 8000
		weightRes      = 16000
	)
	score = rank * weightRes
	if q.AvoidDubbed && in.Dubbed {
		score -= (len(q.Resolutions) + 1) * weightRes
	}
	for _, l := range in.Languages {
		if slices.Contains(q.PreferLanguages, l) {
			score += weightLanguage
			break
		}
	}
	if native {
		score += weightNative
	}
	for _, codec := range q.PreferCodecs {
		if strings.Contains(strings.ToLower(in.Codec), strings.ToLower(codec)) {
			score += weightCodec
			break
		}
	}
	if in.HDR {
		score += weightHDR
	}
	if in.Proper {
		score += weightProper
	}
	score += min(max(c.Seeders, 0), 499)
	return "", score
}

// Matches reports whether a release, parsed, is of what is wanted by its
// title: cheaply, before ranking a long list such as an RSS feed's.
func Matches(w Want, in Info) bool { return sameTitle(w, in) }

// sameTitle compares titles ignoring case and punctuation, accepting the
// title or any alias. Releases often carry the year as part of the title
// ("Doctor Who 2005"), so both forms count.
func sameTitle(w Want, in Info) bool {
	got := normalize(in.Title)
	if got == "" {
		return false
	}
	gotYear := normalize(fmt.Sprintf("%s %d", in.Title, in.Year))
	for _, title := range append([]string{w.Title}, w.Aliases...) {
		want := normalize(title)
		wantYear := normalize(fmt.Sprintf("%s %d", title, w.Year))
		if got == want || got == wantYear || gotYear == wantYear {
			return true
		}
	}
	return false
}

func normalize(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "&", "and")
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

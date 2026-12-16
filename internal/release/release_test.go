package release

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"unified/internal/config"
	"unified/internal/torznab"
)

const gb = 1 << 30

var quality = config.Quality{
	Resolutions:  []string{"1080p", "720p"},
	PreferCodecs: []string{"x265"},
	MaxMovieGB:   20,
	MaxEpisodeGB: 5,
	MinSeeders:   2,
}

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		want Info
	}{
		{"The.Show.S02E05.1080p.WEB-DL.x265-GROUP",
			Info{Title: "The Show", Season: 2, Episode: 5, Resolution: "1080p", Source: "WEB-DL", Codec: "x265", Group: "GROUP"}},
		{"Severance.S02.720p.WEB-DL.x264-GRP",
			Info{Title: "Severance", Season: 2, Resolution: "720p", Source: "WEB-DL", Codec: "x264", Group: "GRP"}},
		{"Blade.Runner.2049.2017.1080p.BluRay.x264-GRP",
			Info{Title: "Blade Runner 2049", Year: 2017, Resolution: "1080p", Source: "BluRay", Codec: "x264", Group: "GRP"}},
	}
	for _, tt := range tests {
		if got := Parse(tt.name); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Parse(%q)\n got %+v\nwant %+v", tt.name, got, tt.want)
		}
	}
}

func TestQuery(t *testing.T) {
	tests := []struct {
		w    Want
		want string
	}{
		{Want{Title: "Blade Runner 2049", Year: 2017}, "Blade Runner 2049 2017"},
		{Want{Title: "Severance", Show: true, Season: 2}, "Severance S02"},
		{Want{Title: "Severance", Show: true, Season: 2, Episode: 5}, "Severance S02E05"},
		{Want{Title: "Frieren: Beyond Journey's End", Show: true, Season: 1, Episode: 5}, "Frieren: Beyond Journeys End S01E05"},
	}
	for _, tt := range tests {
		if got := tt.w.Query(); got != tt.want {
			t.Errorf("%+v.Query() = %q, want %q", tt.w, got, tt.want)
		}
	}
}

func TestQueriesAndAliases(t *testing.T) {
	w := Want{
		Title: "Frieren: Beyond Journey's End", Aliases: []string{"Frieren Beyond Journeys End", "Sousou no Frieren"},
		Show: true, Season: 2, Episode: 5,
	}
	got := w.Queries()
	if len(got) != 2 || got[1] != "Sousou no Frieren S02E05" {
		t.Errorf("Queries() = %q, want the title and the one alias that differs", got)
	}
	q := config.Quality{Resolutions: []string{"1080p"}}
	c := Rank(q, w, []torznab.Release{{Title: "Sousou.no.Frieren.S02E05.1080p.WEB.x264-GRP", Seeders: -1}}, nil)
	if c[0].Reject != "" {
		t.Errorf("release under an alias rejected: %s", c[0].Reject)
	}
}

func TestRankOrder(t *testing.T) {
	w := Want{Title: "Severance", Year: 2022, Show: true, Season: 2, Episode: 5}
	rels := []torznab.Release{
		{Title: "Severance.S02E05.720p.WEB-DL.x265-A", Seeders: 400, Size: gb},
		{Title: "Severance.S02E05.1080p.WEB-DL.x264-B", Seeders: 300, Size: gb},
		{Title: "Severance.S02E06.1080p.WEB-DL.x265-C", Seeders: 999, Size: gb},
		{Title: "Severance.S02E05.1080p.WEB-DL.x265-D", Seeders: 10, Size: gb},
		{Title: "Severance.S02E05.1080p.WEB-DL.x265-E", Seeders: 20, Size: gb},
	}
	got := Rank(quality, w, rels, nil)

	// Resolution beats codec, codec beats seeders, rejected come last.
	want := []string{
		"Severance.S02E05.1080p.WEB-DL.x265-E",
		"Severance.S02E05.1080p.WEB-DL.x265-D",
		"Severance.S02E05.1080p.WEB-DL.x264-B",
		"Severance.S02E05.720p.WEB-DL.x265-A",
		"Severance.S02E06.1080p.WEB-DL.x265-C",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d candidates, want %d", len(got), len(want))
	}
	for i, c := range got {
		if c.Title != want[i] {
			t.Errorf("position %d = %q (%s), want %q", i, c.Title, c.Reject, want[i])
		}
	}
	if got[4].Reject == "" {
		t.Errorf("wrong episode was accepted")
	}
}

func TestRankDeduplicates(t *testing.T) {
	w := Want{Title: "Severance", Year: 2022, Show: true, Season: 2, Episode: 5}
	r := torznab.Release{Title: "Severance.S02E05.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: gb}
	if got := Rank(quality, w, []torznab.Release{r, r}, nil); len(got) != 1 {
		t.Errorf("got %d candidates for one release listed twice, want 1", len(got))
	}
}

func TestReject(t *testing.T) {
	movie := Want{Title: "Blade Runner 2049", Year: 2017}
	episode := Want{Title: "Severance", Year: 2022, Show: true, Season: 2, Episode: 5}
	pack := Want{Title: "Severance", Year: 2022, Show: true, Season: 2, Count: 10}

	tests := []struct {
		desc    string
		w       Want
		rel     torznab.Release
		blocked bool
		reject  string // substring of the reason; "" means accepted
	}{
		{"good movie", movie, torznab.Release{Title: "Blade.Runner.2049.2017.1080p.BluRay.x265-GRP", Seeders: 10, Size: 10 * gb}, false, ""},
		{"number in title taken for a year", movie, torznab.Release{Title: "Blade.Runner.2049.1080p.BluRay.x265-GRP", Seeders: 10, Size: gb}, false, ""},
		{"year off by one is fine", movie, torznab.Release{Title: "Blade.Runner.2049.2018.1080p.BluRay.x265-GRP", Seeders: 10, Size: gb}, false, ""},
		{"year off by two", movie, torznab.Release{Title: "Blade.Runner.2049.2019.1080p.BluRay.x265-GRP", Seeders: 10, Size: gb}, false, "year"},
		{"other title", movie, torznab.Release{Title: "Blade.Runner.1982.1080p.BluRay.x265-GRP", Seeders: 10, Size: gb}, false, "title"},
		{"tv release for a movie", Want{Title: "Fargo", Year: 1996}, torznab.Release{Title: "Fargo.S01E01.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: gb}, false, "TV release"},
		{"resolution not accepted", movie, torznab.Release{Title: "Blade.Runner.2049.2017.2160p.BluRay.x265-GRP", Seeders: 10, Size: gb}, false, "resolution 2160p"},
		{"unknown resolution", movie, torznab.Release{Title: "Blade.Runner.2049.2017.BluRay.x265-GRP", Seeders: 10, Size: gb}, false, "unknown resolution"},
		{"movie too large", movie, torznab.Release{Title: "Blade.Runner.2049.2017.1080p.BluRay.x265-GRP", Seeders: 10, Size: 21 * gb}, false, "too large"},
		{"too few seeders", movie, torznab.Release{Title: "Blade.Runner.2049.2017.1080p.BluRay.x265-GRP", Seeders: 1, Size: gb}, false, "seeders"},
		{"unknown seeders are allowed", movie, torznab.Release{Title: "Blade.Runner.2049.2017.1080p.BluRay.x265-GRP", Seeders: -1, Size: gb}, false, ""},
		{"blocklisted", movie, torznab.Release{Title: "Blade.Runner.2049.2017.1080p.BluRay.x265-GRP", Seeders: 10, Size: gb}, true, "blocklisted"},

		{"good episode", episode, torznab.Release{Title: "Severance.S02E05.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: gb}, false, ""},
		{"title with year", episode, torznab.Release{Title: "Severance.2022.S02E05.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: gb}, false, ""},
		{"punctuation and case ignored", Want{Title: "Law & Order", Year: 1990, Show: true, Season: 1, Episode: 1},
			torznab.Release{Title: "law.and.order.S01E01.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: gb}, false, ""},
		{"wrong episode", episode, torznab.Release{Title: "Severance.S02E06.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: gb}, false, "season/episode"},
		{"pack when episode wanted", episode, torznab.Release{Title: "Severance.S02.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: gb}, false, "season/episode"},
		{"episode too large", episode, torznab.Release{Title: "Severance.S02E05.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: 6 * gb}, false, "too large"},

		{"pack within limit", pack, torznab.Release{Title: "Severance.S02.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: 45 * gb}, false, ""},
		{"pack too large", pack, torznab.Release{Title: "Severance.S02.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: 51 * gb}, false, "too large"},
		{"episode when pack wanted", pack, torznab.Release{Title: "Severance.S02E05.1080p.WEB-DL.x265-GRP", Seeders: 10, Size: gb}, false, "season/episode"},
	}
	for _, tt := range tests {
		blocked := func(string) bool { return tt.blocked }
		got := Rank(quality, tt.w, []torznab.Release{tt.rel}, blocked)[0]
		switch {
		case tt.reject == "" && got.Reject != "":
			t.Errorf("%s: rejected (%s), want accepted", tt.desc, got.Reject)
		case tt.reject != "" && !strings.Contains(got.Reject, tt.reject):
			t.Errorf("%s: reject = %q, want it to mention %q", tt.desc, got.Reject, tt.reject)
		}
	}
}

func TestSourceAndHDRRules(t *testing.T) {
	movie := Want{Title: "Dune Part Two", Year: 2024}
	q := config.Quality{Resolutions: []string{"2160p", "1080p"}, PreferCodecs: []string{"x265"}, MinSeeders: 1, AllowUnverified4K: true}
	judgeOne := func(name string) Candidate {
		return Rank(q, movie, []torznab.Release{{Title: name, Seeders: 50, Size: gb}}, nil)[0]
	}
	for name, want := range map[string]string{
		// Copies from before the home release.
		"Dune.Part.Two.2024.1080p.HDCAM.x264-GRP":    "cinema copy",
		"Dune Part Two 2024 CAM x264":                "cinema copy",
		"Dune.Part.Two.2024.CAMRip.x264-GRP":         "cinema copy",
		"Dune.Part.Two.2024.1080p.TELESYNC.x264-GRP": "cinema copy",
		"Dune.Part.Two.2024.1080p.HDTS.x264-GRP":     "cinema copy",
		"Dune.Part.Two.2024.1080p.HDTC.x264-GRP":     "cinema copy",
		"Dune.Part.Two.2024.1080p.DVDSCR.x264-GRP":   "cinema copy",
		"Dune.Part.Two.2024.1080p.WEBSCREENER.x264":  "cinema copy",
		"Dune.Part.Two.2024.1080p.SCREENER.x264-GRP": "cinema copy",
		// Remuxes.
		"Dune.Part.Two.2024.2160p.UHD.BluRay.REMUX.HEVC-GRP": "remux",
		"Dune.Part.Two.2024.1080p.BDRemux.AVC-GRP":           "remux",
		// Dolby Vision alone.
		"Dune.Part.Two.2024.2160p.WEB-DL.DV.H265-GRP":           "Dolby Vision",
		"Dune.Part.Two.2024.2160p.WEB-DL.DoVi.H265-GRP":         "Dolby Vision",
		"Dune.Part.Two.2024.2160p.WEB-DL.Dolby.Vision.H265-GRP": "Dolby Vision",
		// Not HDR, though the parser calls 10-bit colour HDR10.
		"Dune.Part.Two.2024.2160p.WEB-DL.DV.10bit.H265-GRP": "Dolby Vision",
		// Fine: DV with HDR to fall back on, plain HDR, and groups whose
		// names look like sources.
		"Dune.Part.Two.2024.2160p.WEB-DL.DV.HDR.H265-GRP":       "",
		"Dune.Part.Two.2024.2160p.WEB-DL.DoVi.HDR10.H265-GRP":   "",
		"Dune.Part.Two.2024.2160p.WEB-DL.HDR10Plus.H265-GRP":    "",
		"Dune.Part.Two.2024.1080p.WEB-DL.x264-TSG":              "",
		"Dune.Part.Two.2024.1080p.BluRay.x264-TS":               "",
		"Dune.Part.Two.2024.1080p.WEB-DL.DDP5.1.Atmos.H.264-DV": "",
	} {
		c := judgeOne(name)
		if want == "" && c.Reject != "" || want != "" && !strings.Contains(c.Reject, want) {
			t.Errorf("%s: rejected %q, want %q", name, c.Reject, want)
		}
	}

	for name, hdr := range map[string]bool{
		"Dune.Part.Two.2024.2160p.WEB-DL.HDR.H265-GRP":    true,
		"Dune.Part.Two.2024.2160p.WEB-DL.HDR10+.H265-GRP": true,
		"Dune.Part.Two.2024.2160p.WEB-DL.HLG.H265-GRP":    true,
		"Dune.Part.Two.2024.1080p.WEB-DL.10bit.x265-GRP":  false,
		"Dune.Part.Two.2024.1080p.BluRay.Hi10P.x264-GRP":  false,
		"Dune.Part.Two.2024.1080p.WEB-DL.x264-HDR":        false, // a group's name
	} {
		if got := Parse(name).HDR; got != hdr {
			t.Errorf("%s: HDR %v, want %v", name, got, hdr)
		}
	}

	// HDR comes after resolution and the preferred codec, before seeders.
	got := Rank(q, movie, []torznab.Release{
		{Title: "Dune.Part.Two.2024.2160p.WEB-DL.x265-SDR", Seeders: 400, Size: gb},
		{Title: "Dune.Part.Two.2024.2160p.WEB-DL.HDR.x265-HDR", Seeders: 5, Size: gb},
		{Title: "Dune.Part.Two.2024.2160p.WEB-DL.HDR.x264-HDRAVC", Seeders: 400, Size: gb},
		{Title: "Dune.Part.Two.2024.1080p.WEB-DL.HDR.x265-LOWRES", Seeders: 400, Size: gb},
	}, nil)
	var order []string
	for _, c := range got {
		order = append(order, c.Info.Group)
	}
	if want := []string{"HDR", "SDR", "HDRAVC", "LOWRES"}; strings.Join(order, " ") != strings.Join(want, " ") {
		t.Errorf("order %v, want %v", order, want)
	}
}

func TestUpgradeOnlyBetter(t *testing.T) {
	q := config.Quality{Resolutions: []string{"2160p", "1080p"}, MinSeeders: 1, AllowUnverified4K: true}
	rels := []torznab.Release{
		{Title: "Dune.Part.Two.2024.2160p.WEB-DL.HDR.x265-A", Seeders: 10, Size: gb},
		{Title: "Dune.Part.Two.2024.1080p.WEB-DL.x265-B", Seeders: 10, Size: gb},
	}
	verdicts := func(w Want) map[string]string {
		out := map[string]string{}
		for _, c := range Rank(q, w, rels, nil) {
			out[c.Info.Group] = c.Reject
		}
		return out
	}
	// Has 1080p: only 2160p is better.
	got := verdicts(Want{Title: "Dune Part Two", Year: 2024, Have: Have{Resolution: "1080p"}})
	if got["A"] != "" || !strings.Contains(got["B"], "not better than the 1080p") {
		t.Errorf("upgrade from 1080p: %v", got)
	}
	// Has 2160p under a profile without it, as when moving to a smaller
	// one: anything the profile accepts.
	q.Resolutions = []string{"1080p", "720p"}
	if got := verdicts(Want{Title: "Dune Part Two", Year: 2024, Have: Have{Resolution: "2160p"}}); got["B"] != "" {
		t.Errorf("down from 2160p: %v", got)
	}
}

func TestUpgradeSourceAndHDR(t *testing.T) {
	q := config.Quality{Resolutions: []string{"2160p", "1080p"}, MinSeeders: 1, AllowUnverified4K: true}
	rels := []torznab.Release{
		{Title: "Dune.Part.Two.2024.2160p.WEB-DL.x265-A", Seeders: 10, Size: gb},
		{Title: "Dune.Part.Two.2024.2160p.BluRay.x265-B", Seeders: 10, Size: gb},
		{Title: "Dune.Part.Two.2024.2160p.WEB-DL.HDR.x265-C", Seeders: 10, Size: gb},
		{Title: "Dune.Part.Two.2024.1080p.BluRay.x264-D", Seeders: 10, Size: gb},
	}
	taken := func(have Have) string {
		var out []string
		for _, c := range Rank(q, Want{Title: "Dune Part Two", Year: 2024, Have: have}, rels, nil) {
			if c.Reject == "" {
				out = append(out, c.Info.Group)
			}
		}
		sort.Strings(out)
		return strings.Join(out, "")
	}
	web := Have{Resolution: "2160p", Source: "WEB-DL"}
	// Without the options, only a more preferred resolution is better.
	if got := taken(web); got != "" {
		t.Errorf("no options: %q", got)
	}
	q.UpgradeToBluRay = true
	if got := taken(web); got != "B" {
		t.Errorf("to BluRay: %q", got)
	}
	// A BluRay file is not replaced by another.
	if got := taken(Have{Resolution: "2160p", Source: "BluRay"}); got != "" {
		t.Errorf("BluRay already: %q", got)
	}
	q.UpgradeToBluRay, q.UpgradeToHDR = false, true
	if got := taken(web); got != "C" {
		t.Errorf("to HDR: %q", got)
	}
	if got := taken(Have{Resolution: "2160p", Source: "WEB-DL", HDR: true}); got != "" {
		t.Errorf("HDR already: %q", got)
	}
	// A lower resolution is never better, whatever its source.
	q.UpgradeToBluRay = true
	if got := taken(Have{Resolution: "2160p", Source: "WEB-DL", HDR: true}); got != "B" {
		t.Errorf("both: %q", got)
	}
}

func TestIsSource(t *testing.T) {
	for src, want := range map[string][2]bool{
		"BluRay": {true, false}, "UHD.BluRay": {true, false}, "BDRiP": {true, false}, "BRRip": {true, false},
		"WEB": {false, true}, "WEB-DL": {false, true}, "WEBRiP": {false, true}, "HDTV": {false, false}, "": {false, false},
	} {
		if IsBluRay(src) != want[0] || IsWeb(src) != want[1] {
			t.Errorf("%q: bluray %v, web %v", src, IsBluRay(src), IsWeb(src))
		}
	}
}

func TestLanguagesDubsAndPropers(t *testing.T) {
	for name, want := range map[string]Info{
		"Film.2020.NORDiC.1080p.WEB-DL.H.264-GRP": {Languages: []string{"sv", "da", "no", "fi"}},
		"Film.2020.1080p.WEB-DL.DDP5.1.SWE.H.264": {Languages: []string{"sv"}},
		"Film.2020.1080p.WEB.h264.Swesub-GRP":     {Languages: []string{"sv"}},
		"Show.S01E03.DUBBED.1080p.WEB.H264-GRP":   {Dubbed: true},
		"Show.S01E03.1080p.CR.WEB-DL.DUAL.H264":   {},
		"Show.S01E02.REPACK.1080p.WEB.h264-GRP":   {Proper: true},
		"Show.S01E02.PROPER.1080p.WEB.h264-GRP":   {Proper: true},
		"Show.S01E02.REPACK2.1080p.WEB.h264-GRP":  {Proper: true},
	} {
		got := Parse(name)
		if !reflect.DeepEqual(got.Languages, want.Languages) || got.Dubbed != want.Dubbed || got.Proper != want.Proper {
			t.Errorf("%s: languages %v, dubbed %v, proper %v", name, got.Languages, got.Dubbed, got.Proper)
		}
	}

	// A preferred language comes after resolution, before codec and HDR;
	// a dub, avoided, after everything else.
	q := config.Quality{
		Resolutions: []string{"2160p", "1080p"}, PreferCodecs: []string{"x265"}, MinSeeders: 1,
		PreferLanguages: []string{"sv"}, AvoidDubbed: true,
	}
	got := Rank(q, Want{Title: "Film", Year: 2020}, []torznab.Release{
		{Title: "Film.2020.1080p.WEB-DL.HDR.x265-PLAIN", Seeders: 400, Size: gb},
		{Title: "Film.2020.NORDiC.1080p.WEB-DL.x264-NORDIC", Seeders: 5, Size: gb},
		{Title: "Film.2020.2160p.WEB-DL.DUBBED.x265-DUB", Seeders: 400, Size: gb},
		{Title: "Film.2020.2160p.WEB-DL.x264-TOP", Seeders: 5, Size: gb},
		{Title: "Film.2020.1080p.WEB-DL.x264-OLD", Seeders: 5, Size: gb},
		{Title: "Film.2020.REPACK.1080p.WEB-DL.x264-OLD", Seeders: 5, Size: gb},
	}, nil)
	var order []string
	for _, c := range got {
		order = append(order, c.Info.Group)
	}
	if want := "TOP NORDIC PLAIN OLD OLD DUB"; strings.Join(order, " ") != want {
		t.Errorf("order %v, want %s", order, want)
	}
	if !got[3].Info.Proper {
		t.Error("the REPACK does not come before the release it fixes")
	}
}

func TestUpscales(t *testing.T) {
	q := config.Quality{Resolutions: []string{"2160p", "1080p"}, MinSeeders: 1, BlockedGroups: []string{"fakes"}}
	ep := Want{Title: "Frieren", Show: true, Season: 1, Episode: 5}
	verdicts := func(rels ...string) map[string]string {
		var in []torznab.Release
		for _, r := range rels {
			in = append(in, torznab.Release{Title: r, Seeders: 10, Size: gb})
		}
		out := map[string]string{}
		for _, c := range Rank(q, ep, in, nil) {
			out[c.Title] = c.Reject
		}
		return out
	}
	for name, want := range verdicts(
		"Frieren.S01E05.2160p.AI.Upscale.WEB-DL.x265-A",
		"Frieren.S01E05.2160p.Upscaled.WEB-DL.x265-B",
		"Frieren.S01E05.1080p.UPSCALE.WEBRip.x265-C",
		"Frieren.S01E05.2160p.HMAX.WEB-DL.HDR.Regraded.x265-D",
		"Frieren.S01E05.1080p.WEB-DL.x265-FAKES",
		// Only one group has it in 2160p (the CR one is an upscale, which
		// vouches for nothing), and not from a 4K service.
		"Frieren.S01E05.2160p.WEB-DL.x265-LONE",
		"Frieren.S01E05.2160p.CR.WEB-DL.x265-ANIME",
		"Frieren.S01E05.1080p.CR.WEB-DL.x264-SUBS",
	) {
		reason := map[string]string{"A": "upscaled", "B": "upscaled", "C": "upscaled", "D": "upscaled",
			"FAKES": "blocked group", "LONE": "no sign it was made in 4K", "ANIME": "streams 1080p at most", "SUBS": ""}[Parse(name).Group]
		if reason == "" && want != "" || reason != "" && !strings.Contains(want, reason) {
			t.Errorf("%s: rejected %q, want %q", name, want, reason)
		}
	}

	// From a 4K service, or a UHD BluRay, or with a second group: taken.
	for _, rels := range [][]string{
		{"Frieren.S01E05.2160p.AMZN.WEB-DL.DDP2.0.H.265-VARYG"},
		{"Frieren.S01E05.2160p.MAX.WEB-DL.x265-GRP"},
		{"Frieren.S01E05.2160p.UHD.BluRay.x265-GRP"},
		{"Frieren.S01E05.2160p.WEB-DL.x265-ONE", "Frieren.S01E05.2160p.WEBRip.x265-TWO"},
	} {
		for name, reject := range verdicts(rels...) {
			if reject != "" {
				t.Errorf("%s: rejected %q", name, reject)
			}
		}
	}
	// A second group that is blocked, or an upscale, vouches for nothing.
	if got := verdicts("Frieren.S01E05.2160p.WEB-DL.x265-ONE", "Frieren.S01E05.2160p.WEB-DL.x265-FAKES",
		"Frieren.S01E05.2160p.Upscaled.WEB-DL.x265-TWO"); got["Frieren.S01E05.2160p.WEB-DL.x265-ONE"] == "" {
		t.Errorf("one real group: %v", got)
	}
	// Titles with tag-like words are not tags.
	if in := Parse("Mad.Max.Fury.Road.2015.2160p.WEB-DL-GRP"); in.Service != "" || in.Upscaled {
		t.Errorf("Mad Max: %+v", in)
	}
	if in := Parse("Upscale.Living.S01E01.1080p.WEB-DL-GRP"); in.Upscaled {
		t.Errorf("a title: %+v", in)
	}

	// Made in 4K ranks above the preferred codec, so the AMZN one wins.
	q.PreferCodecs = []string{"x265"}
	got := Rank(q, ep, []torznab.Release{
		{Title: "Frieren.S01E05.2160p.WEB-DL.x265-ONE", Seeders: 100, Size: gb},
		{Title: "Frieren.S01E05.2160p.WEB-DL.x265-TWO", Seeders: 100, Size: gb},
		{Title: "Frieren.S01E05.2160p.AMZN.WEB-DL.H.264-VARYG", Seeders: 5, Size: gb},
	}, nil)
	if got[0].Info.Group != "VARYG" {
		t.Errorf("best: %s", got[0].Title)
	}

	q.AllowUnverified4K = true
	if got := verdicts("Frieren.S01E05.2160p.WEB-DL.x265-LONE"); got["Frieren.S01E05.2160p.WEB-DL.x265-LONE"] != "" {
		t.Errorf("allowed unverified: %v", got)
	}
}

// Fansubs of anime number episodes from the start of the show, with no
// season: "[SubsPlease] Show - 28" is the 28th episode, whatever its season.
func TestAbsoluteNumbering(t *testing.T) {
	q := config.Quality{Resolutions: []string{"1080p"}}
	w := Want{Title: "Sousou no Frieren", Show: true, Season: 2, Episode: 1, Count: 1, Absolute: 29}
	rels := []torznab.Release{
		{Title: "[SubsPlease] Sousou no Frieren - 29 (1080p) [ABCD1234].mkv", Seeders: 10},
		{Title: "[SubsPlease] Sousou no Frieren - 01 (1080p) [ABCD1234].mkv", Seeders: 10},
		{Title: "Sousou.no.Frieren.S02E01.1080p.WEB-DL-GRP", Seeders: 10},
		{Title: "Sousou.no.Frieren.S01E29.1080p.WEB-DL-GRP", Seeders: 10},
	}
	ok := map[string]bool{}
	for _, c := range Rank(q, w, rels, nil) {
		ok[c.Title] = c.Reject == ""
	}
	if !ok[rels[0].Title] || ok[rels[1].Title] || !ok[rels[2].Title] || ok[rels[3].Title] {
		t.Errorf("accepted %v", ok)
	}
	// Not for a season, nor without an absolute number.
	pack := w
	pack.Episode, pack.Count = 0, 10
	if c := Rank(q, pack, rels[:1], nil); c[0].Reject == "" {
		t.Error("an episode taken for a season pack")
	}
	if got := w.AbsoluteQueries(); len(got) != 1 || got[0] != "Sousou no Frieren 29" {
		t.Errorf("queries %q", got)
	}
	w.Absolute = 0
	if c := Rank(q, w, rels[:1], nil); c[0].Reject == "" || w.AbsoluteQueries() != nil {
		t.Error("matched by absolute number without one")
	}
}

func TestRankStrictOrder(t *testing.T) {
	q := config.Quality{
		Resolutions: []string{"2160p", "1080p"}, PreferCodecs: []string{"x265"}, MinSeeders: 1,
		PreferLanguages: []string{"sv"}, AvoidDubbed: true, AllowUnverified4K: true,
	}
	for _, tt := range []struct {
		name         string
		first, later string
	}{
		{"codec, HDR and PROPER do not beat a native 4K",
			"Film.2020.2160p.AMZN.WEB-DL.x264-NATIVE",
			"Film.2020.PROPER.2160p.WEB-DL.HDR.x265-STACKED"},
		{"native 4K and codec do not beat a preferred language",
			"Film.2020.NORDiC.2160p.WEB-DL.x264-LANG",
			"Film.2020.2160p.AMZN.WEB-DL.x265-NATIVE"},
		{"a dub comes last even in the best resolution",
			"Film.2020.1080p.WEB-DL.x264-PLAIN",
			"Film.2020.DUBBED.2160p.AMZN.WEB-DL.HDR.x265-DUB"},
		{"codec beats HDR, PROPER and seeders",
			"Film.2020.1080p.WEB-DL.x265-CODEC",
			"Film.2020.PROPER.1080p.WEB-DL.HDR.x264-REST"},
		{"HDR beats PROPER and seeders",
			"Film.2020.1080p.WEB-DL.HDR.x264-HDR",
			"Film.2020.PROPER.1080p.WEB-DL.x264-REST"},
		{"PROPER beats seeders",
			"Film.2020.PROPER.1080p.WEB-DL.x264-PROPER",
			"Film.2020.1080p.WEB-DL.x264-REST"},
	} {
		// The better release has the fewest seeders, so only the order
		// of the rules can put it first.
		rels := []torznab.Release{{Title: tt.later, Seeders: 9999, Size: gb}, {Title: tt.first, Seeders: 1, Size: gb}}
		got := Rank(q, Want{Title: "Film", Year: 2020}, rels, nil)
		if got[0].Title != tt.first || got[0].Reject != "" || got[1].Reject != "" {
			t.Errorf("%s: got %q first (%q, %q), want %q", tt.name, got[0].Title, got[0].Reject, got[1].Reject, tt.first)
		}
	}

	// Seeders break a tie.
	got := Rank(q, Want{Title: "Film", Year: 2020}, []torznab.Release{
		{Title: "Film.2020.1080p.WEB-DL.x264-FEW", Seeders: 10, Size: gb},
		{Title: "Film.2020.1080p.WEB-DL.x264-MANY", Seeders: 300, Size: gb},
	}, nil)
	if got[0].Info.Group != "MANY" {
		t.Errorf("seeders did not break the tie: %s first", got[0].Info.Group)
	}
}

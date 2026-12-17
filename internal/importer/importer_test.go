package importer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unified/internal/config"
	"unified/internal/store"
)

func TestImportSeasonPack(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Startup: config.Startup{DownloadDir: filepath.Join(root, "dl"), TVDir: filepath.Join(root, "tv")}}
	files := []File{
		{Path: "Show.S02.1080p.WEB-DL-GRP/Show.S02E01.1080p.WEB-DL-GRP.mkv", Size: 10},
		{Path: "Show.S02.1080p.WEB-DL-GRP/Show.S02E02.1080p.WEB-DL-GRP.mkv", Size: 10},
		{Path: "Show.S02.1080p.WEB-DL-GRP/Sample/show.s02e01.sample.mkv", Size: 1},
		{Path: "Show.S02.1080p.WEB-DL-GRP/info.nfo", Size: 1},
	}
	for _, f := range files {
		p := filepath.Join(cfg.DownloadDir, f.Path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := store.Media{Kind: "show", Title: "Show: The Return", Year: 2020}
	items := []store.Item{
		{ID: 1, Season: 2, Episode: 1, Title: "Pilot?"},
		{ID: 2, Season: 2, Episode: 2},
		{ID: 3, Season: 2, Episode: 3}, // not in the pack
	}
	got, err := Import(cfg, m, items, "Show.S02.1080p.WEB-DL-GRP", files)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("imported %d items, want 2: %+v", len(got), got)
	}
	want := filepath.Join(cfg.TVDir, "Show The Return (2020)", "Season 02", "Show The Return - S02E01 - Pilot.mkv")
	if got[0].Dest != want {
		t.Errorf("dest = %q, want %q", got[0].Dest, want)
	}
	src, _ := os.Stat(filepath.Join(cfg.DownloadDir, files[0].Path))
	dst, err := os.Stat(want)
	if err != nil || !os.SameFile(src, dst) {
		t.Errorf("destination is not a hardlink of the source: %v", err)
	}
}

func TestImportSingleEpisodeNamedByTorrent(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Startup: config.Startup{DownloadDir: filepath.Join(root, "dl"), TVDir: filepath.Join(root, "tv")}}
	f := File{Path: "Show.S01E04.720p.HDTV-GRP/video.mkv", Size: 5}
	p := filepath.Join(cfg.DownloadDir, f.Path)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("x"), 0o644)

	m := store.Media{Kind: "show", Title: "Show", Year: 2019}
	got, err := Import(cfg, m, []store.Item{{ID: 7, Season: 1, Episode: 4}}, "Show.S01E04.720p.HDTV-GRP", []File{f})
	if err != nil || len(got) != 1 || got[0].ItemID != 7 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// Releases of a show with a scene mapping are named by the scene numbering.
func TestImportSceneNumbering(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Startup: config.Startup{DownloadDir: filepath.Join(root, "dl"), TVDir: filepath.Join(root, "tv")}}
	f := File{Path: "Frieren.Beyond.Journeys.End.S02E05.1080p.WEB.H264-GRP.mkv", Size: 5}
	os.MkdirAll(cfg.DownloadDir, 0o755)
	os.WriteFile(filepath.Join(cfg.DownloadDir, f.Path), []byte("x"), 0o644)

	m := store.Media{Kind: "show", Title: "Frieren", Year: 2023}
	items := []store.Item{{ID: 1, Season: 1, Episode: 33, SceneSeason: 2, SceneEpisode: 5}}
	got, err := Import(cfg, m, items, f.Path, []File{f})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v; want one import", got, err)
	}
	// The library keeps TMDB's numbering.
	if want := filepath.Join(cfg.TVDir, "Frieren (2023)", "Season 01", "Frieren - S01E33.mkv"); got[0].Dest != want {
		t.Errorf("dest = %q, want %q", got[0].Dest, want)
	}
}

func TestDelete(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Startup: config.Startup{DownloadDir: filepath.Join(root, "dl"), TVDir: filepath.Join(root, "tv"), MoviesDir: filepath.Join(root, "movies")}}
	write := func(p string) string {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	src := write(filepath.Join(cfg.DownloadDir, "Show.S01.Pack", "Show.S01E01.mkv"))
	lib := filepath.Join(cfg.TVDir, "Show (2020)", "Season 01", "Show - S01E01.mkv")
	if err := link(src, lib); err != nil {
		t.Fatal(err)
	}
	other := write(filepath.Join(cfg.TVDir, "Other (2019)", "Season 01", "Other - S01E01.mkv"))
	partial := write(filepath.Join(cfg.DownloadDir, "Show.S01E02", "Show.S01E02.mkv"))
	outside := write(filepath.Join(root, "elsewhere.mkv"))

	err := Delete(cfg, []string{lib, outside}, []string{partial})
	if err == nil {
		t.Error("deleting a file outside the library gave no error")
	}
	for _, p := range []string{lib, src, partial, filepath.Join(cfg.TVDir, "Show (2020)"), filepath.Join(cfg.DownloadDir, "Show.S01.Pack")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists", p)
		}
	}
	for _, p := range []string{other, outside, cfg.TVDir, cfg.DownloadDir} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was deleted: %v", p, err)
		}
	}
}

func TestImportSubtitles(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Startup: config.Startup{DownloadDir: filepath.Join(root, "dl"), TVDir: filepath.Join(root, "tv")}}
	files := []File{
		{Path: "Show.S01.Pack/Show.S01E01.mkv", Size: 10},
		{Path: "Show.S01.Pack/Show.S01E01.en.srt", Size: 1},
		{Path: "Show.S01.Pack/Show.S01E02.mkv", Size: 10},
		{Path: "Show.S01.Pack/Subs/Show.S01E02/2_English.srt", Size: 1},
		{Path: "Show.S01.Pack/Subs/Show.S01E02/3_English [SDH].srt", Size: 1},
		{Path: "Show.S01.Pack/Subs/Show.S01E02/4_Swedish.Forced.srt", Size: 1},
		{Path: "Show.S01.Pack/Subs/Show.S01E02/5_English.srt", Size: 1},
		{Path: "Show.S01.Pack/Subs/Show.S01E03/2_English.srt", Size: 1}, // its episode is not wanted
	}
	for _, f := range files {
		p := filepath.Join(cfg.DownloadDir, f.Path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	season := filepath.Join(cfg.TVDir, "Show (2020)", "Season 01")
	// Left over from an earlier release of episode 1.
	stale := filepath.Join(season, "Show - S01E01.fr.srt")
	os.MkdirAll(season, 0o755)
	os.WriteFile(stale, []byte("old"), 0o644)

	m := store.Media{Kind: "show", Title: "Show", Year: 2020}
	items := []store.Item{{ID: 1, Season: 1, Episode: 1}, {ID: 2, Season: 1, Episode: 2}}
	if _, err := Import(cfg, m, items, "Show.S01.Pack", files); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(season)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{
		"Show - S01E01.en.srt",
		"Show - S01E01.mkv",
		"Show - S01E02.2.en.srt",
		"Show - S01E02.en.sdh.srt",
		"Show - S01E02.en.srt",
		"Show - S01E02.mkv",
		"Show - S01E02.sv.forced.srt",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("library has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Deleting the videos takes their subtitles, and the downloaded copies, with them.
	err := Delete(cfg, []string{filepath.Join(season, "Show - S01E01.mkv"), filepath.Join(season, "Show - S01E02.mkv")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(season); !os.IsNotExist(err) {
		t.Errorf("season directory still exists")
	}
	if _, err := os.Stat(filepath.Join(cfg.DownloadDir, files[3].Path)); !os.IsNotExist(err) {
		t.Errorf("downloaded subtitle still exists")
	}
}

func TestSubtitleName(t *testing.T) {
	for _, c := range []struct{ video, sub, want string }{
		{"It.2017/It.2017.mkv", "It.2017/It.2017.srt", "It (2017).srt"},
		{"It.2017/It.2017.mkv", "It.2017/It.2017.eng.HI.srt", "It (2017).en.sdh.srt"},
		{"M/M.mkv", "M/Subs/English (Forced).ass", "It (2017).en.forced.ass"},
		{"M/M.mkv", "M/Subs/Movie.2017.1080p.srt", "It (2017).srt"},
		{"M/M.mkv", "M/Subs/svenska.SRT", "It (2017).sv.srt"},
	} {
		if got := subtitleName("It (2017)", c.video, c.sub, map[string]bool{}); got != c.want {
			t.Errorf("subtitleName(%q) = %q, want %q", c.sub, got, c.want)
		}
	}
}

func TestRemoveReplaced(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{Startup: config.Startup{DownloadDir: filepath.Join(dir, "dl"), MoviesDir: filepath.Join(dir, "movies"), TVDir: filepath.Join(dir, "tv")}}
	old := filepath.Join(cfg.MoviesDir, "Film (2020)", "Film (2020).mp4")
	seed := filepath.Join(cfg.DownloadDir, "Film.2020.720p", "film.mp4")
	for _, p := range []string{old, seed} {
		os.MkdirAll(filepath.Dir(p), 0o755)
	}
	os.WriteFile(seed, []byte("video"), 0o644)
	os.Link(seed, old)
	// The new one, named alike: the subtitle beside them is the one its
	// import placed, and stays.
	os.WriteFile(filepath.Join(filepath.Dir(old), "Film (2020).sv.srt"), nil, 0o644)
	os.WriteFile(filepath.Join(filepath.Dir(old), "Film (2020).mkv"), nil, 0o644)
	// One replaced by a file of another name takes its subtitles with it.
	other := filepath.Join(cfg.MoviesDir, "Other (2021)", "Other (2021) [720p].mp4")
	os.MkdirAll(filepath.Dir(other), 0o755)
	os.WriteFile(other, []byte("video"), 0o644)
	os.WriteFile(filepath.Join(filepath.Dir(other), "Other (2021) [720p].en.srt"), nil, 0o644)
	os.WriteFile(filepath.Join(filepath.Dir(other), "Other (2021) [1080p].mkv"), nil, 0o644)

	for _, p := range []string{old, other} {
		if err := RemoveReplaced(cfg, p); err != nil {
			t.Fatal(err)
		}
	}
	for p, want := range map[string]bool{
		old: false, filepath.Join(filepath.Dir(old), "Film (2020).sv.srt"): true,
		filepath.Join(filepath.Dir(old), "Film (2020).mkv"): true, seed: true,
		other: false, filepath.Join(filepath.Dir(other), "Other (2021) [720p].en.srt"): false,
		filepath.Join(filepath.Dir(other), "Other (2021) [1080p].mkv"): true,
	} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s exists: %v, want %v", p, err == nil, want)
		}
	}
	if err := RemoveReplaced(cfg, seed); err == nil {
		t.Error("removed a file outside the library")
	}
}

// leftovers lists the temporary files link left in a directory.
func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || strings.HasSuffix(e.Name(), ".part") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestLinkReplaces(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "dl", "Film.2020.2160p.mkv")
	dst := filepath.Join(dir, "movies", "Film (2020)", "Film (2020).mkv")
	for p, content := range map[string]string{src: "new", dst: "old"} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	// Twice: the second time it is in place already.
	for range 2 {
		if err := link(src, dst); err != nil {
			t.Fatal(err)
		}
		s, _ := os.Stat(src)
		d, err := os.Stat(dst)
		if err != nil || !os.SameFile(s, d) {
			t.Errorf("destination is not a hardlink of the source: %v", err)
		}
		if l := leftovers(t, filepath.Dir(dst)); len(l) > 0 {
			t.Errorf("left behind %v", l)
		}
	}
}

// When the replacement cannot be made, the library keeps the file it had.
func TestLinkFailureKeepsOld(t *testing.T) {
	t.Cleanup(func() { linkFile = os.Link })
	dir := t.TempDir()
	dst := filepath.Join(dir, "movies", "Film (2020)", "Film (2020).mkv")
	src := filepath.Join(dir, "dl", "Film.2020.2160p.mkv")
	os.MkdirAll(filepath.Dir(src), 0o755)
	os.WriteFile(src, []byte("new"), 0o644)
	// A directory cannot be hardlinked, and opens but fails to read, so the
	// copy fails partway, after its temporary file was made.
	unreadable := filepath.Join(dir, "dl", "Film.2020.Pack")
	os.MkdirAll(unreadable, 0o755)

	for name, c := range map[string]struct {
		src  string
		copy bool
		// The destination is a directory, so the rename fails once the
		// replacement is made.
		dir bool
	}{
		"missing source":        {src: filepath.Join(dir, "dl", "gone.mkv")},
		"failed copy":           {src: unreadable},
		"failed rename of link": {src: src, dir: true},
		"failed rename of copy": {src: src, dir: true, copy: true},
	} {
		os.RemoveAll(filepath.Dir(dst))
		os.MkdirAll(filepath.Dir(dst), 0o755)
		old := dst
		if c.dir {
			old = filepath.Join(dst, "inside")
			os.MkdirAll(dst, 0o755)
		}
		os.WriteFile(old, []byte("old"), 0o644)
		linkFile = os.Link
		if c.copy {
			linkFile = func(string, string) error { return errors.New("cross-device link") }
		}
		if err := link(c.src, dst); err == nil {
			t.Errorf("%s: no error", name)
		}
		if b, err := os.ReadFile(old); string(b) != "old" {
			t.Errorf("%s: the old file has %q, %v", name, b, err)
		}
		if l := leftovers(t, filepath.Dir(dst)); len(l) > 0 {
			t.Errorf("%s: left behind %v", name, l)
		}
	}
}

// Across filesystems, where hardlinks fail, the file is copied.
func TestLinkCopies(t *testing.T) {
	t.Cleanup(func() { linkFile = os.Link })
	linkFile = func(string, string) error { return errors.New("cross-device link") }
	dir := t.TempDir()
	src := filepath.Join(dir, "dl", "Film.2020.2160p.mkv")
	dst := filepath.Join(dir, "movies", "Film (2020)", "Film (2020).mkv")
	for p, content := range map[string]string{src: "new", dst: "old"} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	if err := link(src, dst); err != nil {
		t.Fatal(err)
	}
	s, _ := os.Stat(src)
	d, _ := os.Stat(dst)
	if b, err := os.ReadFile(dst); string(b) != "new" || os.SameFile(s, d) {
		t.Errorf("destination has %q, %v, and is a link: %v", b, err, os.SameFile(s, d))
	}
	if d.Mode().Perm()&0o044 == 0 {
		t.Errorf("the copy is not readable by others: %v", d.Mode())
	}
	if l := leftovers(t, filepath.Dir(dst)); len(l) > 0 {
		t.Errorf("left behind %v", l)
	}
}

// An import that fails on a subtitle leaves the subtitles of the video it
// was to replace, which stays when named otherwise.
func TestImportFailureKeepsSubtitles(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Startup: config.Startup{DownloadDir: filepath.Join(root, "dl"), MoviesDir: filepath.Join(root, "movies")}}
	folder := filepath.Join(cfg.MoviesDir, "Film (2020)")
	os.MkdirAll(folder, 0o755)
	old := filepath.Join(folder, "Film (2020).mp4")
	oldSub := filepath.Join(folder, "Film (2020).en.srt")
	os.WriteFile(old, []byte("old"), 0o644)
	os.WriteFile(oldSub, []byte("old"), 0o644)
	files := []File{
		{Path: "Film.2020.1080p/Film.2020.1080p.mkv", Size: 10},
		{Path: "Film.2020.1080p/Film.2020.1080p.sv.srt", Size: 1},
	}
	os.MkdirAll(filepath.Join(cfg.DownloadDir, "Film.2020.1080p"), 0o755)
	os.WriteFile(filepath.Join(cfg.DownloadDir, files[0].Path), []byte("new"), 0o644)
	// A directory where the subtitle should be: it cannot be linked or read.
	os.MkdirAll(filepath.Join(cfg.DownloadDir, files[1].Path), 0o755)

	m := store.Media{Kind: "movie", Title: "Film", Year: 2020, Folder: folder}
	if _, err := Import(cfg, m, []store.Item{{ID: 1}}, "Film.2020.1080p", files); err == nil {
		t.Fatal("no error")
	}
	for _, p := range []string{old, oldSub} {
		if b, err := os.ReadFile(p); string(b) != "old" {
			t.Errorf("%s has %q, %v", p, b, err)
		}
	}
}

func TestCheck(t *testing.T) {
	const mb = 1 << 20
	for want, files := range map[string][]File{
		"": {{Path: "Film.2020.1080p/Film.2020.1080p.mkv", Size: 4000 * mb}, {Path: "Film.2020.1080p/Sample/sample.mkv", Size: 30 * mb}, {Path: "Film.2020.1080p/film.nfo", Size: 1000}},
		// Old RARBG releases: a tiny marker program beside the real film.
		"dressed up":     {{Path: "Film.2020.1080p.mkv.exe", Size: 3 * mb}},
		"program (Codec": {{Path: "Film/Film.2020.1080p.mkv", Size: 4000 * mb}, {Path: "Film/Codec Setup.exe", Size: 8 * mb}},
		"no video file":  {{Path: "Film/film.rar", Size: 900 * mb}, {Path: "Film/film.r00", Size: 900 * mb}, {Path: "readme.txt", Size: 100}},
		"only a sample":  {{Path: "Film/Film-sample.mkv", Size: 30 * mb}},
	} {
		got := Check(files)
		if want == "" && got != "" || want != "" && !strings.Contains(got, want) {
			t.Errorf("Check(%v) = %q, want %q", files, got, want)
		}
	}
	rarbg := []File{{Path: "Film.2020.1080p.BluRay.x264-RARBG/Film.2020.1080p.BluRay.x264-RARBG.mp4", Size: 2000 * mb},
		{Path: "Film.2020.1080p.BluRay.x264-RARBG/RARBG_DO_NOT_MIRROR.exe", Size: 99}, {Path: "Film.2020.1080p.BluRay.x264-RARBG/RARBG.txt", Size: 30}}
	if got := Check(rarbg); got != "" {
		t.Errorf("an old RARBG release: %q", got)
	}
	// A "film" of a few megabytes that wants a codec.
	if got := Check([]File{{Path: "Film.2020.1080p/Film.2020.1080p.wmv", Size: 2 * mb}}); !strings.Contains(got, "no video") {
		t.Errorf("a tiny video: %q", got)
	}
}

func TestDestinationNumbering(t *testing.T) {
	cfg := &config.Config{Startup: config.Startup{TVDir: "/tv"}}
	m := store.Media{Kind: "show", Title: "Frieren", Year: 2023}
	it := store.Item{Season: 1, Episode: 29, TVDBSeason: 2, TVDBEpisode: 1, Title: "Journey"}
	for numbering, want := range map[string]string{
		"tmdb": "/tv/Frieren (2023)/Season 01/Frieren - S01E29 - Journey.mkv",
		"tvdb": "/tv/Frieren (2023)/Season 02/Frieren - S02E01 - Journey.mkv",
	} {
		cfg.EpisodeNumbering = numbering
		if got, _ := destination(cfg, m, it, ".mkv", ""); got != want {
			t.Errorf("%s: %s, want %s", numbering, got, want)
		}
	}
	// Numbered alike: the same either way.
	cfg.EpisodeNumbering = "tvdb"
	if got, _ := destination(cfg, m, store.Item{Season: 1, Episode: 3}, ".mkv", ""); got != "/tv/Frieren (2023)/Season 01/Frieren - S01E03.mkv" {
		t.Errorf("alike: %s", got)
	}
}

func TestNaming(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{Startup: config.Startup{TVDir: filepath.Join(dir, "tv"), MoviesDir: filepath.Join(dir, "movies")}}
	show := store.Media{Kind: "show", Title: "Dexter", Year: 2006}
	ep := store.Item{Season: 9, Episode: 1, Title: "Cold Snap"}

	// As before, unless told otherwise.
	got, root := destination(cfg, show, ep, ".mkv", "")
	if want := filepath.Join(cfg.TVDir, "Dexter (2006)", "Season 09", "Dexter - S09E01 - Cold Snap.mkv"); got != want || root != filepath.Join(cfg.TVDir, "Dexter (2006)") {
		t.Errorf("default: %s (%s)", got, root)
	}

	// A show found in its own folder stays there, and a new season follows
	// the style of the others: "Season 9" after "Season 1" to "Season 8".
	show.Folder = filepath.Join(cfg.TVDir, "Dexter")
	for i := 1; i <= 8; i++ {
		os.MkdirAll(filepath.Join(show.Folder, fmt.Sprintf("Season %d", i)), 0o755)
	}
	if got, _ := destination(cfg, show, ep, ".mkv", ""); got != filepath.Join(show.Folder, "Season 9", "Dexter - S09E01 - Cold Snap.mkv") {
		t.Errorf("existing show: %s", got)
	}
	// A season folder there already, however named, is used.
	os.MkdirAll(filepath.Join(show.Folder, "S09"), 0o755)
	if got, _ := destination(cfg, show, ep, ".mkv", ""); filepath.Base(filepath.Dir(got)) != "S09" {
		t.Errorf("existing season: %s", got)
	}

	// Patterns, and what empty values leave dropped.
	cfg.Naming = config.Naming{
		EpisodeFile: "{Title} - {Season}x{Episode:00} - {EpisodeTitle} [{Quality}]",
		MovieFile:   "{Title} ({Year}) [{Resolution}]",
	}
	show.Folder = ""
	if got, _ := destination(cfg, show, store.Item{Season: 1, Episode: 2}, ".mkv", "Dexter.S01E02.1080p.WEB-DL.x264-GRP"); filepath.Base(got) != "Dexter - 1x02 [WEB-DL 1080p].mkv" {
		t.Errorf("pattern: %s", filepath.Base(got))
	}
	movie := store.Media{Kind: "movie", Title: "Film: The Sequel?", Year: 2020}
	if got, _ := destination(cfg, movie, store.Item{}, ".mkv", ""); filepath.Base(got) != "Film The Sequel (2020).mkv" {
		t.Errorf("movie without quality: %s", filepath.Base(got))
	}
	// A movie found in its own folder stays there.
	movie.Folder = filepath.Join(cfg.MoviesDir, "film-2020")
	if got, root := destination(cfg, movie, store.Item{}, ".mkv", "Film.2020.2160p.WEB-DL-GRP"); filepath.Dir(got) != movie.Folder || root != movie.Folder {
		t.Errorf("existing movie folder: %s", got)
	}
	// No season folders.
	cfg.Naming = config.Naming{SeasonFolder: "."}
	if got, _ := destination(cfg, store.Media{Kind: "show", Title: "Show", Year: 2020}, store.Item{Season: 1, Episode: 1}, ".mkv", ""); filepath.Base(filepath.Dir(got)) != "Show (2020)" {
		t.Errorf("no season folder: %s", got)
	}
}

// A season pack grabbed for some of its episodes leaves out the others'
// videos and subtitles, and nothing else.
func TestSkip(t *testing.T) {
	show := store.Media{Kind: "show", Title: "Show", Year: 2020}
	files := []File{
		{Path: "Show.S01.1080p.WEB-GRP/Show.S01E01.1080p.WEB-GRP.mkv", Size: 10},
		{Path: "Show.S01.1080p.WEB-GRP/Show.S01E02.1080p.WEB-GRP.mkv", Size: 10},
		{Path: "Show.S01.1080p.WEB-GRP/Show.S01E03.1080p.WEB-GRP.mkv", Size: 10},
		{Path: "Show.S01.1080p.WEB-GRP/Show.S01E01.1080p.WEB-GRP.en.srt", Size: 1},
		{Path: "Show.S01.1080p.WEB-GRP/Subs/Show.S01E03/2_English.srt", Size: 1},
		{Path: "Show.S01.1080p.WEB-GRP/Sample/show.s01e01.sample.mkv", Size: 1},
		{Path: "Show.S01.1080p.WEB-GRP/info.nfo", Size: 1},
		{Path: "Show.S01.1080p.WEB-GRP/Featurette.mkv", Size: 10},
	}
	for _, c := range []struct {
		m     store.Media
		items []store.Item
		want  string
	}{
		// The second episode is in the library: its files are left out.
		{show, []store.Item{{Season: 1, Episode: 1}, {Season: 1, Episode: 3}}, "[false true false false false false false false]"},
		// Only the second: the first's subtitle goes too, and the third's.
		{show, []store.Item{{Season: 1, Episode: 2}}, "[true false true true true false false false]"},
		// All of it, none of it, or a movie: every file.
		{show, []store.Item{{Season: 1, Episode: 1}, {Season: 1, Episode: 2}, {Season: 1, Episode: 3}}, "[]"},
		{show, []store.Item{{Season: 2, Episode: 1}}, "[]"},
		{store.Media{Kind: "movie", Title: "Show", Year: 2020}, []store.Item{{}}, "[]"},
		// By the numbering releases use.
		{show, []store.Item{{Season: 1, Episode: 14, SceneSeason: 1, SceneEpisode: 1}, {Season: 1, Episode: 16, SceneSeason: 1, SceneEpisode: 3}},
			"[false true false false false false false false]"},
	} {
		if got := fmt.Sprint(Skip(c.m, c.items, "Show.S01.1080p.WEB-GRP", files)); got != c.want {
			t.Errorf("skip for %+v = %s, want %s", c.items, got, c.want)
		}
	}
}

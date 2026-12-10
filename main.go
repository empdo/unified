// unified finds, downloads and files movies and TV episodes in one program.
package main

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"unified/internal/config"
	"unified/internal/engine"
	"unified/internal/release"
	"unified/internal/store"
	"unified/internal/tmdb"
	"unified/internal/torznab"
	"unified/internal/xem"
)

const usage = `usage: unified <command>

  init                              write a starter config file
  serve [--addr host:port]          run continuously with a web UI (default 127.0.0.1:8080)

  add movie <title>                 add a movie to the library
  add show <title> [-s N] [-e N]    add a show; limit to a season or one episode
  list [media-id]                   show the library, or one show's episodes
  rm <media-id>                     remove from the library (files are kept)
  scan [--import] [--want-missing]  find movies and shows already in the library folders
  search <media-id> [season [ep]]   show how releases are ranked, without grabbing
  run [--seed]                      grab, download and import everything wanted
  downloads                         list downloads
  fail <download-id>                blocklist a download and look for another release

  parse <release name>              show how a release name is parsed
  get <magnet or .torrent url>      download a single torrent, nothing else

config: ` + "%s\n"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, config.DefaultPath())
		os.Exit(2)
	}
	if err := dispatch(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func dispatch(cmd string, args []string) error {
	// Commands that need no config.
	switch cmd {
	case "init":
		path := config.DefaultPath()
		if err := config.WriteTemplate(path); err != nil {
			return err
		}
		fmt.Println("wrote", path, "- add your TMDB key and an indexer, then try `unified add movie <title>`")
		return nil
	case "parse":
		if len(args) == 0 {
			return fmt.Errorf("usage: unified parse <release name>")
		}
		fmt.Printf("%+v\n", release.Parse(strings.Join(args, " ")))
		return nil
	case "help", "-h", "--help":
		fmt.Printf(usage, config.DefaultPath())
		return nil
	}

	cfg, err := config.Load(config.DefaultPath())
	if err != nil {
		return err
	}
	setupLogging(cfg)
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "serve":
		return cmdServe(ctx, st, args)
	case "add":
		return cmdAdd(cfg, st, args)
	case "list":
		return cmdList(st, args)
	case "rm":
		id, err := idArg(args)
		if err != nil {
			return err
		}
		return st.RemoveMedia(id)
	case "search":
		return cmdSearch(ctx, cfg, st, args)
	case "scan":
		return cmdScan(cfg, st, args)
	case "run":
		return cmdRun(ctx, cfg, st, len(args) > 0 && args[0] == "--seed")
	case "downloads":
		dls, err := st.Downloads(false)
		for _, d := range dls {
			fmt.Printf("[%d] %-11s %s\n", d.ID, d.State, d.Name)
		}
		return err
	case "fail":
		id, err := idArg(args)
		if err != nil {
			return err
		}
		return st.FailDownload(id, "marked as failed", time.Time{})
	case "get":
		if len(args) != 1 {
			return fmt.Errorf("usage: unified get <magnet or .torrent url>")
		}
		return cmdGet(ctx, cfg, args[0])
	}
	return fmt.Errorf("unknown command %q, try `unified help`", cmd)
}

func idArg(args []string) (int64, error) {
	if len(args) == 0 {
		return 0, fmt.Errorf("missing id")
	}
	return strconv.ParseInt(args[0], 10, 64)
}

func cmdAdd(cfg *config.Config, st *store.Store, args []string) error {
	if len(args) < 2 || (args[0] != "movie" && args[0] != "show") {
		return fmt.Errorf("usage: unified add movie|show <title> [-s season] [-e episode]")
	}
	kind := args[0]
	season, episode := 0, 0
	var words []string
	for i := 1; i < len(args); i++ {
		if (args[i] == "-s" || args[i] == "-e") && i+1 < len(args) {
			n, err := strconv.Atoi(args[i+1])
			if err != nil {
				return fmt.Errorf("%s needs a number", args[i])
			}
			if args[i] == "-s" {
				season = n
			} else {
				episode = n
			}
			i++
			continue
		}
		words = append(words, args[i])
	}
	if episode != 0 && season == 0 {
		return fmt.Errorf("-e needs -s")
	}

	results, err := tmdb.New(cfg.TMDBKey).Search(kind, strings.Join(words, " "))
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return fmt.Errorf("nothing found on TMDB")
	}
	pick := results[0]
	if len(results) > 1 {
		results = results[:min(len(results), 8)]
		for i, r := range results {
			fmt.Printf("  %d. %s (%d)\n", i+1, r.Title, r.Year)
		}
		fmt.Print("which one? [1] ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if line = strings.TrimSpace(line); line != "" {
			n, err := strconv.Atoi(line)
			if err != nil || n < 1 || n > len(results) {
				return fmt.Errorf("not one of the choices")
			}
			pick = results[n-1]
		}
	}

	want := func(s, e int) bool {
		return (season == 0 || s == season) && (episode == 0 || e == episode)
	}
	id, total, wanted, err := addToLibrary(cfg, st, kind, pick, "", want)
	if err != nil {
		return err
	}
	if kind == "movie" {
		fmt.Printf("added [%d] %s (%d)\n", id, pick.Title, pick.Year)
	} else {
		fmt.Printf("added [%d] %s (%d): %d episodes, %d wanted\n", id, pick.Title, pick.Year, total, wanted)
	}
	return nil
}

// addToLibrary stores a TMDB result and, for a show, its episodes. want
// decides which items are wanted; a movie is asked about season 0, episode 0.
// addToLibrary adds a movie or show, or refreshes one in the library, with
// what of it is wanted. A profile other than "" is given it before anything
// is wanted, so nothing is grabbed under another.
func addToLibrary(cfg *config.Config, st *store.Store, kind string, pick tmdb.Result, profile string, want func(season, episode int) bool) (id int64, total, wanted int, err error) {
	id, err = st.AddMedia(store.Media{
		Kind: kind, TMDBID: pick.ID, Title: pick.Title, Year: pick.Year,
		Poster: pick.Poster, Overview: pick.Overview, Profile: profile,
	})
	if err != nil {
		return 0, 0, 0, err
	}
	if profile != "" {
		if err := st.SetProfile(id, profile); err != nil {
			return id, 0, 0, err
		}
	}
	if kind == "movie" {
		w := want(0, 0)
		if w {
			wanted = 1
		}
		return id, 1, wanted, st.UpsertItem(id, 0, 0, pick.Title, "", w)
	}
	episodes, err := tmdb.New(cfg.TMDBKey).Episodes(pick.ID)
	if err != nil {
		return id, 0, 0, err
	}
	for _, e := range episodes {
		w := want(e.Season, e.Number)
		if w {
			wanted++
		}
		if err := st.UpsertItem(id, e.Season, e.Number, e.Title, e.AirDate, w); err != nil {
			return id, 0, 0, err
		}
	}
	if m, err := st.Media(id); err == nil {
		// Without it the show is searched by TMDB's numbering, which is
		// right for most shows, so a failed lookup is not fatal.
		if err := refreshScene(cfg, st, m); err != nil {
			slog.Warn(fmt.Sprintf("could not look up scene numbering for %s: %v", m.Title, err))
		}
	}
	return id, len(episodes), wanted, nil
}

// refreshScene looks up on TheXEM how releases name a show and number its
// episodes, and stores it. Most shows have no entry there and keep TMDB's
// numbering.
func refreshScene(cfg *config.Config, st *store.Store, m store.Media) error {
	tvdb, err := tmdb.New(cfg.TMDBKey).TVDBID(m.TMDBID)
	if err != nil || tvdb == 0 {
		return err
	}
	x := xem.New()
	maps, err := x.Map(tvdb)
	if err != nil {
		return err
	}
	names, err := x.Names(tvdb)
	if err != nil {
		return err
	}
	items, err := st.Items(m.ID)
	if err != nil {
		return err
	}
	scene, tvdbNumbers := sceneNumbers(items, maps)
	return st.SetScene(m.ID, names, scene, tvdbNumbers)
}

// sceneNumbers matches a show's TMDB episodes to TheXEM's mapping, and
// returns for those numbered otherwise the numbering releases use (scene)
// and TheTVDB's, keyed by TMDB season and episode. The mapping's episodes
// are matched by TVDB numbering when TMDB has the same, else by their order
// in the whole show (absolute numbering), as TMDB often keeps anime in one
// long season that TVDB splits.
func sceneNumbers(items []store.Item, maps []xem.Mapping) (scene, tvdb map[[2]int][2]int) {
	tmdbHas := map[[2]int]bool{}
	for _, it := range items {
		tmdbHas[[2]int{it.Season, it.Episode}] = true
	}
	byTVDB := map[[2]int]xem.Mapping{}
	byAbsolute := map[int]xem.Mapping{}
	sameNumbering := true
	for _, mp := range maps {
		k := [2]int{mp.TVDB.Season, mp.TVDB.Episode}
		if k[0] == 0 {
			continue // specials
		}
		byTVDB[k] = mp
		if mp.TVDB.Absolute > 0 {
			byAbsolute[mp.TVDB.Absolute] = mp
		}
		sameNumbering = sameNumbering && tmdbHas[k]
	}

	scene, tvdb = map[[2]int][2]int{}, map[[2]int][2]int{}
	absolute := 0
	for _, it := range items { // ordered by season and episode
		if it.Season == 0 {
			continue
		}
		absolute++
		k := [2]int{it.Season, it.Episode}
		mp, ok := byTVDB[k]
		if !sameNumbering {
			mp, ok = byAbsolute[absolute]
		}
		if !ok {
			continue
		}
		if s := mp.Scene; s.Episode > 0 && (s.Season != it.Season || s.Episode != it.Episode) {
			scene[k] = [2]int{s.Season, s.Episode}
		}
		if t := mp.TVDB; t.Episode > 0 && (t.Season != it.Season || t.Episode != it.Episode) {
			tvdb[k] = [2]int{t.Season, t.Episode}
		}
	}
	return scene, tvdb
}

func cmdList(st *store.Store, args []string) error {
	if len(args) > 0 {
		id, err := idArg(args)
		if err != nil {
			return err
		}
		items, err := st.Items(id)
		for _, it := range items {
			scene := ""
			if s, e := it.Scene(); s != it.Season || e != it.Episode {
				scene = fmt.Sprintf(" (scene S%02dE%02d)", s, e)
			}
			fmt.Printf("S%02dE%02d  %-11s %-10s %s%s\n", it.Season, it.Episode, it.State, it.AirDate, it.Title, scene)
		}
		return err
	}
	media, err := st.AllMedia()
	if err != nil {
		return err
	}
	for _, m := range media {
		s, err := summary(st, m)
		if err != nil {
			return err
		}
		fmt.Printf("[%d] %-5s %s (%d): %s\n", m.ID, m.Kind, m.Title, m.Year, s)
	}
	return nil
}

// summary describes the state of a movie ("wanted") or a show
// ("3 wanted, 7 imported").
func summary(st *store.Store, m store.Media) (string, error) {
	items, err := st.Items(m.ID)
	if err != nil {
		return "", err
	}
	counts := map[string]int{}
	for _, it := range items {
		counts[it.State]++
	}
	var parts []string
	for _, state := range []string{store.Wanted, store.Downloading, store.Imported, store.Ignored} {
		if n := counts[state]; n > 0 && m.IsShow() {
			parts = append(parts, fmt.Sprintf("%d %s", n, state))
		} else if n > 0 {
			parts = append(parts, state)
		}
	}
	return strings.Join(parts, ", "), nil
}

// wantFor describes what to search for: a movie, one episode, or with
// episode 0 a whole season. Season and episode are TMDB's numbers. Searches
// use the scene numbering, so for a season that is the scene season the
// TMDB season starts in.
func wantFor(st *store.Store, m store.Media, season, episode int) (release.Want, error) {
	if !m.IsShow() {
		return sceneWant(m, nil, 0, 0), nil
	}
	items, err := st.Items(m.ID)
	if err != nil {
		return release.Want{}, err
	}
	// The season and episode are as the web UI shows them, in TheTVDB's
	// numbering.
	sceneSeason, sceneEpisode := season, episode
	for _, it := range items {
		if s, e := it.TVDB(); s == season && (episode == 0 || e == episode) {
			sceneSeason, sceneEpisode = it.Scene()
			break
		}
	}
	if episode == 0 {
		sceneEpisode = 0
	}
	return sceneWant(m, items, sceneSeason, sceneEpisode), nil
}

// sceneWant is wantFor in scene numbering, given all of the show's items.
func sceneWant(m store.Media, items []store.Item, season, episode int) release.Want {
	w := release.Want{
		Title: m.Title, Aliases: m.Aliases, Year: m.Year, Show: m.IsShow(),
		Season: season, Episode: episode, Count: 1,
	}
	if m.IsShow() && episode == 0 {
		w.Count = 0
		for _, it := range items {
			if s, _ := it.Scene(); s == season {
				w.Count++
			}
		}
	}
	return w
}

// searchAll queries every configured indexer, reporting failures through
// logf without giving up on the others.
// searchAll searches every indexer for w, and reports whether any of them
// answered. Indexers that health says are down are skipped, and those that
// fail are recorded there.
func searchAll(ctx context.Context, cfg *config.Config, w release.Want, warnf func(string, ...any), health *indexerHealth) (all []torznab.Release, answered bool) {
	category := torznab.Movies
	if w.Show {
		category = torznab.TV
	}
	for _, q := range w.Queries() {
		for _, ix := range cfg.Indexers {
			if _, down := health.down(ix.Name); down {
				continue
			}
			rels, err := torznab.Search(ctx, ix, q, category)
			if err != nil {
				until := health.fail(ix.Name, err)
				if health != nil {
					warnf("  indexer error: %v (not asking it again until %s)", err, until.Format("15:04"))
				} else {
					warnf("  indexer error: %v", err)
				}
				continue
			}
			answered = true
			all = append(all, rels...)
		}
	}
	return all, answered
}

func cmdSearch(ctx context.Context, cfg *config.Config, st *store.Store, args []string) error {
	id, err := idArg(args)
	if err != nil {
		return err
	}
	if len(cfg.Indexers) == 0 {
		return fmt.Errorf("no indexers configured")
	}
	m, err := st.Media(id)
	if err != nil {
		return fmt.Errorf("no media with id %d", id)
	}
	season, episode := 0, 0
	if m.IsShow() {
		if len(args) < 2 {
			return fmt.Errorf("usage: unified search <media-id> <season> [episode]")
		}
		season, _ = strconv.Atoi(args[1])
		if len(args) > 2 {
			episode, _ = strconv.Atoi(args[2])
		}
	}
	w, err := wantFor(st, m, season, episode)
	if err != nil {
		return err
	}
	fmt.Printf("searching for %q\n", w.Query())
	stderr := func(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }
	rels, _ := searchAll(ctx, cfg, w, stderr, nil)
	cands := release.Rank(cfg.QualityFor(m.Profile), w, rels, st.Blocked)
	for _, c := range cands {
		verdict := "ok"
		if c.Reject != "" {
			verdict = "no: " + c.Reject
		}
		fmt.Printf("%9s %4d seeds  %-70s %s\n", engine.Size(c.Size), c.Seeders, clip(c.Title, 70), verdict)
	}
	if len(cands) == 0 {
		fmt.Println("no results")
	}
	return nil
}

func cmdGet(ctx context.Context, cfg *config.Config, link string) error {
	eng, err := engine.New(cfg.DownloadDir, filepath.Join(cfg.DataDir, "torrents"), cfg.ListenPort, cfg.VPNInterface)
	if err != nil {
		return err
	}
	defer eng.Close()
	source, err := eng.Resolve(ctx, link)
	if err != nil {
		return err
	}
	t, err := eng.Add(source)
	if err != nil {
		return err
	}
	started := false
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		if engine.HasInfo(t) && !started {
			fmt.Println("downloading", t.Name())
			t.DownloadAll()
			started = true
		}
		fmt.Println(" ", engine.Status(t))
		if started && t.Complete().Bool() {
			fmt.Println("done:", filepath.Join(cfg.DownloadDir, t.Name()))
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

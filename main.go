// unified finds, downloads and files movies and TV episodes in one program.
package main

import (
	"bufio"
	"context"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"unified/internal/config"
	"unified/internal/engine"
	"unified/internal/library"
	"unified/internal/release"
	"unified/internal/runner"
	"unified/internal/server"
	"unified/internal/store"
	"unified/internal/tmdb"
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
	id, total, wanted, err := library.Add(cfg, st, kind, pick, "", want)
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
	w, err := library.WantFor(st, m, season, episode)
	if err != nil {
		return err
	}
	fmt.Printf("searching for %q\n", w.Query())
	stderr := func(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }
	rels, _ := library.Search(ctx, cfg, w, stderr, nil)
	cands := release.Rank(cfg.QualityFor(m.Profile), w, rels, st.Blocked)
	for _, c := range cands {
		verdict := "ok"
		if c.Reject != "" {
			verdict = "no: " + c.Reject
		}
		fmt.Printf("%9s %4d seeds  %-70s %s\n", engine.Size(c.Size), c.Seeders, library.Clip(c.Title, 70), verdict)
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
func cmdRun(ctx context.Context, cfg *config.Config, st *store.Store, seed bool) error {
	r, err := runner.New(ctx, func() *config.Config { return cfg }, st)
	if err != nil {
		return err
	}
	defer r.Close()
	r.PrintProgress = true
	if seed {
		r.Logf("running until Ctrl-C; finished downloads keep seeding")
	}
	return r.Run(seed)
}

// The React app in ui/, built with `pnpm build`. Everything is served under
// relative paths, so it also works behind a path prefix, as Home Assistant
// ingress uses.
//
//go:embed all:ui/dist
var uiFiles embed.FS

func cmdServe(ctx context.Context, st *store.Store, args []string) error {
	addr := "127.0.0.1:8080"
	switch {
	case len(args) == 2 && args[0] == "--addr":
		addr = args[1]
	case len(args) != 0:
		return fmt.Errorf("usage: unified serve [--addr host:port]")
	}
	ui, err := fs.Sub(uiFiles, "ui/dist")
	if err != nil {
		return err
	}
	return server.Serve(ctx, st, addr, ui)
}

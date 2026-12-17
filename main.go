// unified finds, downloads and files movies and TV episodes in one program.
package main

import (
	"bufio"
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing/fstest"
	"time"

	"unified/internal/config"
	"unified/internal/engine"
	"unified/internal/library"
	"unified/internal/lock"
	"unified/internal/password"
	"unified/internal/release"
	"unified/internal/runner"
	"unified/internal/server"
	"unified/internal/store"
	"unified/internal/tmdb"
)

const usage = `usage: unified <command>

  init                              write a starter config file (never replaces one)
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
  password [--none]                 set the web UI's password, or let it go without one;
                                    also turns OIDC off at once, unless Jellyfin accounts sign in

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
		fmt.Println("wrote", path, "- check its folders, then run `unified serve` and open the web UI to add your TMDB key and an indexer under Settings")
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

	// The config file first, for the data folder; then the settings in
	// the database, and the environment's overrides.
	file, err := config.ReadFile(config.DefaultPath())
	if err != nil {
		return err
	}
	setupLogging(file.Startup)
	// The torrent client shares the download folder, its piece records and
	// the port, so only one process may run it. The other commands only use
	// the database, which is fine beside a running server. The lock comes
	// before the database is opened, so that a second one, perhaps a newer
	// version, doesn't upgrade the database under the running one first.
	if cmd == "serve" || cmd == "run" || cmd == "get" {
		release, err := lock.Take(file.DataDir)
		if err != nil {
			return err
		}
		defer release()
	}
	var storeOpts []store.Option
	if file.BackupKeep == 0 {
		storeOpts = append(storeOpts, store.WithoutBackups())
	}
	st, err := store.Open(file.DataDir, storeOpts...)
	if err != nil {
		return err
	}
	defer st.Close()
	conf, err := config.Open(file, st)
	if err != nil {
		return err
	}
	cfg := conf.Get()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "serve":
		return cmdServe(ctx, conf, st, args)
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
	case "password":
		return cmdPassword(conf, st, args)
	case "scan":
		return cmdScan(cfg, st, args)
	case "run":
		return cmdRun(ctx, conf, st, len(args) > 0 && args[0] == "--seed")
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
		line, _ := stdin.ReadString('\n')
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
		fmt.Println(" ", engine.Status(t, nil))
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
func cmdRun(ctx context.Context, conf *config.Live, st *store.Store, seed bool) error {
	r, err := runner.New(ctx, conf.Get, st)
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

func cmdServe(ctx context.Context, conf *config.Live, st *store.Store, args []string) error {
	addr := "127.0.0.1:8080"
	switch {
	case len(args) == 2 && args[0] == "--addr":
		addr = args[1]
	case len(args) != 0:
		return fmt.Errorf("usage: unified serve [--addr host:port]")
	}
	ui, err := webUI()
	if err != nil {
		return err
	}
	return server.Serve(ctx, conf, st, addr, ui)
}

// webUI is the web UI's files in the binary. A binary built before the UI
// (`pnpm -C ui build`), as from a fresh clone, has only ui/dist/.keep, and
// gets a page that says so in its place, so the API and the download loop
// still run.
func webUI() (fs.FS, error) {
	ui, err := fs.Sub(uiFiles, "ui/dist")
	if err != nil {
		return nil, err
	}
	if _, err := fs.Stat(ui, "index.html"); err == nil {
		return ui, nil
	}
	slog.Warn("this binary was built without the web UI: run `pnpm -C ui install && pnpm -C ui build`, then build it again")
	return fstest.MapFS{"index.html": {Data: []byte(noUIPage)}}, nil
}

const noUIPage = `<!DOCTYPE html>
<html lang="en">
<meta charset="utf-8">
<title>unified</title>
<p>This copy of unified was built without its web UI. Build the UI with
<code>pnpm -C ui install &amp;&amp; pnpm -C ui build</code>, then build unified again.
The API and the downloads run as usual.</p>
</html>
`

// cmdPassword sets the web UI's password from the terminal, as when it is
// forgotten, or with --none lets it go without one. A running unified takes
// it at once, and the browsers signed in with the old one are signed out.
// A new password keeps signing in with Jellyfin accounts, beside which it is
// the way in when Jellyfin is down; --none also stops that, so that whoever
// is locked out gets in. Without Jellyfin accounts, OIDC would sign in in
// place of either, so it is turned off in the settings, which a running
// unified takes within seconds.
func cmdPassword(conf *config.Live, st *store.Store, args []string) error {
	old, err := st.WebLogin()
	if err != nil {
		return err
	}
	var login store.WebLogin
	switch {
	case len(args) == 1 && args[0] == "--none":
		login = store.WebLogin{Mode: store.LoginNone}
	case len(args) == 0:
		pw, err := readPassword("New password: ")
		if err != nil {
			return err
		}
		again, err := readPassword("Again: ")
		if err != nil {
			return err
		}
		switch {
		case len([]rune(pw)) < password.MinLength:
			return fmt.Errorf("the password needs at least %d characters", password.MinLength)
		case pw != again:
			return fmt.Errorf("the two passwords are not the same")
		}
		hash, err := password.Hash(pw)
		if err != nil {
			return err
		}
		login = store.WebLogin{Mode: store.LoginPassword, Hash: hash}
		if old.Mode == store.LoginJellyfin {
			login.Mode = store.LoginJellyfin
		}
	default:
		return fmt.Errorf("usage: unified password [--none]")
	}
	if err := st.SetWebLogin(login); err != nil {
		return err
	}
	oidcOff := conf.Get().OIDC.Enabled() && login.Mode != store.LoginJellyfin
	if oidcOff {
		if err := conf.Update(func(s *config.Settings) error { s.OIDC = config.OIDC{}; return nil }); err != nil {
			return fmt.Errorf("turning OIDC off: %w", err)
		}
	}
	switch {
	case login.Mode == store.LoginNone && old.Mode == store.LoginJellyfin:
		fmt.Println("the web UI now goes without a password, and no longer signs in with Jellyfin accounts")
	case login.Mode == store.LoginNone:
		fmt.Println("the web UI now goes without a password")
	default:
		fmt.Println("the web UI's password is set")
	}
	if oidcOff {
		fmt.Println("OIDC sign-in is turned off; set it up again under Settings → Login")
	}
	if from := conf.Get().PasswordFrom(); from != "" {
		fmt.Printf("note: %s sets a password, which replaces this the next time unified starts; take it out of there\n", from)
	}
	return nil
}

// stdin is read through one buffer, so lines asked for one after another,
// as a password twice, each get their own, also when piped in.
var stdin = bufio.NewReader(os.Stdin)

// readPassword asks for a line on the terminal without showing what is
// typed, where stty can turn that off.
func readPassword(prompt string) (string, error) {
	fmt.Print(prompt)
	if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		off := exec.Command("stty", "-echo")
		off.Stdin = os.Stdin
		if off.Run() == nil {
			defer func() {
				on := exec.Command("stty", "echo")
				on.Stdin = os.Stdin
				on.Run()
				fmt.Println()
			}()
		}
	}
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

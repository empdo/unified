// Command seed fills the scratch database of the UI's end-to-end tests
// (ui/e2e) with a movie and a show, without TMDB, sets how the web UI is
// signed in to, and saves the settings the tests need, which the database
// keeps rather than the config file. It writes to the store package
// directly, so production code needs no test hook.
//
// It is for the scratch config only: it refuses a data_dir that is not under
// the temp directory, so it can never touch someone's real library.
//
//	UNIFIED_CONFIG=scratch/config.toml go run ./testdata/e2e/seed -password 'e2e password' -jellyfin \
//		-jellyfin-url http://127.0.0.1:8096 -jellyfin-api-key key
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"unified/internal/config"
	"unified/internal/password"
	"unified/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run() error {
	pw := flag.String("password", "", "the web UI's password")
	jf := flag.Bool("jellyfin", false, "sign in with Jellyfin accounts, beside the password")
	jfURL := flag.String("jellyfin-url", "", "the Jellyfin server's address")
	jfKey := flag.String("jellyfin-api-key", "", "its API key")
	flag.Parse()

	file, err := config.ReadFile(config.DefaultPath())
	if err != nil {
		return err
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return err
	}
	data, err := filepath.EvalSymlinks(file.DataDir)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(data, tmp+string(filepath.Separator)) {
		return fmt.Errorf("data_dir %s is not under %s: this is for scratch configs only", data, tmp)
	}

	st, err := store.Open(file.DataDir, store.WithoutBackups())
	if err != nil {
		return err
	}
	defer st.Close()
	conf, err := config.Open(file, st)
	if err != nil {
		return err
	}
	err = conf.Update(func(s *config.Settings) error {
		// Free space on the machine running the tests must not decide what
		// the pages say.
		s.MinFreeGB = 0
		s.JellyfinURL, s.JellyfinAPIKey = *jfURL, *jfKey
		return nil
	})
	if err != nil {
		return err
	}
	cfg := conf.Get()

	if err := seedMovie(st, cfg); err != nil {
		return err
	}
	if err := seedShow(st, cfg); err != nil {
		return err
	}
	if *pw != "" {
		hash, err := password.Hash(*pw)
		if err != nil {
			return err
		}
		mode := store.LoginPassword
		if *jf {
			mode = store.LoginJellyfin
		}
		return st.SetWebLogin(store.WebLogin{Mode: mode, Hash: hash})
	}
	return nil
}

// A movie in the library, with a file.
func seedMovie(st *store.Store, cfg *config.Config) error {
	id, err := st.AddMedia(store.Media{Kind: "movie", TMDBID: 1001, Title: "The Lighthouse Keeper", Year: 2019, Overview: "A keeper and his apprentice wait out a storm."})
	if err != nil {
		return err
	}
	folder := "The Lighthouse Keeper (2019)"
	if err := st.SetFolder(id, folder); err != nil {
		return err
	}
	if err := st.UpsertItem(id, 0, 0, "The Lighthouse Keeper", "2019-05-17", true); err != nil {
		return err
	}
	items, err := st.Items(id)
	if err != nil {
		return err
	}
	return importFile(st, items[0].ID, filepath.Join(cfg.MoviesDir, folder, "The Lighthouse Keeper (2019).mkv"))
}

// A show with three seasons in different states: season 1 in the library,
// season 2 partly there and partly wanted, season 3 not wanted yet and still to air,
// which is how a season nobody asked for sits.
func seedShow(st *store.Store, cfg *config.Config) error {
	id, err := st.AddMedia(store.Media{Kind: "show", TMDBID: 2001, Title: "Harbour Lights", Year: 2021, Overview: "Life in a small harbour town, one tide at a time."})
	if err != nil {
		return err
	}
	folder := "Harbour Lights (2021)"
	if err := st.SetFolder(id, folder); err != nil {
		return err
	}
	type ep struct {
		season, episode int
		title, air      string
		state           string // "imported", "wanted" or "ignored"
	}
	eps := []ep{
		{1, 1, "Low Tide", "2021-03-01", "imported"},
		{1, 2, "The Net", "2021-03-08", "imported"},
		{1, 3, "Fog Signal", "2021-03-15", "imported"},
		{2, 1, "Return of the Fleet", "2022-03-01", "imported"},
		{2, 2, "Salt", "2022-03-08", "wanted"},
		{2, 3, "The Long Pier", "2022-03-15", "wanted"},
		{3, 1, "New Moorings", soon(3), "ignored"},
		{3, 2, "Storm Warning", soon(10), "ignored"},
	}
	for _, e := range eps {
		if err := st.UpsertItem(id, e.season, e.episode, e.title, e.air, e.state != "ignored"); err != nil {
			return err
		}
	}
	items, err := st.Items(id)
	if err != nil {
		return err
	}
	for _, it := range items {
		for _, e := range eps {
			if e.season == it.Season && e.episode == it.Episode && e.state == "imported" {
				name := fmt.Sprintf("Harbour Lights - S%02dE%02d - %s.mkv", e.season, e.episode, e.title)
				path := filepath.Join(cfg.TVDir, folder, fmt.Sprintf("Season %02d", e.season), name)
				if err := importFile(st, it.ID, path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// soon is the date a number of days from now, as TMDB writes air dates, so
// that the calendar has episodes whenever the tests run.
func soon(days int) string { return time.Now().AddDate(0, 0, days).Format("2006-01-02") }

// importFile writes a tiny stand-in for a video and records it as the item's file.
func importFile(st *store.Store, itemID int64, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte("not a real video"), 0o644); err != nil {
		return err
	}
	return st.SetImported(itemID, path)
}

package main

import (
	"context"
	"fmt"

	"unified/internal/config"
	"unified/internal/library"
	"unified/internal/store"
)

// cmdScan lists what the library folders hold that the library lacks, and
// with --import takes the best match of each into the library.
func cmdScan(cfg *config.Config, st *store.Store, args []string) error {
	doImport, wantMissing := false, false
	for _, a := range args {
		switch a {
		case "--import":
			doImport = true
		case "--want-missing":
			wantMissing = true
		default:
			return fmt.Errorf("usage: unified scan [--import] [--want-missing]")
		}
	}
	entries, err := library.Scan(context.Background(), cfg, st)
	if err != nil {
		return err
	}
	var choices []library.ScanChoice
	for _, e := range entries {
		if e.Known == e.Files {
			continue
		}
		what := fmt.Sprintf("%d files", e.Files)
		if e.Kind == "show" {
			what = fmt.Sprintf("%d episodes", e.Episodes)
			if len(e.Unknown) > 0 {
				what += fmt.Sprintf(", %d files not recognized", len(e.Unknown))
			}
		}
		switch {
		case e.Error != "":
			fmt.Printf("%-5s %s: %s\n", e.Kind, e.Name, e.Error)
		case len(e.Matches) == 0:
			fmt.Printf("%-5s %s: no match on TMDB\n", e.Kind, e.Name)
		default:
			best := e.Matches[0]
			fmt.Printf("%-5s %s -> %s (%d), %s\n", e.Kind, e.Name, best.Title, best.Year, what)
			choices = append(choices, library.ScanChoice{Kind: e.Kind, Path: e.Path, TMDBID: best.TMDBID})
		}
	}
	if len(choices) == 0 {
		fmt.Println("nothing new in the library folders")
		return nil
	}
	if !doImport {
		fmt.Println("\nrun `unified scan --import` to add these, or check the matches in the web UI first")
		return nil
	}
	for _, r := range library.ImportScanned(cfg, st, choices, wantMissing) {
		if r.Error != "" {
			fmt.Printf("%s: %s\n", r.Path, r.Error)
		} else {
			fmt.Printf("added [%d] %s: %d files\n", r.MediaID, r.Title, r.Imported)
		}
	}
	return nil
}

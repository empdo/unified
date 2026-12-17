// Package art fills in the posters and overviews of media that were added
// before they were stored.
package art

import (
	"context"

	"unified/internal/config"
	"unified/internal/store"
	"unified/internal/tmdb"
)

// Fill looks up the poster and overview of every title in the library that
// has no poster. It does nothing without a TMDB key, and stops when ctx ends.
func Fill(ctx context.Context, cfg func() *config.Config, st *store.Store, warnf func(format string, args ...any)) {
	media, err := st.AllMedia()
	if err != nil {
		return
	}
	for _, m := range media {
		key := cfg().TMDBKey
		if m.Poster != "" || key == "" || ctx.Err() != nil {
			continue
		}
		d, err := tmdb.New(key).Details(m.Kind, m.TMDBID)
		if err != nil {
			warnf("could not fetch poster for %s: %v", m.Title, err)
			continue
		}
		if err := st.SetArt(m.ID, d.Poster, d.Overview); err != nil {
			warnf("could not save the poster of %s: %v", m.Title, err)
		}
	}
}

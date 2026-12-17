package server

import (
	"net/http"

	"unified/internal/tmdb"
)

// Finding movies and shows to add.

func (s *server) find(w http.ResponseWriter, r *http.Request) {
	kind := r.FormValue("kind")
	if kind != "show" {
		kind = "movie"
	}
	results, err := tmdb.New(s.conf.Get().TMDBKey).Search(kind, r.FormValue("q"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, s.resultViews(kind, results[:min(len(results), 20)]))
}

type resultView struct {
	TMDBID    int    `json:"tmdbId"`
	Title     string `json:"title"`
	Year      int    `json:"year"`
	Poster    string `json:"poster"`
	Overview  string `json:"overview"`
	LibraryID int64  `json:"libraryId,omitempty"`
}

// resultViews shows TMDB results, with the library's id for those in it.
func (s *server) resultViews(kind string, results []tmdb.Result) []resultView {
	out := []resultView{}
	for _, res := range results {
		out = append(out, resultView{
			res.ID, res.Title, res.Year, tmdb.ImageURL(res.Poster, "w342"), res.Overview, s.st.MediaByTMDB(kind, res.ID),
		})
	}
	return out
}

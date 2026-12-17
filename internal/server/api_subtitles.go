package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"unified/internal/library"
	"unified/internal/store"
	"unified/internal/subfinder"
	"unified/internal/subtitles"
)

// subtitleView is where a movie's or episode's subtitles stand.
type subtitleView struct {
	Tracks []subtitles.Track `json:"tracks"`
	// Wanted languages it has no subtitle in.
	Missing []string `json:"missing"`
}

func (s *server) subtitleView(it store.Item) *subtitleView {
	// In the library, also while wanted in better quality.
	if it.Path == "" {
		return nil
	}
	v := &subtitleView{Tracks: s.subs.Have(it), Missing: s.subs.Missing(it)}
	if v.Tracks == nil {
		v.Tracks = []subtitles.Track{}
	}
	if v.Missing == nil {
		v.Missing = []string{}
	}
	return v
}

// subtitleItem is the movie or episode a request is about, in the library.
func (s *server) subtitleItem(w http.ResponseWriter, r *http.Request) (store.Media, store.Item, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return store.Media{}, store.Item{}, false
	}
	it, err := s.st.Item(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("no such movie or episode"))
		return store.Media{}, store.Item{}, false
	}
	if it.Path == "" {
		writeError(w, http.StatusConflict, errors.New("it is not in the library yet"))
		return store.Media{}, store.Item{}, false
	}
	m, err := s.st.Media(it.MediaID)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("no such movie or show"))
		return store.Media{}, store.Item{}, false
	}
	return m, it, true
}

// itemSubtitlesView is the answer of GET /api/items/{id}/subtitles: a movie's or
// episode's subtitles, and what to find more with.
type itemSubtitlesView struct {
	Title   string `json:"title"`
	MediaID int64  `json:"mediaId"`
	File    string `json:"file"`
	// Where the library expects the video when it is not there; empty when
	// it is.
	FileGone string `json:"fileGone"`
	subtitleView
	// The wanted languages.
	Languages []string `json:"languages"`
	// The subtitle sites set up, in the order they are tried.
	Providers []string `json:"providers"`
}

func (s *server) itemSubtitles(w http.ResponseWriter, r *http.Request) {
	m, it, ok := s.subtitleItem(w, r)
	if !ok {
		return
	}
	providers := []string{}
	for _, p := range s.subs.Providers() {
		providers = append(providers, p.Name())
	}
	v := s.subtitleView(it)
	gone := goneFrom(it)
	if gone != "" && viewerOf(r).member() {
		gone = filepath.Base(gone)
	}
	writeJSON(w, itemSubtitlesView{
		Title: library.Describe(m, []store.Item{it}), MediaID: m.ID, File: filepath.Base(it.Path),
		FileGone: gone, subtitleView: *v,
		Languages: nonNil(s.subs.Languages()), Providers: providers,
	})
}

// subtitleSearch is the subtitles the sites have, and what went wrong asking
// them.
type subtitleSearch struct {
	Results []subtitles.Result `json:"results"`
	Errors  []string           `json:"errors"`
}

func (s *server) searchSubtitles(w http.ResponseWriter, r *http.Request) {
	m, it, ok := s.subtitleItem(w, r)
	if !ok {
		return
	}
	lang := strings.ToLower(r.FormValue("lang"))
	if lang == "" {
		writeError(w, http.StatusBadRequest, errors.New("which language?"))
		return
	}
	if len(s.subs.Providers()) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("set up a subtitle site in Settings first"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	results, errs := s.subs.Search(ctx, m, it, lang)
	if results == nil {
		results = []subtitles.Result{}
	}
	if viewerOf(r).member() {
		for i := range errs {
			errs[i] = redact(errs[i])
		}
	}
	writeJSON(w, subtitleSearch{Results: results, Errors: nonNil(errs)})
}

// savedSubtitle is the file a subtitle was saved as.
type savedSubtitle struct {
	File string `json:"file"`
}

// downloadSubtitle saves a subtitle picked from a search, replacing one of
// the same language and kind.
func (s *server) downloadSubtitle(w http.ResponseWriter, r *http.Request) {
	m, it, ok := s.subtitleItem(w, r)
	if !ok {
		return
	}
	var res subtitles.Result
	if !readJSON(w, r, &res) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	file, err := s.subs.Fetch(ctx, m, it, res)
	if err != nil {
		writeError(w, http.StatusBadGateway, redactError(r, err))
		return
	}
	writeJSON(w, savedSubtitle{File: file})
}

func (s *server) deleteSubtitle(w http.ResponseWriter, r *http.Request) {
	m, it, ok := s.subtitleItem(w, r)
	if !ok {
		return
	}
	name := r.PathValue("file")
	// Only a subtitle file next to this video, by its exact name.
	var found bool
	for _, t := range subtitles.Sidecars(it.Path) {
		found = found || t.File == name
	}
	if !found || name != filepath.Base(name) {
		writeError(w, http.StatusNotFound, errors.New("no such subtitle file"))
		return
	}
	file := filepath.Join(filepath.Dir(it.Path), name)
	if err := os.Remove(file); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.jelly.Changed([]string{file})
	s.run.Logf("subtitles: deleted %s", name)
	s.record(store.EventDeleted, m.ID, library.Describe(m, []store.Item{it}), name)
	w.WriteHeader(http.StatusNoContent)
}

// foundSubtitles are the languages a search found subtitles in, and those it
// did not.
type foundSubtitles struct {
	Found   []string `json:"found"`
	Missing []string `json:"missing"`
}

// findSubtitles looks for the missing subtitles of one movie or episode now.
func (s *server) findSubtitles(w http.ResponseWriter, r *http.Request) {
	m, it, ok := s.subtitleItem(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	found, err := s.subs.FindMissing(ctx, m, it, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, redactError(r, err))
		return
	}
	writeJSON(w, foundSubtitles{Found: nonNil(found), Missing: nonNil(s.subs.Missing(it))})
}

// subtitleJobStart is the search for missing subtitles that started, or
// that ran already; with none to look for, a message says so.
type subtitleJobStart struct {
	Job     *subfinder.Job `json:"job"`
	Message string         `json:"message,omitempty"`
}

// subtitleJobResponse is the latest search for a movie's or show's
// subtitles, if there is one.
type subtitleJobResponse struct {
	Job *subfinder.Job `json:"job"`
}

// findMediaSubtitles looks for the missing subtitles of a movie, of every
// episode of a show, of one season (?season=2) or of one item (?item=12), in
// the background. It answers with the search, which the page then follows.
func (s *server) findMediaSubtitles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(s.subs.Languages()) == 0 || len(s.subs.Providers()) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("set up subtitle languages and a subtitle site in Settings first"))
		return
	}
	season, item := r.FormValue("season"), r.FormValue("item")
	what := "the movie"
	if m.IsShow() {
		what = "the show"
	}
	var lacking []store.Item
	for _, it := range items {
		shown, _ := it.TVDB() // the season as the page shows it
		switch {
		case season != "" && strconv.Itoa(shown) != season,
			item != "" && strconv.FormatInt(it.ID, 10) != item:
			continue
		}
		if season != "" {
			what = "season " + season
		}
		if item != "" && m.IsShow() {
			what = subfinder.ItemLabel(m, it)
		}
		if len(s.subs.Missing(it)) > 0 {
			lacking = append(lacking, it)
		}
	}
	if len(lacking) == 0 {
		writeJSON(w, subtitleJobStart{Message: "Nothing is missing subtitles in " + what + "."})
		return
	}
	job, started := s.subs.Start(m, lacking, what)
	code := http.StatusAccepted
	if !started {
		code = http.StatusOK
	}
	if viewerOf(r).member() {
		job = redactJob(job)
	}
	writeJSONStatus(w, code, subtitleJobStart{Job: job})
}

func (s *server) subtitleJob(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	job := s.subs.Job(id)
	if viewerOf(r).member() {
		job = redactJob(job)
	}
	writeJSON(w, subtitleJobResponse{Job: job})
}

// goneFrom is where the library expects a video that is not there, or "".
func goneFrom(it store.Item) string {
	if _, err := os.Stat(it.Path); err != nil {
		return it.Path
	}
	return ""
}

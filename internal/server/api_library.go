package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"unified/internal/library"
	"unified/internal/lists"
	"unified/internal/store"
	"unified/internal/tmdb"
)

// History.

// eventView is an event of the history, and whether what it was about is
// still in the library.
type eventView struct {
	store.Event
	InLibrary bool `json:"inLibrary"`
}

// historyResponse is the answer of GET /api/history.
type historyResponse struct {
	Events []eventView `json:"events"`
	// There are older events than these.
	More bool `json:"more"`
}

// history lists events, newest first: ?media= for one movie or show,
// ?events=grabbed,failed for some kinds, ?before= an event id to page back.
func (s *server) history(w http.ResponseWriter, r *http.Request) {
	q := store.HistoryQuery{Limit: 100}
	q.MediaID, _ = strconv.ParseInt(r.FormValue("media"), 10, 64)
	q.Before, _ = strconv.ParseInt(r.FormValue("before"), 10, 64)
	if n, err := strconv.Atoi(r.FormValue("limit")); err == nil {
		q.Limit = min(max(n, 1), 500)
	}
	if ev := r.FormValue("events"); ev != "" {
		q.Events = strings.Split(ev, ",")
	}
	// One more than asked for tells whether there are more.
	q.Limit++
	events, err := s.st.History(q)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	more := len(events) == q.Limit
	if more {
		events = events[:q.Limit-1]
	}
	out := []eventView{}
	inLibrary := map[int64]bool{}
	if media, err := s.st.AllMedia(); err == nil {
		for _, m := range media {
			inLibrary[m.ID] = true
		}
	}
	member := viewerOf(r).member()
	for _, e := range events {
		if member {
			if e.Event == store.EventIndexer {
				continue // the machinery, not theirs
			}
			e = redactEvent(e)
		}
		out = append(out, eventView{e, inLibrary[e.MediaID]})
	}
	writeJSON(w, historyResponse{Events: out, More: more})
}

// calendarShow is the show an episode of the calendar belongs to.
type calendarShow struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Poster string `json:"poster"`
}

// calendarEpisode is an episode of a show in the library, with the show.
type calendarEpisode struct {
	itemView
	Show calendarShow `json:"show"`
}

// calendarResponse is the answer of GET /api/calendar: the episodes airing
// in the window, which is from and to, in the order they air.
type calendarResponse struct {
	From     string            `json:"from"`
	To       string            `json:"to"`
	Episodes []calendarEpisode `json:"episodes"`
}

// calendar lists the episodes airing from ?from= to ?to= (both "2006-01-02",
// included), in the order they air, each with the show it belongs to. A
// window is at most a year, and the default is from today for four weeks.
func (s *server) calendar(w http.ResponseWriter, r *http.Request) {
	const layout = "2006-01-02"
	from, to := r.FormValue("from"), r.FormValue("to")
	today := time.Now()
	if from == "" {
		from = today.Format(layout)
	}
	start, err := time.Parse(layout, from)
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("from is not a date like 2006-01-02"))
		return
	}
	if to == "" {
		to = start.AddDate(0, 0, 27).Format(layout)
	}
	end, err := time.Parse(layout, to)
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("to is not a date like 2006-01-02"))
		return
	}
	if end.Before(start) || end.Sub(start) > 366*24*time.Hour {
		writeError(w, http.StatusBadRequest, errors.New("the window must be between a day and a year"))
		return
	}
	items, err := s.st.EpisodesAiring(from, to)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	media, err := s.st.AllMedia()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	shows := map[int64]calendarShow{}
	for _, m := range media {
		shows[m.ID] = calendarShow{m.ID, m.Title, tmdb.ImageURL(m.Poster, "w342")}
	}
	searches := s.run.Searches()
	member := viewerOf(r).member()
	out := []calendarEpisode{}
	for _, it := range items {
		sh, ok := shows[it.MediaID]
		if !ok {
			continue
		}
		iv := newItemView(it)
		if search, ok := searches[it.ID]; ok && it.State == store.Wanted {
			iv.Search = &search
		}
		if member {
			redactItem(&iv)
		}
		out = append(out, calendarEpisode{iv, sh})
	}
	writeJSON(w, calendarResponse{From: from, To: to, Episodes: out})
}

// frontStory is a movie or show that arrived recently, with what arrived.
type frontStory struct {
	mediaView
	At time.Time `json:"at"` // when the newest of it arrived
	// What arrived, newest first, as the history names it; for a show,
	// the episodes that arrived within a week of the newest.
	Arrived []string `json:"arrived"`
}

// frontPage returns the movies and shows that arrived most recently, newest
// first, each with what of it arrived: the stories of the library's front
// page.
func (s *server) frontPage(w http.ResponseWriter, r *http.Request) {
	events, err := s.st.History(store.HistoryQuery{Events: []string{store.EventImported}, Limit: 300})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	stories := []*frontStory{}
	byMedia := map[int64]*frontStory{}
	for _, e := range events {
		if st, ok := byMedia[e.MediaID]; ok {
			if st.At.Sub(e.At) < 7*24*time.Hour && !slices.Contains(st.Arrived, e.Title) {
				st.Arrived = append(st.Arrived, e.Title)
			}
			continue
		}
		if len(stories) == 4 {
			continue
		}
		m, err := s.st.Media(e.MediaID)
		if err != nil {
			continue // no longer in the library
		}
		items, err := s.st.Items(m.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		v := newMediaView(m, items)
		v.Overview, v.Poster = m.Overview, tmdb.ImageURL(m.Poster, "w500")
		st := &frontStory{mediaView: v, At: e.At, Arrived: []string{e.Title}}
		byMedia[m.ID] = st
		stories = append(stories, st)
	}
	writeJSON(w, stories)
}

// Scanning the library folders.

// scanResponse is the answer of POST /api/scan: what the movie and TV
// folders hold, and where they are.
type scanResponse struct {
	Entries   []library.ScanEntry `json:"entries"`
	MoviesDir string              `json:"moviesDir"`
	TVDir     string              `json:"tvDir"`
}

func (s *server) scan(w http.ResponseWriter, r *http.Request) {
	if !s.scanMu.TryLock() {
		writeError(w, http.StatusConflict, errors.New("a scan is running already"))
		return
	}
	defer s.scanMu.Unlock()
	cfg := s.conf.Get()
	if cfg.TMDBKey == "" {
		writeError(w, http.StatusBadRequest, errors.New("add a TMDB key in the settings first"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	entries, err := library.Scan(ctx, cfg, s.st)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if entries == nil {
		entries = []library.ScanEntry{}
	}
	writeJSON(w, scanResponse{Entries: entries, MoviesDir: cfg.MoviesDir, TVDir: cfg.TVDir})
}

// scanImportRequest is what to take into the library of what a scan found.
type scanImportRequest struct {
	Choices     []library.ScanChoice `json:"choices"`
	WantMissing bool                 `json:"wantMissing"`
}

func (s *server) scanImport(w http.ResponseWriter, r *http.Request) {
	var req scanImportRequest
	if !readJSON(w, r, &req) {
		return
	}
	if !s.scanMu.TryLock() {
		writeError(w, http.StatusConflict, errors.New("a scan is running already"))
		return
	}
	defer s.scanMu.Unlock()
	results := library.ImportScanned(s.conf.Get(), s.st, req.Choices, req.WantMissing)
	files := 0
	for _, res := range results {
		files += res.Imported
	}
	s.run.Logf("took %d files of %d movies and shows into the library", files, len(results))
	if req.WantMissing {
		s.run.Wake()
	}
	if results == nil {
		results = []library.ScanResult{}
	}
	writeJSON(w, results)
}

// Discovering movies and shows.

// discoverResponse is a page of one of TMDB's lists, and how many there are.
type discoverResponse struct {
	Results []resultView `json:"results"`
	Pages   int          `json:"pages"`
}

// discover pages through one of TMDB's lists: ?kind=movie|show,
// ?list=trending|popular|top_rated|upcoming, ?page= from 1.
func (s *server) discover(w http.ResponseWriter, r *http.Request) {
	kind := r.FormValue("kind")
	if kind != "show" {
		kind = "movie"
	}
	list := r.FormValue("list")
	if list == "" {
		list = tmdb.Trending
	}
	page, _ := strconv.Atoi(r.FormValue("page"))
	results, pages, err := tmdb.New(s.conf.Get().TMDBKey).Browse(kind, list, max(page, 1))
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, discoverResponse{Results: s.resultViews(kind, results), Pages: pages})
}

// Lists.

// listsResponse is the answer of GET /api/lists.
type listsResponse struct {
	Lists []store.List `json:"lists"`
	// A Trakt client ID is set, which Trakt's lists need.
	Trakt bool `json:"trakt"`
}

func (s *server) lists(w http.ResponseWriter, r *http.Request) {
	lists, err := s.st.Lists()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, listsResponse{Lists: lists, Trakt: s.conf.Get().TraktClientID != ""})
}

// addListRequest is a list to add.
type addListRequest struct {
	Kind   string `json:"kind" ts:"ListKind"`
	Source string `json:"source"`
	Want   string `json:"want" ts:"ListWant"`
}

// addList adds a list and syncs it at once, so its movies and shows are in
// the library when it answers.
func (s *server) addList(w http.ResponseWriter, r *http.Request) {
	var req addListRequest
	if !readJSON(w, r, &req) {
		return
	}
	source, err := lists.Normalize(req.Kind, req.Source)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	switch req.Want {
	case store.WantAll, store.WantFirst, store.WantNone:
	default:
		writeError(w, http.StatusBadRequest, errors.New(`want must be "all", "first" or "none"`))
		return
	}
	l := store.List{Kind: req.Kind, Source: source, Want: req.Want}
	// Fetched once first, so a list that cannot be read is not added.
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	name, entries, err := s.listSync.Fetch(ctx, l)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	l.Name = name
	if l.ID, err = s.st.AddList(l); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			err = errors.New("that list is added already")
		}
		writeError(w, http.StatusConflict, err)
		return
	}
	s.run.Logf("added the list %s (%d movies and shows)", l.Name, entries)
	s.syncOne(w, r, l)
}

func (s *server) removeList(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.st.RemoveList(id); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) syncListNow(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	l, err := s.st.List(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, errors.New("no such list"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.syncOne(w, r, l)
}

// syncResult is how syncing a list went: the titles it added.
type syncResult struct {
	ID    int64    `json:"id"`
	Added []string `json:"added"`
	Error string   `json:"error,omitempty"`
}

// syncOne syncs a list and answers with the titles it added.
func (s *server) syncOne(w http.ResponseWriter, r *http.Request, l store.List) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	added, err := s.listSync.Sync(ctx, l)
	if added == nil {
		added = []string{}
	}
	out := syncResult{ID: l.ID, Added: added}
	if err != nil {
		out.Error = err.Error()
	}
	writeJSON(w, out)
}

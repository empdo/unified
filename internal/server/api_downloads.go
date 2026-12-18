package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"unified/internal/config"
	"unified/internal/library"
	"unified/internal/release"
	"unified/internal/runner"
	"unified/internal/store"
	"unified/internal/torznab"
)

// What is downloading, the blocklist, and picking releases by hand.

// Status and downloads.

type downloadView struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
}

// statusResponse is the answer of GET /api/status.
type statusResponse struct {
	Status runner.Status `json:"status"`
	// The latest downloads that are no longer running.
	Recent []downloadView `json:"recent"`
	// Whether a TMDB key is set.
	TMDB bool `json:"tmdb"`
	// How many indexers are set up.
	Indexers  int     `json:"indexers"`
	SeedRatio float64 `json:"seedRatio"`
	// Movies and episodes imported since midnight, for the dateline.
	ArrivedToday int `json:"arrivedToday"`
	// Who is signed in with OIDC or Jellyfin; empty with the password or none.
	User string `json:"user"`
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	st := s.run.Snapshot()
	st.Log = st.Log[:min(len(st.Log), 50)]
	dls, err := s.st.RecentInactive(20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	recent := make([]downloadView, 0, len(dls))
	for _, d := range dls {
		recent = append(recent, downloadView{d.ID, d.Name, d.State})
	}
	if viewerOf(r).member() {
		st = redactStatus(st)
	}
	writeJSON(w, statusResponse{
		Status:       st,
		Recent:       recent,
		TMDB:         s.conf.Get().TMDBKey != "",
		User:         s.signedInAs(r),
		Indexers:     len(s.conf.Get().Indexers),
		SeedRatio:    s.conf.Get().SeedRatio,
		ArrivedToday: s.st.CountEvents(store.EventImported, midnight(time.Now())),
	})
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func (s *server) searchNow(w http.ResponseWriter, r *http.Request) {
	s.run.SearchAll()
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) failDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	s.run.Fail(id)
	w.WriteHeader(http.StatusNoContent)
}

type blockView struct {
	Name   string    `json:"name"`
	Reason string    `json:"reason"`         // "" for entries from before reasons were kept
	At     time.Time `json:"at,omitzero"`    // when it was blocked, if known
	Until  time.Time `json:"until,omitzero"` // when it is let go; absent for good
}

// blocklist lists the releases that are never grabbed by themselves.
func (s *server) blocklist(w http.ResponseWriter, r *http.Request) {
	entries, err := s.st.Blocklist()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	out := []blockView{}
	for _, e := range entries {
		out = append(out, blockView{e.Name, e.Reason, e.At, e.Until})
	}
	writeJSON(w, out)
}

// unblockRequest names the releases to take off the blocklist.
type unblockRequest struct {
	Names []string `json:"names"`
}

// unblock takes releases off the blocklist. The items they were for are
// looked for again when their turn comes, or at once with Search now.
func (s *server) unblock(w http.ResponseWriter, r *http.Request) {
	var req unblockRequest
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.st.Unblock(req.Names); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	for _, n := range req.Names {
		s.run.Logf("took %s off the blocklist", n)
	}
	w.WriteHeader(http.StatusNoContent)
}

// candidateView is a release found for a movie, episode or season.
type candidateView struct {
	Title      string `json:"title"`
	Indexer    string `json:"indexer"`
	Size       int64  `json:"size"`
	Seeders    int    `json:"seeders"`
	Resolution string `json:"resolution"`
	Source     string `json:"source"`
	Codec      string `json:"codec"`
	Group      string `json:"group"`
	// "HDR", "DV HDR" or "DV"; "" for neither.
	HDR string `json:"hdr,omitempty"`
	// Languages it names, DUBBED and PROPER, for the list to show.
	Tags   []string `json:"tags"`
	Reject string   `json:"reject,omitempty"`
	Link   string   `json:"link"`
}

// What GET /api/releases says, one JSON object a line (NDJSON), each flushed
// as it is written: first a "start" with every indexer, then an "indexer" as
// each one answers or fails, then an "end". Each carries the ranked
// candidates of everything found so far, so the page shows releases as the
// indexers answer. NDJSON and not server-sent events, as the page reads it
// with fetch like its other calls, an EventSource would ask again by itself
// when the connection drops, which would search anew, and the lines are
// plain JSON for the same types and tests as the rest of the API.

// releaseIndexer is how one indexer's part of a search stands.
type releaseIndexer struct {
	Name string `json:"name"`
	// "searching"; "answered", with Count and Millis; "failed", with Error
	// and the Until it is left alone; or "skipped" for one that failed
	// lately, with Error and Until from then.
	State string `json:"state" ts:"ReleaseIndexerState"`
	Error string `json:"error,omitempty"`
	// When it is asked again by itself; for a failed or skipped indexer.
	Until time.Time `json:"until,omitzero"`
	// How long it took, and how many releases it found, for one that
	// answered or failed.
	Millis int64 `json:"millis"`
	Count  int   `json:"count"`
}

// releasesEvent is one line of the answer of GET /api/releases.
type releasesEvent struct {
	Event string `json:"event" ts:"ReleasesEventKind"`
	// What is searched for; in the start.
	Query string `json:"query,omitempty"`
	// Every indexer, in the order they are set up; in the start.
	Indexers []releaseIndexer `json:"indexers,omitempty"`
	// The indexer that has just answered; in an indexer event.
	Indexer *releaseIndexer `json:"indexer,omitempty"`
	// Everything found so far, ranked.
	Candidates []candidateView `json:"candidates"`
}

// releases searches the indexers for a movie, episode or season, and
// answers as they do (see releasesEvent). Indexers that failed lately are
// skipped, unless named in anyway (?anyway=Name, once for each), and those
// that fail now are left alone from then on by the background search too.
func (s *server) releases(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.FormValue("media"), 10, 64)
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	season, _ := strconv.Atoi(r.FormValue("season"))
	episode, _ := strconv.Atoi(r.FormValue("episode"))
	want, err := library.WantFor(s.st, m, season, episode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	cfg := s.conf.Get()
	health := s.run.IndexerHealth()

	n := len(cfg.Indexers)
	states := make([]releaseIndexer, n)
	found := make([][]torznab.Release, n)
	var asking []config.Indexer
	var at []int // where in cfg.Indexers each one asked is
	for i, ix := range cfg.Indexers {
		states[i] = releaseIndexer{Name: ix.Name, State: "searching"}
		if until, why, down := health.State(ix.Name); down && !slices.Contains(r.Form["anyway"], ix.Name) {
			states[i] = releaseIndexer{Name: ix.Name, State: "skipped", Error: errorOf(ix.Name, why), Until: until}
			continue
		}
		asking = append(asking, ix)
		at = append(at, i)
	}

	// Through a reverse proxy: no caching, and nginx's own switch for not
	// buffering; Caddy flushes a response of unknown length at once.
	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	enc := json.NewEncoder(w)
	flush := http.NewResponseController(w).Flush
	// Only the handler and, one at a time, the callback of SearchEach write.
	rank := func() []candidateView {
		var all []torznab.Release
		for _, rels := range found {
			all = append(all, rels...)
		}
		return candidateViews(release.Rank(cfg.QualityFor(m.Profile), want, all, s.st.Blocked))
	}
	send := func(ev releasesEvent) {
		ev.Candidates = rank()
		if enc.Encode(ev) == nil {
			flush()
		}
	}
	send(releasesEvent{Event: "start", Query: want.Query(), Indexers: slices.Clone(states)})

	library.SearchEach(r.Context(), asking, want, health, func(j int, f library.Found) {
		i := at[j]
		found[i] = f.Releases
		st := releaseIndexer{Name: f.Indexer.Name, State: "answered", Millis: f.Took.Milliseconds(), Count: len(f.Releases)}
		if f.Err != nil {
			st.State, st.Error, st.Until = "failed", errorOf(st.Name, f.Err.Error()), f.Until
			if r.Context().Err() == nil {
				s.run.Warnf("  indexer error: %v (not asking it again until %s)", f.Err, f.Until.Format("15:04"))
			}
		} else if _, down := health.Down(st.Name); down {
			// Asked anyway, and it answered: it is well again.
			health.Recover(st.Name)
		}
		states[i] = st
		send(releasesEvent{Event: "indexer", Indexer: &st})
	})
	if r.Context().Err() == nil {
		send(releasesEvent{Event: "end"})
	}
}

// errorOf is an error as the page words it, without the indexer's name that
// starts it.
func errorOf(name, msg string) string { return strings.TrimPrefix(msg, name+": ") }

// candidateViews is what the page shows of ranked releases.
func candidateViews(ranked []release.Candidate) []candidateView {
	out := []candidateView{}
	for _, c := range ranked {
		hdr := strings.TrimSpace(map[bool]string{true: "DV"}[c.Info.DV] + " " + map[bool]string{true: "HDR"}[c.Info.HDR])
		tags := []string{}
		for _, l := range c.Info.Languages {
			tags = append(tags, strings.ToUpper(l))
		}
		if c.Info.Dubbed {
			tags = append(tags, "DUBBED")
		}
		if c.Info.Proper {
			tags = append(tags, "PROPER")
		}
		out = append(out, candidateView{
			c.Title, c.Indexer, c.Size, c.Seeders,
			c.Info.Resolution, c.Info.Source, c.Info.Codec, c.Info.Group, hdr, tags, c.Reject, c.Link,
		})
	}
	return out
}

// grabRequest is the release to download, and what for.
type grabRequest struct {
	Media   int64  `json:"media"`
	Season  int    `json:"season"`
	Episode int    `json:"episode"`
	Title   string `json:"title"`
	Link    string `json:"link"`
	// The indexer the release came from, if the page knows.
	Indexer string `json:"indexer"`
}

// grabRelease downloads a release picked on the releases page, even one the
// ranking rejected. It is for the same movie, episode or season (episode 0)
// the page searched for, and covers those items that are not downloading
// already, which the runner loop picks just before it grabs, as a search
// round may grab meanwhile. For a season, that is the episodes aired so far.
func (s *server) grabRelease(w http.ResponseWriter, r *http.Request) {
	var req grabRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Title == "" || req.Link == "" {
		writeError(w, http.StatusBadRequest, errors.New("title and link are required"))
		return
	}
	m, err := s.st.Media(req.Media)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	items, err := s.st.Items(m.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// The release is named in scene numbering, so it covers the items in
	// the scene season or episode the page searched for.
	want, err := library.WantFor(s.st, m, req.Season, req.Episode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	today := time.Now().Format("2006-01-02")
	var ids []int64
	for _, it := range items {
		season, episode := it.Scene()
		covered := !m.IsShow() ||
			season == want.Season && (episode == want.Episode ||
				want.Episode == 0 && it.AirDate != "" && it.AirDate <= today)
		if covered {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		writeError(w, http.StatusNotFound, errors.New("no such episode in the library, or none aired yet"))
		return
	}
	if err := s.run.Grab(r.Context(), ids, req.Title, req.Link, req.Indexer); errors.Is(err, store.ErrItemDownloading) {
		writeError(w, http.StatusConflict, err)
		return
	} else if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

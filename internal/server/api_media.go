package server

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"

	"unified/internal/config"
	"unified/internal/library"
	"unified/internal/runner"
	"unified/internal/store"
	"unified/internal/subfinder"
	"unified/internal/tmdb"
)

// The library: movies and shows, their seasons and files, and what is wanted
// of them.

// Library.

type mediaView struct {
	ID       int64          `json:"id"`
	Kind     string         `json:"kind" ts:"Kind"`
	TMDBID   int            `json:"tmdbId"`
	Title    string         `json:"title"`
	Year     int            `json:"year"`
	Poster   string         `json:"poster"` // full image URL, "" when unknown
	Overview string         `json:"overview,omitempty"`
	Profile  string         `json:"profile"`                                        // quality profile id
	Counts   map[string]int `json:"counts" ts:"Partial<Record<ItemState, number>>"` // items per state
	// When something of it was last imported, if within newFor.
	ArrivedAt time.Time `json:"arrivedAt,omitzero"`
}

// How long a movie or show counts as new after something of it arrived.
const newFor = 7 * 24 * time.Hour

func newMediaView(m store.Media, items []store.Item) mediaView {
	v := mediaView{
		ID: m.ID, Kind: m.Kind, TMDBID: m.TMDBID, Title: m.Title, Year: m.Year,
		Poster: tmdb.ImageURL(m.Poster, "w342"), Profile: m.Profile, Counts: map[string]int{},
	}
	for _, it := range items {
		v.Counts[it.State]++
	}
	return v
}

// libraryItem is a movie or show as the library lists it.
type libraryItem struct {
	mediaView
	yoursView
}

func (s *server) library(w http.ResponseWriter, r *http.Request) {
	media, err := s.st.AllMedia()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	arrived, err := s.st.LastEvents(store.EventImported, time.Now().Add(-newFor))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	who := viewerOf(r)
	reqs, err := s.st.Requesters()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	names, err := s.requesterNames(who)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	out := []libraryItem{}
	for i := len(media) - 1; i >= 0; i-- {
		items, err := s.st.Items(media[i].ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		v := newMediaView(media[i], items)
		v.ArrivedAt = arrived[media[i].ID]
		out = append(out, libraryItem{v, yoursOf(who, reqs, media[i], items, names)})
	}
	writeJSON(w, out)
}

type itemView struct {
	ID int64 `json:"id"`
	// In TheTVDB's numbering, which splits into seasons what TMDB keeps in
	// one, as for much anime; TMDB's when they don't differ.
	Season  int `json:"season"`
	Episode int `json:"episode"`
	// TMDB's numbering, "S01E29", when it differs.
	TMDB    string `json:"tmdb,omitempty"`
	Title   string `json:"title"`
	AirDate string `json:"airDate"`
	State   string `json:"state" ts:"ItemState"`
	Path    string `json:"path,omitempty"`
	// The download bringing it, while it is downloading.
	DownloadID int64 `json:"downloadId,omitempty"`
	// Where the search for it stands, while it is wanted.
	Search *runner.ItemSearch `json:"search,omitempty"`
	// Its subtitles, once in the library.
	Subtitles *subtitleView `json:"subtitles,omitempty"`
}

type seasonView struct {
	Number   int        `json:"number"`
	Episodes []itemView `json:"episodes"`
}

// newItemView is an item as the UI shows it, without its search and
// subtitles, which the caller adds.
func newItemView(it store.Item) itemView {
	season, episode := it.TVDB()
	iv := itemView{ID: it.ID, Season: season, Episode: episode, Title: it.Title, AirDate: it.AirDate, State: it.State, Path: it.Path}
	if season != it.Season || episode != it.Episode {
		iv.TMDB = fmt.Sprintf("S%02dE%02d", it.Season, it.Episode)
	}
	if it.State == store.Downloading {
		iv.DownloadID = it.Download.Int64
	}
	return iv
}

// mediaDetail is a movie or show with its items, as GET /api/media/{id}
// answers.
type mediaDetail struct {
	mediaView
	yoursView
	Movie   *itemView    `json:"movie,omitempty"`
	Seasons []seasonView `json:"seasons"`
	// The latest search for its missing subtitles, while running and a
	// while after.
	SubtitleJob *subfinder.Job `json:"subtitleJob"`
	// Files in the library not in the resolution its profile prefers
	// most, which Upgrade would replace, by season (0 for a movie).
	Upgradable     map[int]int `json:"upgradable"`
	BestResolution string      `json:"bestResolution"`
}

func (s *server) media(w http.ResponseWriter, r *http.Request) {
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
	who := viewerOf(r)
	reqs, err := s.st.Requesters()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	names, err := s.requesterNames(who)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	v := newMediaView(m, items)
	v.Overview = m.Overview
	out := mediaDetail{
		mediaView: v, yoursView: yoursOf(who, reqs, m, items, names),
		Seasons: []seasonView{}, SubtitleJob: s.subs.Job(id), Upgradable: map[int]int{},
	}
	if who.member() {
		out.SubtitleJob = redactJob(out.SubtitleJob)
	}
	cfg := s.conf.Get()
	if top := cfg.Profile(m.Profile).Resolutions; len(top) > 0 {
		out.BestResolution = top[0]
	}
	for _, it := range library.Upgradable(cfg, s.st, m, items) {
		out.Upgradable[it.Season]++
	}
	searches := s.run.Searches()
	for _, it := range items {
		iv := newItemView(it)
		season := iv.Season
		if search, ok := searches[it.ID]; ok && it.State == store.Wanted {
			iv.Search = &search
		}
		iv.Subtitles = s.subtitleView(it)
		if who.member() {
			redactItem(&iv)
		}
		if !m.IsShow() {
			out.Movie = &iv
			break
		}
		i := slices.IndexFunc(out.Seasons, func(sv seasonView) bool { return sv.Number == season })
		if i < 0 {
			i = len(out.Seasons)
			out.Seasons = append(out.Seasons, seasonView{Number: season})
		}
		out.Seasons[i].Episodes = append(out.Seasons[i].Episodes, iv)
	}
	// In order, should TVDB's numbering not follow TMDB's.
	sort.Slice(out.Seasons, func(i, j int) bool { return out.Seasons[i].Number < out.Seasons[j].Number })
	for _, sv := range out.Seasons {
		sort.SliceStable(sv.Episodes, func(i, j int) bool { return sv.Episodes[i].Episode < sv.Episodes[j].Episode })
	}
	writeJSON(w, out)
}

// addMediaRequest is a movie or show to add, or for a member to ask for.
type addMediaRequest struct {
	Kind    string `json:"kind" ts:"Kind"`
	TMDBID  int    `json:"tmdbId"`
	WantAll bool   `json:"wantAll"`
	// A quality profile id; "" keeps the default, or what it had.
	Profile string `json:"profile,omitempty"`
	// For members, a show's seasons to ask for instead of all, as the
	// Seerr API numbers them.
	Seasons []int `json:"seasons,omitempty"`
}

// addedResponse is the id of the movie or show added, or asked for.
type addedResponse struct {
	ID int64 `json:"id"`
}

// addMedia adds a movie or show to the library, wanting all of it with
// wantAll. For members, adding is asking (memberAdd).
func (s *server) addMedia(w http.ResponseWriter, r *http.Request) {
	var req addMediaRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Kind != "movie" && req.Kind != "show" {
		writeError(w, http.StatusBadRequest, errors.New(`kind must be "movie" or "show"`))
		return
	}
	who := viewerOf(r)
	if who.member() {
		s.memberAdd(w, who, req.Kind, req.TMDBID, req.WantAll, req.Seasons)
		return
	}
	existing := s.st.MediaByTMDB(req.Kind, req.TMDBID)
	cfg := s.conf.Get()
	pick, err := tmdb.New(cfg.TMDBKey).Details(req.Kind, req.TMDBID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if req.Profile != "" && cfg.Profile(req.Profile).ID != req.Profile {
		writeError(w, http.StatusBadRequest, fmt.Errorf("no quality profile %q", req.Profile))
		return
	}
	id, _, _, err := library.Add(cfg, s.st, req.Kind, pick, req.Profile, func(int, int) bool { return req.WantAll })
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	detail := ""
	if who.jellyfin() {
		// An admin signed in with Jellyfin adds it as their own, not the
		// owner's, which store.AddMedia makes every new title.
		if existing == 0 {
			if err := s.st.HandOver(id); err != nil {
				s.run.Warnf("could not record who added %s: %v", m.Title, err)
			}
		}
		detail = "added by " + who.Name
	}
	s.record(store.EventAdded, id, library.Describe(m, nil), detail)
	s.wantedBy(who, m, store.WholeTitle)
	s.run.Wake()
	writeJSON(w, addedResponse{ID: id})
}

// memberAdd is a member adding a movie or show: asking for it as through
// the Seerr API (requestTitle), the movie, all of a show with wantAll, or
// the seasons listed, in the default quality profile and within their space.
func (s *server) memberAdd(w http.ResponseWriter, who viewer, kind string, tmdbID int, wantAll bool, list []int) {
	all := kind == "movie" || wantAll && len(list) == 0
	var seasons map[int]bool
	if !all {
		seasons = map[int]bool{}
		for _, n := range list {
			// unified leaves specials out of the library.
			if n > 0 {
				seasons[n] = true
			}
		}
		if len(seasons) == 0 {
			writeError(w, http.StatusBadRequest, errors.New("Choose the seasons you want."))
			return
		}
	}
	m, err := s.requestTitle(who.User, kind, tmdbID, all, seasons, "")
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, addedResponse{ID: m.ID})
}

// removeMedia removes a movie or show from the library, and with ?files=1
// deletes its files too. Members may remove only what they alone asked
// for, and its files always go with it; what others want too they may
// withdraw from instead (withdrawTitle).
func (s *server) removeMedia(w http.ResponseWriter, r *http.Request) {
	if who := viewerOf(r); who.member() {
		m, items, reqs, err := s.titleFor(r)
		if err == nil {
			err = s.removeTitle(r.Context(), who.User, m, items, reqs, true)
		}
		if err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.remove(w, r, r.FormValue("files") == "1", true)
}

// removeSeasonOf takes a season of a show out of the library
// (removeSeason): what of it downloads stops, its files are
// deleted, and a show with nothing left goes. Members may remove only a
// season they alone asked for.
func (s *server) removeSeasonOf(w http.ResponseWriter, r *http.Request) {
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	who := viewerOf(r)
	m, items, reqs, err := s.titleFor(r)
	if err == nil {
		err = s.removeSeason(r.Context(), who.user(), m, items, reqs, int(season), who.member())
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// memberMaySeason refuses a member who may not stop wanting a season of a
// show: one someone else asked for too. Admins may.
func (s *server) memberMaySeason(r *http.Request, season int) error {
	who := viewerOf(r)
	if !who.member() {
		return nil
	}
	m, _, reqs, err := s.titleFor(r)
	if err != nil {
		return err
	}
	return s.maySeason(who.User, m, reqs, season, true)
}

// deleteFiles deletes the files of a movie or show but keeps it in the
// library, no longer wanted.
func (s *server) deleteFiles(w http.ResponseWriter, r *http.Request) {
	s.remove(w, r, true, false)
}

func (s *server) remove(w http.ResponseWriter, r *http.Request, deleteFiles, fromLibrary bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if _, err := s.st.Media(id); err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	if err := s.run.Remove(r.Context(), id, deleteFiles, fromLibrary); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteSeasonFiles deletes the files of a season's episodes and stops
// wanting them.
func (s *server) deleteSeasonFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var ids []int64
	for _, it := range items {
		if inSeason(it, int(season)) {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		writeError(w, http.StatusNotFound, errors.New("no such season"))
		return
	}
	if err := s.run.DeleteItems(r.Context(), id, ids); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cancelSeason stops the season's running downloads and stops wanting its
// missing episodes. Episodes in the library stay.
func (s *server) cancelSeason(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	if err := s.memberMaySeason(r, int(season)); err != nil {
		fail(w, err)
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var downloading []int64
	for _, it := range items {
		if inSeason(it, int(season)) && it.State == store.Downloading {
			downloading = append(downloading, it.ID)
		}
	}
	// First, so nothing new is grabbed for the season meanwhile.
	if err := s.setSeasonWanted(items, int(season), false); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.run.CancelItems(r.Context(), id, downloading); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteItemFiles deletes the file of one episode or movie and stops wanting
// it.
func (s *server) deleteItemFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	it, err := s.st.Item(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("no such episode"))
		return
	}
	if err := s.run.DeleteItems(r.Context(), it.MediaID, []int64{id}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type wantRequest struct {
	Want bool `json:"want"`
}

func (s *server) wantSeason(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	season, ok := pathID(w, r, "season")
	if !ok {
		return
	}
	var req wantRequest
	if !readJSON(w, r, &req) {
		return
	}
	who := viewerOf(r)
	if who.member() && req.Want {
		// Asking, as through the Seerr API, within their space.
		m, items, _, err := s.titleFor(r)
		if err == nil {
			err = s.askForSeason(who.User, m, items, int(season))
		}
		if err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.memberMaySeason(r, int(season)); err != nil {
		fail(w, err)
		return
	}
	items, err := s.st.Items(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.setSeasonWanted(items, int(season), req.Want); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if req.Want {
		if m, err := s.st.Media(id); err == nil {
			s.wantedBy(who, m, int(season))
		}
		s.run.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) wantItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req wantRequest
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.st.SetItemWanted(id, req.Want); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if req.Want {
		if it, err := s.st.Item(id); err == nil {
			if m, err := s.st.Media(it.MediaID); err == nil {
				s.wantedBy(viewerOf(r), m, tvdbSeason(it))
			}
		}
		s.run.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

// profileView is a quality profile as the web UI and the Seerr API show it.
type profileView struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Resolutions  []string `json:"resolutions"`
	MaxMovieGB   float64  `json:"maxMovieGB"`
	MaxEpisodeGB float64  `json:"maxEpisodeGB"`
	// The largest release per minute of runtime, in MB, for a movie and for
	// an episode; 0 for none. Used instead of the sizes in GB where the
	// runtime is known.
	MaxMovieMBPerMinute   float64 `json:"maxMovieMBPerMinute"`
	MaxEpisodeMBPerMinute float64 `json:"maxEpisodeMBPerMinute"`
	UpgradeUntil          string  `json:"upgradeUntil"`
	// Whether a file in a profile's resolution is still replaced by a
	// BluRay release of it when from WEB, or by an HDR one when without.
	UpgradeToBluRay bool `json:"upgradeToBluRay"`
	UpgradeToHDR    bool `json:"upgradeToHDR"`
}

func profileViews(ps []config.Profile) []profileView {
	out := []profileView{}
	for _, p := range ps {
		out = append(out, profileView{
			ID: p.ID, Name: p.Name, Resolutions: nonNil(p.Resolutions), MaxMovieGB: p.MaxMovieGB, MaxEpisodeGB: p.MaxEpisodeGB,
			MaxMovieMBPerMinute: p.MaxMovieMBPerMinute, MaxEpisodeMBPerMinute: p.MaxEpisodeMBPerMinute,
			UpgradeUntil: p.UpgradeUntil, UpgradeToBluRay: p.UpgradeToBluRay, UpgradeToHDR: p.UpgradeToHDR,
		})
	}
	return out
}

func (s *server) profiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, profileViews(s.conf.Get().Profiles))
}

// setProfileRequest is the quality profile to give a movie or show.
type setProfileRequest struct {
	Profile string `json:"profile"`
}

// upgradedResponse is how many items upgrading wants again.
type upgradedResponse struct {
	Items int `json:"items"`
}

// setProfile gives a movie or show another quality profile, for what it
// downloads from now on; files it has stay.
func (s *server) setProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req setProfileRequest
	if !readJSON(w, r, &req) {
		return
	}
	if s.conf.Get().Profile(req.Profile).ID != req.Profile {
		writeError(w, http.StatusBadRequest, fmt.Errorf("no quality profile %q", req.Profile))
		return
	}
	m, err := s.st.Media(id)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("not in the library"))
		return
	}
	if err := s.st.SetProfile(id, req.Profile); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.run.Logf("%s now uses the %s quality profile", m.Title, s.conf.Get().Profile(req.Profile).Name)
	s.run.Wake()
	w.WriteHeader(http.StatusNoContent)
}

// upgradeMedia wants the movie, or a show's episodes (?season=2 for one
// season), again where their files are not in the resolution the profile
// prefers most. Their files stay until better ones are imported.
func (s *server) upgradeMedia(w http.ResponseWriter, r *http.Request) {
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
	season := r.FormValue("season")
	var ids []int64
	for _, it := range library.Upgradable(s.conf.Get(), s.st, m, items) {
		if n, err := strconv.Atoi(season); season == "" || err == nil && inSeason(it, n) {
			ids = append(ids, it.ID)
		}
	}
	if err := s.st.WantUpgrade(ids); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(ids) > 0 {
		s.run.Logf("%s: looking for better quality for %d files", m.Title, len(ids))
		s.run.Wake()
	}
	writeJSON(w, upgradedResponse{Items: len(ids)})
}

// inSeason reports whether an item is in a season as the web UI shows
// seasons: by TheTVDB's numbering, which splits what TMDB keeps in one.
func inSeason(it store.Item, season int) bool {
	s, _ := it.TVDB()
	return s == season
}

// setSeasonWanted wants the ignored episodes of a season as the web UI shows
// it, or with want false, stops wanting those not yet grabbed.
func (s *server) setSeasonWanted(items []store.Item, season int, want bool) error {
	for _, it := range items {
		if inSeason(it, season) {
			if err := s.st.SetItemWanted(it.ID, want); err != nil {
				return err
			}
		}
	}
	return nil
}

package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"unified/internal/art"
	"unified/internal/config"
	"unified/internal/importer"
	"unified/internal/jellysync"
	"unified/internal/notify"
	"unified/internal/password"
	"unified/internal/prowlarr"
	"unified/internal/store"
	"unified/internal/torznab"
)

// Settings, and the checks that go with them.

// Settings.

type indexerView struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
	// Seconds to wait for an answer; 0 is the default.
	TimeoutSeconds int `json:"timeoutSeconds"`
	// Seeding rules of its own; null uses the global settings.
	SeedRatio    *float64 `json:"seedRatio"`
	MinSeedHours *float64 `json:"minSeedHours"`
	// Prowlarr's id of an indexer that comes from Prowlarr, 0 for one added
	// by hand. Its URL and key follow the Prowlarr connection; the server
	// keeps them whatever a save says.
	ProwlarrID int `json:"prowlarrId"`
	// Until when Prowlarr has paused it after failures, RFC 3339; empty:
	// it has not. Read-only.
	PausedUntil string `json:"pausedUntil"`
}

// prowlarrStatusView is how the last sync with Prowlarr went.
type prowlarrStatusView struct {
	// When it ended, RFC 3339; empty: none yet.
	SyncedAt string `json:"syncedAt"`
	// Why it failed; empty: it worked.
	Error string `json:"error"`
}

// transferView is how much bandwidth and how many connections torrents use.
type transferView struct {
	MaxDownloadKBps    int    `json:"maxDownloadKBps"`
	MaxUploadKBps      int    `json:"maxUploadKBps"`
	AltDownloadKBps    int    `json:"altDownloadKBps"`
	AltUploadKBps      int    `json:"altUploadKBps"`
	AltSchedule        string `json:"altSchedule"`
	MaxActiveDownloads int    `json:"maxActiveDownloads"`
	MaxActiveSeeds     int    `json:"maxActiveSeeds"`
	MaxConnections     int    `json:"maxConnections"`
}

type qualityView struct {
	Resolutions  []string `json:"resolutions"`
	PreferCodecs []string `json:"preferCodecs"`
	MaxMovieGB   float64  `json:"maxMovieGB"`
	MaxEpisodeGB float64  `json:"maxEpisodeGB"`
	MinSeeders   int      `json:"minSeeders"`
	// ISO 639-1 codes of languages releases naming them are preferred for.
	PreferLanguages []string `json:"preferLanguages"`
	AvoidDubbed     bool     `json:"avoidDubbed"`
	// Release groups never taken, such as those known for upscales.
	BlockedGroups     []string `json:"blockedGroups"`
	AllowUnverified4K bool     `json:"allowUnverified4K"`
}

// settingsResponse is everything of the settings page, as GET /api/settings
// answers; saveSettings reads settingsRequest.
type settingsResponse struct {
	Profiles      []profileView `json:"profiles"`
	TMDBKey       string        `json:"tmdbKey"`
	TraktClientID string        `json:"traktClientId"`
	Indexers      []indexerView `json:"indexers"`
	Quality       qualityView   `json:"quality"`
	// Prowlarr's address and API key; both empty: no connection.
	ProwlarrURL    string             `json:"prowlarrUrl"`
	ProwlarrAPIKey string             `json:"prowlarrApiKey"`
	Prowlarr       prowlarrStatusView `json:"prowlarr"`
	// 0 means no limit.
	SeedRatio          float64 `json:"seedRatio"`
	SeedWhileInLibrary bool    `json:"seedWhileInLibrary"`
	// 0 means no limit.
	SeedDays float64 `json:"seedDays"`
	// 0 means no minimum.
	MinSeedHours float64 `json:"minSeedHours"`
	// 0 turns the free space check off.
	MinFreeGB      float64            `json:"minFreeGB"`
	DownloadFolder downloadFolderView `json:"downloadFolder"`
	Transfer       transferView       `json:"transfer"`
	NotifyURL      string             `json:"notifyURL"`
	// Shell command run after each import; set in the config file only, so
	// read-only here, and changed with a restart.
	OnImportCommand string `json:"onImportCommand"`
	// Receives a JSON POST about each imported file; empty: none.
	OnImportURL string `json:"onImportUrl"`
	// Jellyfin server whose users may request through the Seerr API; empty:
	// off.
	JellyfinURL string `json:"jellyfinUrl"`
	// Lets unified tell Jellyfin about new and deleted files; empty: it
	// doesn't.
	JellyfinAPIKey string `json:"jellyfinApiKey"`
	// Web apps on other sites that may call the Seerr API from a browser,
	// such as "https://mako.example.com".
	SeerrOrigins []string `json:"seerrOrigins"`
	// How episode files are numbered: as TMDB (Jellyfin's default) or
	// TheTVDB.
	EpisodeNumbering string `json:"episodeNumbering" ts:"EpisodeNumbering"`
	// unified's address as Jellyfin and its apps reach it, for .strm files
	// of what is downloading; empty: none.
	StrmURL        string           `json:"strmUrl"`
	Naming         namingView       `json:"naming"`
	PasswordSet    bool             `json:"passwordSet"`
	JellyfinSignIn bool             `json:"jellyfinSignIn"`
	OIDCIssuer     string           `json:"oidcIssuer"`
	OIDC           oidcView         `json:"oidc"`
	Subtitles      subtitleSettings `json:"subtitles"`
	// What sets the password at each start, which the web UI then cannot
	// change: "UNIFIED_PASSWORD" or "the config file"; empty for neither.
	PasswordFrom string `json:"passwordFrom"`
	// Shown for reference; these change in the config file and need a
	// restart.
	Fixed fixedView `json:"fixed"`
}

// fixedView is the settings that only the config file changes.
type fixedView struct {
	// How many daily backups of the database are kept; 0: backups are off.
	BackupKeep int `json:"backupKeep"`
	// Events older than this many days are deleted from the history; 0:
	// kept for good.
	HistoryDays int `json:"historyDays"`
	// When the newest backup was made, RFC 3339; empty: none yet.
	LastBackup      string `json:"lastBackup"`
	DataDir         string `json:"dataDir"`
	DownloadDir     string `json:"downloadDir"`
	MoviesDir       string `json:"moviesDir"`
	TVDir           string `json:"tvDir"`
	ListenPort      int    `json:"listenPort"`
	VPNInterface    string `json:"vpnInterface"`
	VPNFromEnv      bool   `json:"vpnFromEnv"`
	ConfigPath      string `json:"configPath"`
	RestartRequired string `json:"restartRequired"`
}

func (s *server) settings(w http.ResponseWriter, r *http.Request) {
	c := s.conf.Get()
	indexers := []indexerView{}
	ps := s.prowlarr.Status()
	for _, ix := range c.Indexers {
		v := indexerView{Name: ix.Name, URL: ix.URL, APIKey: ix.APIKey, TimeoutSeconds: ix.TimeoutSeconds, SeedRatio: ix.SeedRatio, MinSeedHours: ix.MinSeedHours, ProwlarrID: ix.ProwlarrID}
		if t, ok := ps.Paused[ix.ProwlarrID]; ok && ix.ProwlarrID != 0 {
			v.PausedUntil = t.Format(time.RFC3339)
		}
		indexers = append(indexers, v)
	}
	prowlarrStatus := prowlarrStatusView{Error: ps.Error}
	if !ps.At.IsZero() {
		prowlarrStatus.SyncedAt = ps.At.Format(time.RFC3339)
	}
	lastBackup := ""
	if t := s.st.LastBackup(); !t.IsZero() {
		lastBackup = t.Format(time.RFC3339)
	}
	writeJSON(w, settingsResponse{
		TMDBKey:        c.TMDBKey,
		TraktClientID:  c.TraktClientID,
		Indexers:       indexers,
		ProwlarrURL:    c.ProwlarrURL,
		ProwlarrAPIKey: c.ProwlarrAPIKey,
		Prowlarr:       prowlarrStatus,
		Quality: qualityView{
			Resolutions: nonNil(c.Quality.Resolutions), PreferCodecs: nonNil(c.Quality.PreferCodecs),
			MaxMovieGB: c.Quality.MaxMovieGB, MaxEpisodeGB: c.Quality.MaxEpisodeGB, MinSeeders: c.Quality.MinSeeders,
			PreferLanguages: nonNil(c.Quality.PreferLanguages), AvoidDubbed: c.Quality.AvoidDubbed,
			BlockedGroups: nonNil(c.Quality.BlockedGroups), AllowUnverified4K: c.Quality.AllowUnverified4K,
		},
		Profiles:           profileViews(c.Profiles),
		SeedRatio:          c.SeedRatio,
		SeedWhileInLibrary: c.SeedWhileInLibrary,
		SeedDays:           c.SeedDays,
		MinSeedHours:       c.MinSeedHours,
		MinFreeGB:          c.MinFreeGB,
		DownloadFolder:     downloadFolderView{c.MaxDownloadGB, c.WaitWhenDownloadsFull},
		Transfer: transferView{
			c.MaxDownloadKBps, c.MaxUploadKBps, c.AltDownloadKBps, c.AltUploadKBps, c.AltSchedule,
			c.MaxActiveDownloads, c.MaxActiveSeeds, c.MaxConnections,
		},
		NotifyURL:        c.NotifyURL,
		OnImportCommand:  c.OnImportCommand, // read-only: only the config file sets it
		OnImportURL:      c.OnImportURL,
		JellyfinURL:      c.JellyfinURL,
		JellyfinAPIKey:   c.JellyfinAPIKey,
		SeerrOrigins:     nonNil(c.SeerrOrigins),
		EpisodeNumbering: c.EpisodeNumbering,
		StrmURL:          c.StrmURL,
		Naming:           namingView(c.Naming.Or(config.DefaultNaming)),
		PasswordSet:      s.passwordSet(),
		JellyfinSignIn:   s.jellyfinSignIn(),
		OIDCIssuer:       oidcIssuer(c),
		OIDC: oidcView{
			Issuer: c.OIDC.Issuer, ClientID: c.OIDC.ClientID, ClientSecret: c.OIDC.ClientSecret,
			Users: nonNil(c.OIDC.Users), RedirectURL: c.OIDC.RedirectURL, Name: c.OIDC.Name,
			JellyfinNames: nameMatches(c.OIDC.JellyfinNames),
		},
		Subtitles: subtitleSettings{
			Languages: nonNil(c.Subtitles.Languages), OpenSubtitlesKey: c.Subtitles.OpenSubtitlesKey,
			OpenSubtitlesUser: c.Subtitles.OpenSubtitlesUser, OpenSubtitlesPassword: c.Subtitles.OpenSubtitlesPassword,
			SubdlKey: c.Subtitles.SubdlKey,
		},
		PasswordFrom: c.PasswordFrom(),
		Fixed: fixedView{
			BackupKeep:      c.BackupKeep,
			HistoryDays:     c.HistoryDays,
			LastBackup:      lastBackup,
			DataDir:         c.DataDir,
			DownloadDir:     c.DownloadDir,
			MoviesDir:       c.MoviesDir,
			TVDir:           c.TVDir,
			ListenPort:      c.ListenPort,
			VPNInterface:    c.VPNInterface,
			VPNFromEnv:      config.FromEnv("vpn_interface"),
			ConfigPath:      s.conf.Path(),
			RestartRequired: "Changes to these need an edit of the config file and a restart.",
		},
	})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// settingsRequest is what the settings page saves, and PUT /api/settings
// reads. Of what is a pointer or may be left out, nil leaves things as
// they are.
type settingsRequest struct {
	TMDBKey  string        `json:"tmdbKey"`
	Indexers []indexerView `json:"indexers"`
	Quality  qualityView   `json:"quality"`
	// nil leaves these as they are.
	TraktClientID *string             `json:"traktClientId"`
	ProwlarrURL   *string             `json:"prowlarrUrl"`
	ProwlarrKey   *string             `json:"prowlarrApiKey"`
	SeedRatio     *float64            `json:"seedRatio"`
	SeedInLibrary *bool               `json:"seedWhileInLibrary"`
	SeedDays      *float64            `json:"seedDays"`
	MinSeedHours  *float64            `json:"minSeedHours"`
	MinFreeGB     *float64            `json:"minFreeGB"`
	Folder        *downloadFolderView `json:"downloadFolder"`
	NotifyURL     *string             `json:"notifyURL"`
	OnImportURL   *string             `json:"onImportUrl"`
	JellyfinURL   *string             `json:"jellyfinUrl"`
	JellyfinKey   *string             `json:"jellyfinApiKey"`
	SeerrOrigins  *[]string           `json:"seerrOrigins"`
	Numbering     *string             `json:"episodeNumbering" ts:"EpisodeNumbering | null"`
	StrmURL       *string             `json:"strmUrl"`
	Naming        *namingView         `json:"naming"`
	Subtitles     *subtitleSettings   `json:"subtitles"`
	Transfer      *transferView       `json:"transfer"`
	// nil leaves the password as it is; "" removes it.
	Password *string `json:"password"`
	// nil leaves the OIDC sign-in as it is; an empty issuer and client
	// ID turn it off.
	OIDC *oidcView `json:"oidc"`
	// nil leaves the profiles as they are, but for the default one's
	// resolutions and sizes, which Quality then sets.
	Profiles []profileView `json:"profiles,omitempty"`
}

func (s *server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Profiles == nil && len(req.Quality.Resolutions) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("accept at least one resolution"))
		return
	}
	if req.Profiles != nil && len(req.Profiles) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("keep at least one quality profile"))
		return
	}
	// The password is checked first, so a save it fails changes nothing.
	if req.Password != nil {
		switch {
		case s.conf.Get().PasswordFrom() != "":
			writeError(w, http.StatusBadRequest, fmt.Errorf("%s sets the password; change it there", s.conf.Get().PasswordFrom()))
			return
		case *req.Password != "" && len([]rune(*req.Password)) < password.MinLength:
			writeError(w, http.StatusBadRequest, fmt.Errorf("the password needs at least %d characters", password.MinLength))
			return
		}
	}
	// So is the OIDC sign-in, which may ask its provider.
	var oidcOld, oidcNew config.OIDC
	var provider *oidc.Provider
	if req.OIDC != nil {
		var err error
		if oidcNew, provider, err = checkOIDC(*req.OIDC, s.conf.Get().OIDC); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	before := s.conf.Get()
	err := s.conf.Update(func(c *config.Settings) error {
		c.TMDBKey = req.TMDBKey
		old := c.Indexers
		c.Indexers = nil
		wasOn, oldKey := c.ProwlarrURL != "" && c.ProwlarrAPIKey != "", c.ProwlarrAPIKey
		if req.ProwlarrURL != nil {
			c.ProwlarrURL = *req.ProwlarrURL
		}
		if req.ProwlarrKey != nil {
			c.ProwlarrAPIKey = *req.ProwlarrKey
		}
		for _, ix := range req.Indexers {
			if ix.ProwlarrID != 0 {
				// One from Prowlarr: only its name, timeout and seeding rules
				// are the web UI's to change. One Prowlarr's sync removed
				// meanwhile is not brought back by an old page.
				i := slices.IndexFunc(old, func(o config.Indexer) bool { return o.ProwlarrID == ix.ProwlarrID })
				if i < 0 {
					continue
				}
				if strings.TrimSpace(ix.Name) == "" {
					return fmt.Errorf("an indexer from Prowlarr needs a name")
				}
				kept := old[i]
				kept.Name, kept.TimeoutSeconds, kept.SeedRatio, kept.MinSeedHours = ix.Name, ix.TimeoutSeconds, ix.SeedRatio, ix.MinSeedHours
				if kept.TimeoutSeconds < 0 {
					return fmt.Errorf("indexer %q: the timeout cannot be negative", ix.Name)
				}
				if ix.SeedRatio != nil && *ix.SeedRatio < 0 || ix.MinSeedHours != nil && *ix.MinSeedHours < 0 {
					return fmt.Errorf("indexer %q: the seed ratio and hours cannot be negative", ix.Name)
				}
				c.Indexers = append(c.Indexers, kept)
				continue
			}
			if ix.URL == "" {
				return fmt.Errorf("indexer %q has no URL", ix.Name)
			}
			if ix.TimeoutSeconds < 0 {
				return fmt.Errorf("indexer %q: the timeout cannot be negative", ix.Name)
			}
			if ix.SeedRatio != nil && *ix.SeedRatio < 0 || ix.MinSeedHours != nil && *ix.MinSeedHours < 0 {
				return fmt.Errorf("indexer %q: the seed ratio and hours cannot be negative", ix.Name)
			}
			c.Indexers = append(c.Indexers, config.Indexer{Name: ix.Name, URL: ix.URL, APIKey: ix.APIKey, TimeoutSeconds: ix.TimeoutSeconds, SeedRatio: ix.SeedRatio, MinSeedHours: ix.MinSeedHours})
		}
		if wasOn && (c.ProwlarrURL == "" || c.ProwlarrAPIKey == "") {
			// The connection was taken away: what came from Prowlarr stays,
			// as if added by hand, with the key it searched with.
			for i := range c.Indexers {
				if c.Indexers[i].ProwlarrID != 0 {
					c.Indexers[i].ProwlarrID, c.Indexers[i].APIKey = 0, oldKey
				}
			}
		}
		c.Quality = config.Quality{
			Resolutions: req.Quality.Resolutions, PreferCodecs: req.Quality.PreferCodecs,
			MaxMovieGB: req.Quality.MaxMovieGB, MaxEpisodeGB: req.Quality.MaxEpisodeGB, MinSeeders: req.Quality.MinSeeders,
			AvoidDubbed: req.Quality.AvoidDubbed, AllowUnverified4K: req.Quality.AllowUnverified4K,
		}
		for _, g := range req.Quality.BlockedGroups {
			if g = strings.TrimSpace(g); g != "" && !slices.ContainsFunc(c.Quality.BlockedGroups, func(b string) bool { return strings.EqualFold(b, g) }) {
				c.Quality.BlockedGroups = append(c.Quality.BlockedGroups, g)
			}
		}
		for _, l := range req.Quality.PreferLanguages {
			l = strings.ToLower(strings.TrimSpace(l))
			if l == "" || slices.Contains(c.Quality.PreferLanguages, l) {
				continue
			}
			if importer.LanguageCode(l) != l {
				return fmt.Errorf("%q is not a two-letter language code, such as sv", l)
			}
			c.Quality.PreferLanguages = append(c.Quality.PreferLanguages, l)
		}
		if req.Profiles != nil {
			c.Profiles = nil
			for _, p := range req.Profiles {
				c.Profiles = append(c.Profiles, config.Profile{
					ID: p.ID, Name: p.Name, Resolutions: p.Resolutions, MaxMovieGB: p.MaxMovieGB, MaxEpisodeGB: p.MaxEpisodeGB,
					MaxMovieMBPerMinute: p.MaxMovieMBPerMinute, MaxEpisodeMBPerMinute: p.MaxEpisodeMBPerMinute,
					UpgradeUntil: p.UpgradeUntil, UpgradeToBluRay: p.UpgradeToBluRay, UpgradeToHDR: p.UpgradeToHDR,
				})
			}
		} else if len(c.Profiles) > 0 {
			d := &c.Profiles[0]
			d.Resolutions, d.MaxMovieGB, d.MaxEpisodeGB = req.Quality.Resolutions, req.Quality.MaxMovieGB, req.Quality.MaxEpisodeGB
		}
		if req.SeedRatio != nil {
			c.SeedRatio = *req.SeedRatio
		}
		if req.SeedInLibrary != nil {
			c.SeedWhileInLibrary = *req.SeedInLibrary
		}
		if req.SeedDays != nil {
			c.SeedDays = *req.SeedDays
		}
		if req.MinSeedHours != nil {
			c.MinSeedHours = *req.MinSeedHours
		}
		if req.MinFreeGB != nil {
			c.MinFreeGB = *req.MinFreeGB
		}
		if f := req.Folder; f != nil {
			c.MaxDownloadGB, c.WaitWhenDownloadsFull = f.MaxGB, f.Wait
		}
		if req.NotifyURL != nil {
			c.NotifyURL = *req.NotifyURL
		}
		if req.OnImportURL != nil {
			u := strings.TrimSpace(*req.OnImportURL)
			if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
				return fmt.Errorf("the address to tell about imports must start with http:// or https://")
			}
			c.OnImportURL = u
		}
		if sub := req.Subtitles; sub != nil {
			var langs []string
			for _, l := range sub.Languages {
				l = strings.ToLower(strings.TrimSpace(l))
				if l == "" || slices.Contains(langs, l) {
					continue
				}
				if importer.LanguageCode(l) != l {
					return fmt.Errorf("%q is not a two-letter language code, such as sv or en", l)
				}
				langs = append(langs, l)
			}
			c.Subtitles = config.Subtitles{
				Languages: langs, OpenSubtitlesKey: strings.TrimSpace(sub.OpenSubtitlesKey),
				OpenSubtitlesUser: strings.TrimSpace(sub.OpenSubtitlesUser), OpenSubtitlesPassword: sub.OpenSubtitlesPassword,
				SubdlKey: strings.TrimSpace(sub.SubdlKey),
			}
		}
		if n := req.Naming; n != nil {
			c.Naming = config.Naming(*n)
		}
		if req.Numbering != nil {
			c.EpisodeNumbering = *req.Numbering
		}
		if req.JellyfinKey != nil {
			c.JellyfinAPIKey = strings.TrimSpace(*req.JellyfinKey)
		}
		if req.StrmURL != nil {
			// Checked, and trimmed of a trailing /, with the rest of the config.
			c.StrmURL = *req.StrmURL
		}
		if req.JellyfinURL != nil {
			u := strings.TrimRight(strings.TrimSpace(*req.JellyfinURL), "/")
			if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
				return fmt.Errorf("the Jellyfin address must start with http:// or https://")
			}
			c.JellyfinURL = u
		}
		if (c.JellyfinURL == "" || c.JellyfinAPIKey == "") && s.jellyfinSignIn() {
			return errors.New("people sign in with Jellyfin, which needs its address and API key: turn that off under Login first")
		}
		if req.SeerrOrigins != nil {
			c.SeerrOrigins = nil
			for _, o := range *req.SeerrOrigins {
				if o = strings.TrimSpace(o); o != "" {
					c.SeerrOrigins = append(c.SeerrOrigins, o)
				}
			}
		}
		if req.TraktClientID != nil {
			c.TraktClientID = strings.TrimSpace(*req.TraktClientID)
		}
		if t := req.Transfer; t != nil {
			c.MaxDownloadKBps, c.MaxUploadKBps = t.MaxDownloadKBps, t.MaxUploadKBps
			c.AltDownloadKBps, c.AltUploadKBps, c.AltSchedule = t.AltDownloadKBps, t.AltUploadKBps, strings.TrimSpace(t.AltSchedule)
			c.MaxActiveDownloads, c.MaxActiveSeeds, c.MaxConnections = t.MaxActiveDownloads, t.MaxActiveSeeds, t.MaxConnections
		}
		if req.OIDC != nil {
			oidcOld, c.OIDC = c.OIDC, oidcNew
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// Before the password, whose change signs this browser in afresh.
	if req.OIDC != nil {
		s.oidcSaved(w, r, oidcOld, oidcNew, provider)
	}
	if req.Password != nil {
		// Kept as a hash in the database, apart from the settings.
		if err := s.setPassword(*req.Password); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if *req.Password == "" {
			s.run.Warnf("the web UI's password was removed: anyone who reaches it by a local name can use it")
		} else {
			s.run.Logf("the web UI's password was changed")
			// The change signed out every browser; this one stays in.
			if err := s.startWebSession(w, r, store.PasswordSession); err != nil {
				s.run.Warnf("could not keep this browser signed in: %v", err)
			}
		}
	}
	s.run.Logf("settings saved")
	if now := s.conf.Get(); now.ProwlarrURL != before.ProwlarrURL || now.ProwlarrAPIKey != before.ProwlarrAPIKey {
		// At once, so that the page that reloads shows the indexers; a
		// failure is not the save's, and shows in Settings and the log.
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		s.prowlarr.Sync(ctx)
		cancel()
	}
	s.run.Wake()
	go art.Fill(context.Background(), s.conf.Get, s.st, s.run.Warnf)
	w.WriteHeader(http.StatusNoContent)
}

// testResult is whether an indexer or notification address works, and if
// not, why.
type testResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func (s *server) testIndexer(w http.ResponseWriter, r *http.Request) {
	var ix indexerView
	if !readJSON(w, r, &ix) {
		return
	}
	// As long as the indexer may take, which behind FlareSolverr is long.
	test := config.Indexer{Name: ix.Name, URL: ix.URL, APIKey: ix.APIKey, TimeoutSeconds: ix.TimeoutSeconds}
	ctx, cancel := context.WithTimeout(r.Context(), test.Timeout()+5*time.Second)
	defer cancel()
	if err := torznab.Test(ctx, test); err != nil {
		writeJSON(w, testResult{Error: err.Error()})
		return
	}
	writeJSON(w, testResult{OK: true})
}

// prowlarrTestRequest is a Prowlarr address and API key to check.
type prowlarrTestRequest struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

// prowlarrTestResult says whether Prowlarr answered, and how many of its
// indexers unified would use.
type prowlarrTestResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Enabled torrent indexers.
	Indexers int `json:"indexers"`
}

func (s *server) testProwlarr(w http.ResponseWriter, r *http.Request) {
	var req prowlarrTestRequest
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	ixs, err := prowlarr.New(req.URL, req.APIKey).Indexers(ctx)
	if err != nil {
		writeJSON(w, prowlarrTestResult{Error: err.Error()})
		return
	}
	n := 0
	for _, ix := range ixs {
		if ix.Enable && ix.Torrent() {
			n++
		}
	}
	writeJSON(w, prowlarrTestResult{OK: true, Indexers: n})
}

// prowlarrSyncResult is what a sync with Prowlarr did.
type prowlarrSyncResult struct {
	// Why it failed; empty: it worked.
	Error   string   `json:"error,omitempty"`
	Added   []string `json:"added"`
	Linked  []string `json:"linked"`
	Removed []string `json:"removed"`
}

// syncProwlarr syncs the indexers with the Prowlarr connection that is saved.
func (s *server) syncProwlarr(w http.ResponseWriter, r *http.Request) {
	if c := s.conf.Get(); c.ProwlarrURL == "" || c.ProwlarrAPIKey == "" {
		writeError(w, http.StatusBadRequest, errors.New("save Prowlarr's address and API key first"))
		return
	}
	res, err := s.prowlarr.Sync(r.Context())
	if err != nil {
		writeJSON(w, prowlarrSyncResult{Error: err.Error(), Added: []string{}, Linked: []string{}, Removed: []string{}})
		return
	}
	writeJSON(w, prowlarrSyncResult{Added: nonNil(res.Added), Linked: nonNil(res.Linked), Removed: nonNil(res.Removed)})
}

// notifyTestRequest is the address to send a test notification to.
type notifyTestRequest struct {
	URL string `json:"url"`
}

func (s *server) testNotify(w http.ResponseWriter, r *http.Request) {
	var req notifyTestRequest
	if !readJSON(w, r, &req) {
		return
	}
	if err := notify.Send(r.Context(), req.URL, "unified", "Notifications work."); err != nil {
		writeJSON(w, testResult{Error: err.Error()})
		return
	}
	writeJSON(w, testResult{OK: true})
}

// jellyfinSignInRequest turns signing in with Jellyfin accounts on or off.
type jellyfinSignInRequest struct {
	On bool `json:"on"`
}

// putJellyfinSignIn turns signing in with Jellyfin accounts on or off.
func (s *server) putJellyfinSignIn(w http.ResponseWriter, r *http.Request) {
	var req jellyfinSignInRequest
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.setJellyfinSignIn(req.On); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.On {
		s.run.Logf("the web UI now signs in with Jellyfin accounts: its admins get everything, everyone else what members may")
	} else {
		s.run.Logf("the web UI no longer signs in with Jellyfin accounts")
	}
	w.WriteHeader(http.StatusNoContent)
}

// signedInAs is who a browser is signed in to the web UI as: with Jellyfin,
// or OIDC; "" with the password or none.
func (s *server) signedInAs(r *http.Request) string {
	if s.jellyfinSignIn() {
		if c, err := r.Cookie(seerrCookie); err == nil {
			if u, err := s.st.SessionUser(c.Value); err == nil {
				return u.Name
			}
		}
		return ""
	}
	if name := s.webUser(r); name != store.PasswordSession {
		return name
	}
	return ""
}

// oidcIssuer is the provider the web UI signs in with, "" without OIDC.
func oidcIssuer(c *config.Config) string {
	if c.OIDC.Enabled() {
		return c.OIDC.Issuer
	}
	return ""
}

type subtitleSettings struct {
	Languages             []string `json:"languages"`
	OpenSubtitlesKey      string   `json:"openSubtitlesKey"`
	OpenSubtitlesUser     string   `json:"openSubtitlesUser"`
	OpenSubtitlesPassword string   `json:"openSubtitlesPassword"`
	SubdlKey              string   `json:"subdlKey"`
}

// jellyfinTestRequest is a Jellyfin address and API key to check.
type jellyfinTestRequest struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

// testJellyfin checks a Jellyfin address and API key, as entered in the
// settings, and says where Jellyfin has unified's folders.
func (s *server) testJellyfin(w http.ResponseWriter, r *http.Request) {
	var req jellyfinTestRequest
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.URL) == "" || strings.TrimSpace(req.APIKey) == "" {
		writeError(w, http.StatusBadRequest, errors.New("enter the Jellyfin address and an API key"))
		return
	}
	writeJSON(w, jellysync.Check(s.conf.Get(), strings.TrimRight(strings.TrimSpace(req.URL), "/"), strings.TrimSpace(req.APIKey)))
}

// downloadFolderView is the limit on the download folder, for a download
// folder on its own disk.
type downloadFolderView struct {
	MaxGB float64 `json:"maxGB"` // 0 is no limit
	// Let new downloads wait for room rather than stop seeding early.
	Wait bool `json:"wait"`
}

// namingView is how library folders and files are named; see config.Naming.
type namingView struct {
	ShowFolder   string `json:"showFolder"`
	SeasonFolder string `json:"seasonFolder"`
	EpisodeFile  string `json:"episodeFile"`
	MovieFolder  string `json:"movieFolder"`
	MovieFile    string `json:"movieFile"`
}

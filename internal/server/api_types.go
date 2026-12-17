package server

import (
	"unified/internal/disk"
	"unified/internal/jellyfin"
	"unified/internal/jellysync"
	"unified/internal/library"
	"unified/internal/runner"
	"unified/internal/space"
	"unified/internal/store"
	"unified/internal/subfinder"
	"unified/internal/subtitles"
	"unified/internal/tmdb"
	"unified/internal/tsgen"
)

//go:generate go run ../../cmd/apitypes -root ../.. -o ../../ui/src/api.gen.ts

// APITypes lists the TypeScript types of the web UI's API, which
// ui/src/api.gen.ts is generated from (go generate ./internal/server): what
// the handlers answer with, and what they read from request bodies. It names
// the Go types, so a field renamed or retyped there changes the file, which
// CI checks is committed. A struct not listed is written where it is used.
//
// The names are those the UI uses. The Seerr API (seerr.go) is for apps, not
// the web UI, and is not here but for the user the sign-in page reads.
func APITypes() []tsgen.Def {
	return []tsgen.Def{
		// Strings of a few, which the Go code keeps in constants.
		tsgen.Union("Kind", "movie", "show"),
		tsgen.Union("ItemState", store.Ignored, store.Wanted, store.Downloading, store.Imported),
		tsgen.Union("ReleaseIndexerState", "searching", "answered", "failed", "skipped"),
		tsgen.Union("ReleasesEventKind", "start", "indexer", "end"),
		tsgen.Union("SearchState", "queued", "searching", "notFound"),
		tsgen.Union("HistoryEventKind", store.EventAdded, store.EventScanned, store.EventGrabbed, store.EventImported,
			store.EventFailed, store.EventCancelled, store.EventDeleted, store.EventRemoved, store.EventSeeded,
			store.EventSubtitle, store.EventWithdrawn, store.EventIndexer),
		tsgen.Union("ListKind", store.TraktWatchlist, store.TraktList, store.TMDBList),
		tsgen.Union("ListWant", store.WantAll, store.WantFirst, store.WantNone),
		tsgen.Union("BrowseList", tmdb.Trending, tmdb.Popular, tmdb.TopRated, tmdb.Upcoming),
		tsgen.Union("EpisodeNumbering", "tmdb", "tvdb"),
		tsgen.Union("SignedInVia", viaJellyfin, viaPassword, viaOIDC, viaNone),

		// Who is signed in, and what unified is doing.
		tsgen.Of[meView]("Me"),
		tsgen.Of[space.Use]("Space"),
		tsgen.Of[statusResponse]("StatusResponse"),
		tsgen.Of[runner.Status]("Status"),
		tsgen.Of[runner.Progress]("Progress"),
		tsgen.Of[runner.DiskStatus]("DiskStatus"),
		tsgen.Of[disk.Volume]("Volume"),
		tsgen.Of[runner.SearchStatus]("SearchStatus"),
		tsgen.Of[runner.SearchView]("SearchView"),
		tsgen.Of[runner.LimitStatus]("LimitStatus"),
		tsgen.Of[runner.TransferStatus]("TransferTotals"),
		tsgen.Of[downloadView]("DownloadView"),

		// The library.
		tsgen.Of[mediaView]("MediaSummary"),
		tsgen.Of[yoursView]("Yours"),
		tsgen.Of[requesterView]("Requester"),
		tsgen.Of[libraryItem]("LibraryEntry"),
		tsgen.Of[mediaDetail]("MediaDetail"),
		tsgen.Of[seasonView]("SeasonView"),
		tsgen.Of[itemView]("Item"),
		tsgen.Of[runner.ItemSearch]("ItemSearch"),
		tsgen.Of[addedResponse]("Added"),
		tsgen.Of[withdrawnView]("Withdrawn"),
		tsgen.Of[upgradedResponse]("Upgraded"),
		tsgen.RequestOf[addMediaRequest]("AddMediaRequest"),
		tsgen.RequestOf[setProfileRequest]("SetProfileRequest"),
		tsgen.RequestOf[wantRequest]("WantRequest"),

		// Subtitles.
		tsgen.Of[subtitleView]("Subtitles"),
		tsgen.Of[subtitles.Track]("SubtitleTrack"),
		tsgen.Of[subtitles.Result]("SubtitleResult"),
		tsgen.Of[itemSubtitlesView]("ItemSubtitles"),
		tsgen.Of[subtitleSearch]("SubtitleSearch"),
		tsgen.Of[savedSubtitle]("SavedSubtitle"),
		tsgen.Of[foundSubtitles]("FoundSubtitles"),
		tsgen.Of[subfinder.Job]("SubtitleJob"),
		tsgen.Of[subtitleJobStart]("SubtitleJobStart"),
		tsgen.Of[subtitleJobResponse]("SubtitleJobResponse"),

		// Finding movies and shows, and what happened.
		tsgen.Of[resultView]("FindResult"),
		tsgen.Of[discoverResponse]("DiscoverResponse"),
		tsgen.Of[frontStory]("FrontStory"),
		tsgen.Of[calendarShow]("CalendarShow"),
		tsgen.Of[calendarEpisode]("CalendarEpisode"),
		tsgen.Of[calendarResponse]("CalendarResponse"),
		tsgen.Of[eventView]("HistoryEvent"),
		tsgen.Of[historyResponse]("HistoryResponse"),

		// Downloads and releases.
		tsgen.Of[streamFile]("StreamFile"),
		tsgen.Of[streamView]("StreamFiles"),
		tsgen.Of[blockView]("BlockEntry"),
		tsgen.RequestOf[unblockRequest]("UnblockRequest"),
		tsgen.Of[candidateView]("Candidate"),
		tsgen.Of[releaseIndexer]("ReleaseIndexer"),
		tsgen.Of[releasesEvent]("ReleasesEvent"),
		tsgen.RequestOf[grabRequest]("GrabRequest"),

		// Scanning the folders, and lists.
		tsgen.Of[library.ScanMatch]("ScanMatch"),
		tsgen.Of[library.ScanEntry]("ScanEntry"),
		tsgen.Of[scanResponse]("ScanResponse"),
		tsgen.RequestOf[library.ScanChoice]("ScanChoice"),
		tsgen.RequestOf[scanImportRequest]("ScanImportRequest"),
		tsgen.Of[library.ScanResult]("ScanResult"),
		tsgen.Of[store.List]("WatchList"),
		tsgen.Of[listsResponse]("ListsResponse"),
		tsgen.RequestOf[addListRequest]("AddListRequest"),
		tsgen.Of[syncResult]("SyncResult"),

		// Settings, people and storage.
		tsgen.Of[settingsResponse]("Settings"),
		tsgen.Of[fixedView]("FixedSettings"),
		tsgen.RequestOf[settingsRequest]("SettingsUpdate"),
		tsgen.Of[indexerView]("Indexer"),
		tsgen.Of[profileView]("Profile"),
		tsgen.Of[qualityView]("Quality"),
		tsgen.Of[transferView]("Transfer"),
		tsgen.Of[downloadFolderView]("DownloadFolder"),
		tsgen.Of[namingView]("Naming"),
		tsgen.Of[subtitleSettings]("SubtitleSettings"),
		tsgen.Of[oidcView]("OIDCSettings"),
		tsgen.Of[nameMatch]("NameMatch"),
		tsgen.Of[userView]("RequestUser"),
		tsgen.RequestOf[store.Limits]("UserLimits"),
		tsgen.Of[folderView]("FolderUsage"),
		tsgen.Of[storageReport]("StorageReport"),
		tsgen.Of[testResult]("TestResult"),
		tsgen.RequestOf[notifyTestRequest]("NotifyTestRequest"),
		tsgen.RequestOf[jellyfinSignInRequest]("JellyfinSignInRequest"),
		tsgen.RequestOf[jellyfinTestRequest]("JellyfinTestRequest"),
		tsgen.Of[jellysync.CheckResult]("JellyfinCheck"),
		tsgen.RequestOf[prowlarrTestRequest]("ProwlarrTestRequest"),
		tsgen.Of[prowlarrTestResult]("ProwlarrCheck"),
		tsgen.Of[prowlarrSyncResult]("ProwlarrSync"),
		tsgen.Of[prowlarrStatusView]("ProwlarrStatus"),

		// The sign-in page, which the app's API only tells whether someone
		// is signed in; the rest is the Seerr API's, for the user it shows.
		tsgen.Of[signInOptionsView]("SignInOptions"),
		tsgen.Of[jellyfin.PublicUser]("Person"),
		tsgen.Of[seerrUser]("SeerrUser"),
	}
}

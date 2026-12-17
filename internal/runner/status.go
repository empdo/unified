package runner

// What the web UI shows of the runner: downloads in progress, seeds, the
// queue, searches, disk and transfer totals.

import (
	"maps"
	"sort"
	"time"

	"unified/internal/disk"
	"unified/internal/engine"
	"unified/internal/store"
)

// Progress is a snapshot of one active download, for the web UI.
type Progress struct {
	ID      int64   `json:"id"`
	MediaID int64   `json:"mediaId"`
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	HasInfo bool    `json:"hasInfo"` // false while fetching metadata
	Percent float64 `json:"percent"`
	Done    int64   `json:"done"`
	Total   int64   `json:"total"`
	Peers   int     `json:"peers"`
	Rate    float64 `json:"rate"` // bytes per second
	UpRate  float64 `json:"upRate"`
	// Bytes uploaded over all runs, and that as a multiple of the size.
	Uploaded int64   `json:"uploaded"`
	Ratio    float64 `json:"ratio"`
	// Peer connections over uTP and TCP.
	UTP int `json:"utp"`
	TCP int `json:"tcp"`
	// Connected peers with the whole torrent, peers known of, and the
	// largest share of the torrent (0 to 1) any connected peer has.
	Seeders int     `json:"seeders"`
	Known   int     `json:"known"`
	Best    float64 `json:"best"`
	// When it started, to tell a slow start from a stuck one, and when it
	// is given up on unless it makes progress.
	Started   time.Time `json:"started,omitzero"`
	GivesUpAt time.Time `json:"givesUpAt,omitzero"`
	// Waiting for a slot: a queued download's place in line (from 1), or a
	// seed that waits to seed.
	Position int  `json:"position,omitempty"`
	Paused   bool `json:"paused,omitempty"`
}

// TransferStatus is how much torrent data has been moved, and how fast it
// moves now.
type TransferStatus struct {
	// Over all runs, and since unified started.
	Downloaded        int64 `json:"downloaded"`
	Uploaded          int64 `json:"uploaded"`
	SessionDownloaded int64 `json:"sessionDownloaded"`
	SessionUploaded   int64 `json:"sessionUploaded"`
	// Bytes per second, over all torrents.
	DownRate float64 `json:"downRate"`
	UpRate   float64 `json:"upRate"`
}

// ItemSearch is where the search for a wanted item stands.
type ItemSearch struct {
	State string    `json:"state" ts:"SearchState"` // queued, searching or notFound
	At    time.Time `json:"at"`
	Note  string    `json:"note,omitempty"` // why nothing was grabbed
}

// SearchView is a search in progress, for the web UI.
type SearchView struct {
	MediaID int64  `json:"mediaId"`
	Label   string `json:"label"` // "Severance S02E03"
}

// SearchStatus is what is being searched for, and how many items wait.
type SearchStatus struct {
	Current *SearchView `json:"current"`
	Queued  int         `json:"queued"`
}

// Status is what the web UI shows about the runner.
type Status struct {
	Active  []Progress `json:"active"`
	Seeding []Progress `json:"seeding"`
	Log     []string   `json:"log"` // newest first
	VPN     string     `json:"vpn"`
	VPNErr  string     `json:"vpnError"`
	// The database's error while it fails, as when its disk is full; the
	// loop goes on and tries again.
	DBErr    string         `json:"dbError"`
	Disk     DiskStatus     `json:"disk"`
	Search   SearchStatus   `json:"search"`
	Queued   []Progress     `json:"queued"` // downloads waiting for a slot, in order
	Limits   LimitStatus    `json:"limits"`
	Transfer TransferStatus `json:"transfer"`
}

// DiskStatus is the free space for downloads and the library.
type DiskStatus struct {
	Volumes []disk.Volume `json:"volumes"`
	// Free space for downloads once the active ones have finished.
	Available uint64 `json:"available"`
	// The space kept free; 0 when not checked.
	MinFree uint64 `json:"minFree"`
	// Low is set while new downloads are held back for lack of space.
	Low bool `json:"low"`
	// With a limit on the download folder: the limit, and what it holds.
	DownloadLimit uint64 `json:"downloadLimit,omitempty"`
	DownloadUsed  uint64 `json:"downloadUsed,omitempty"`
	Error         string `json:"error,omitempty"`
}

func (r *Runner) Snapshot() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	queued := 0
	for _, s := range r.searches {
		if s.State == "queued" {
			queued++
		}
	}
	lines := make([]string, len(r.lines))
	for i, l := range r.lines {
		lines[len(lines)-1-i] = l
	}
	// The lists are empty, not nil, for the JSON, which has no null for
	// them; so are the disks' before the first look at them.
	dsk := r.disk
	if dsk.Volumes == nil {
		dsk.Volumes = []disk.Volume{}
	}
	return Status{
		Active: append([]Progress{}, r.snapshot...), Seeding: append([]Progress{}, r.seeds...),
		Queued: append([]Progress{}, r.queued...), Limits: r.limits,
		Log: lines, VPN: r.vpn, VPNErr: r.vpnErr, DBErr: r.dbErr, Disk: dsk,
		Search: SearchStatus{Current: r.searching, Queued: queued}, Transfer: r.transfer,
	}
}

// Searches returns where the searches for wanted items stand, by item.
func (r *Runner) Searches() map[int64]ItemSearch {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.searches)
}

// setSearch records where the search for some items stands; an empty state
// forgets them.
func (r *Runner) setSearch(items []store.Item, state, note string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, it := range items {
		if state == "" {
			delete(r.searches, it.ID)
		} else {
			r.searches[it.ID] = ItemSearch{State: state, At: time.Now(), Note: note}
		}
	}
}

// measureTransfer updates the totals and rates of data moved, and saves
// them every saveInterval.
func (r *Runner) measureTransfer() {
	if r.eng == nil {
		return
	}
	down, up := r.eng.Totals()
	now := time.Now()
	r.mu.Lock()
	t := r.transfer
	if el := now.Sub(r.measuredAt).Seconds(); !r.measuredAt.IsZero() && el > 0 {
		t.DownRate = float64(down-r.measured[0]) / el
		t.UpRate = float64(up-r.measured[1]) / el
	}
	t.SessionDownloaded, t.SessionUploaded = down, up
	t.Downloaded, t.Uploaded = r.before[0]+down, r.before[1]+up
	r.transfer = t
	r.mu.Unlock()
	r.measured, r.measuredAt = [2]int64{down, up}, now
	if r.savedAt.IsZero() {
		r.savedAt = now
	} else if now.Sub(r.savedAt) >= saveInterval {
		r.saveTransfers()
	}
}

// saveTransfers saves the totals of data moved, and what each download in
// the client has moved.
func (r *Runner) saveTransfers() {
	if r.eng == nil {
		return
	}
	down, up := r.eng.Totals()
	// A write every saveInterval, also when nothing moved: it tells soon
	// when the database fails, and when it works again.
	if err := r.st.AddCounters(map[string]int64{
		store.TotalDownloaded: down - r.saved[0],
		store.TotalUploaded:   up - r.saved[1],
	}); err != nil {
		r.dbFailed(kindTotals, err)
		r.savedAt = time.Now() // tried again after another saveInterval
		return
	}
	r.dbOK(kindTotals)
	r.saved, r.savedAt = [2]int64{down, up}, time.Now()
	for _, a := range r.active {
		r.saveDownload(a)
	}
	for _, a := range r.seeding {
		r.saveDownload(a)
	}
}

func (r *Runner) saveDownload(a *activeDownload) {
	down, up := a.transferred()
	if err := r.st.SetTransferred(a.dl.ID, down, up); err != nil {
		r.warnThrottled("transferred", "[%d] could not save what it transferred: %v", a.dl.ID, err)
	}
}

func (r *Runner) publish() {
	var ps []Progress
	now := time.Now()
	for _, a := range r.active {
		p := Progress{
			ID: a.dl.ID, MediaID: a.mediaID, Name: a.dl.Name,
			Status: engine.Status(a.t, a.skip), Peers: a.t.Stats().ActivePeers,
		}
		if a.importing {
			p.Status = "importing"
		}
		p.UTP, p.TCP, _ = engine.Conns(a.t)
		p.Seeders, p.Known, p.Best = engine.Swarm(a.t)
		p.Started = a.added
		p.UpRate = a.measureUpload(now)
		if engine.HasInfo(a.t) {
			p.GivesUpAt, _ = giveUpAt(a.progress, a.seedSeen, a.lastDone)
		}
		if engine.HasInfo(a.t) {
			p.Done, p.Total = a.bytes()
		}
		if p.Total > 0 {
			p.HasInfo = true
			p.Percent = float64(p.Done) / float64(p.Total) * 100
			if el := now.Sub(a.rateAt).Seconds(); el >= 2 {
				if !a.rateAt.IsZero() {
					a.rate = float64(p.Done-a.rateDone) / el
				}
				a.rateDone, a.rateAt = p.Done, now
			}
			p.Rate = a.rate
		}
		ps = append(ps, p)
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].ID < ps[j].ID })

	var queued []Progress
	for i, q := range r.queue {
		queued = append(queued, Progress{
			ID: q.dl.ID, MediaID: q.mediaID, Name: q.dl.Name, Status: "queued", Total: q.size, Position: i + 1,
		})
	}

	var seeds []Progress
	for _, a := range r.seeding {
		_, up := a.transferred()
		p := Progress{
			ID: a.dl.ID, MediaID: a.mediaID, Name: a.dl.Name, Status: engine.Status(a.t, a.skip),
			HasInfo: engine.HasInfo(a.t), Percent: 100, Peers: a.t.Stats().ActivePeers,
			Uploaded: up, Ratio: a.ratio(), Paused: a.paused, UpRate: a.measureUpload(now),
		}
		if p.HasInfo {
			_, p.Total = a.bytes()
			p.Done = p.Total
		}
		p.UTP, p.TCP, _ = engine.Conns(a.t)
		seeds = append(seeds, p)
	}
	sort.Slice(seeds, func(i, j int) bool { return seeds[i].ID < seeds[j].ID })

	r.mu.Lock()
	r.snapshot, r.queued, r.seeds = ps, queued, seeds
	r.mu.Unlock()
}

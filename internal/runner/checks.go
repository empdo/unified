package runner

// Checks before downloading: free space, the VPN, and whether a release
// fits.

import (
	"fmt"
	"time"

	"unified/internal/disk"
	"unified/internal/engine"
)

// available is the free space for downloads, less what the active and
// queued downloads still need.
func (r *Runner) available() (uint64, error) {
	free, err := disk.Free(r.cfg().DownloadDir)
	if err != nil {
		return 0, err
	}
	for _, a := range r.active {
		if engine.HasInfo(a.t) {
			done, total := a.bytes()
			free -= min(free, uint64(max(total-done, 0)))
		}
	}
	for _, q := range r.queue {
		free -= min(free, uint64(max(q.size, 0)))
	}
	return free, nil
}

// minFree is the space to keep free for downloads, 0 when not checked.
func (r *Runner) minFree() uint64 { return uint64(r.cfg().MinFreeGB * (1 << 30)) }

// checkDisk updates the disk status, logging and notifying when space runs
// low or recovers, and reports whether new downloads may start.
func (r *Runner) checkDisk() bool {
	c := r.cfg()
	d := DiskStatus{
		Volumes: disk.Volumes([]disk.Dir{
			{Label: "Downloads", Path: c.DownloadDir},
			{Label: "Movies", Path: c.MoviesDir},
			{Label: "TV", Path: c.TVDir},
		}),
		MinFree: r.minFree(),
	}
	if limit := r.downloadLimit(); limit > 0 {
		d.DownloadLimit, d.DownloadUsed = limit, r.downloadFolderUsed()
	}
	avail, err := r.available()
	if err != nil {
		d.Error = err.Error()
	}
	d.Available = avail
	d.Low = err == nil && d.MinFree > 0 && avail < d.MinFree

	r.mu.Lock()
	changed := d.Low != r.disk.Low
	r.disk = d
	r.mu.Unlock()
	if changed && d.Low {
		msg := fmt.Sprintf("Only %s free for downloads, less than the %s to keep free. Nothing new is downloaded until there is more space.",
			engine.Size(int64(avail)), engine.Size(int64(d.MinFree)))
		r.Warnf("%s", msg)
		r.notify("Low on disk space", msg)
	} else if changed {
		r.Logf("enough free space again (%s), downloads resume", engine.Size(int64(avail)))
	}
	return !d.Low
}

// checkVPN updates the VPN status, logging changes, and reports whether
// torrents can run. While the VPN is down they are paused: nothing new is
// grabbed and the dead/stalled timers are held.
func (r *Runner) checkVPN() bool {
	_, err := r.eng.VPN()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	r.mu.Lock()
	changed := msg != r.vpnErr
	r.vpnErr = msg
	r.mu.Unlock()
	if changed && err != nil {
		r.Warnf("VPN down, torrents paused: %v", err)
		r.notify("VPN down", fmt.Sprintf("Torrents are paused until it is back: %v", err))
	} else if changed {
		r.Logf("VPN is back up, torrents resumed")
		r.notify("VPN back up", "Torrents resumed.")
	}
	if err != nil {
		now := time.Now()
		for _, a := range r.active {
			a.added, a.progress, a.seedSeen = now, now, now
		}
	}
	return err == nil
}

// fits reports whether a download of size bytes leaves the space to keep
// free, and fits within the download folder's limit, making room there
// when it can; if not, it says why. Unknown sizes and space are given the
// benefit of the doubt.
func (r *Runner) fits(size int64) (bool, string) {
	if size <= 0 {
		return true, ""
	}
	if minFree := r.minFree(); minFree > 0 {
		avail, err := r.available()
		if err == nil && (avail < minFree || avail-minFree < uint64(size)) {
			return false, "free"
		}
	}
	if !r.fitsDownloadFolder(uint64(size)) {
		return false, "folder"
	}
	return true, ""
}

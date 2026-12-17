package server

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"unified/internal/config"
	"unified/internal/disk"
	"unified/internal/runner"
)

// How much space the folders take, and what the process itself is using.

// Storage.

type folderView struct {
	Label string `json:"label"`
	Path  string `json:"path"`
	disk.Folder
	// The filesystem the folder is on, and the other folders on it.
	Free       uint64   `json:"free"`
	Total      uint64   `json:"total"`
	SameDiskAs []string `json:"sameDiskAs"`
	Error      string   `json:"error,omitempty"`
}

// storageReport is the answer of GET /api/storage.
type storageReport struct {
	Folders    []folderView      `json:"folders"`
	Disk       runner.DiskStatus `json:"disk"`
	MeasuredAt time.Time         `json:"measuredAt"`
}

// storageCache is how long a storage report is reused.
const storageCache = 30 * time.Second

// storage reports what each of the download, movie and TV folders takes,
// with their largest entries, and the free space on their disks.
func (s *server) storage(w http.ResponseWriter, r *http.Request) {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	if time.Since(s.storageAt) > storageCache || r.URL.Query().Has("fresh") {
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		folders, err := measureFolders(ctx, s.conf.Get())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		s.storageAt, s.storageLast = time.Now(), folders
	}
	writeJSON(w, storageReport{Folders: s.storageLast, Disk: s.run.Snapshot().Disk, MeasuredAt: s.storageAt})
}

func measureFolders(ctx context.Context, c *config.Config) ([]folderView, error) {
	dirs := []disk.Dir{{Label: "Downloads", Path: c.DownloadDir}, {Label: "Movies", Path: c.MoviesDir}, {Label: "TV", Path: c.TVDir}}
	volumes := disk.Volumes(dirs)
	var out []folderView
	for _, d := range dirs {
		f := folderView{Label: d.Label, Path: d.Path, SameDiskAs: []string{}}
		for _, v := range volumes {
			if slices.Contains(v.Labels, d.Label) {
				f.Free, f.Total, f.Error = v.Free, v.Total, v.Error
				for _, l := range v.Labels {
					if l != d.Label {
						f.SameDiskAs = append(f.SameDiskAs, l)
					}
				}
			}
		}
		folder, err := disk.Measure(ctx, d.Path)
		if ctx.Err() != nil {
			return nil, fmt.Errorf("measuring %s took too long", d.Path)
		}
		if err != nil && f.Error == "" {
			f.Error = err.Error()
		}
		f.Folder = folder
		f.Entries = f.Entries[:min(len(f.Entries), 100)]
		out = append(out, f)
	}
	return out, nil
}

// debugPeers is the torrent client's own report on every torrent and peer,
// as plain text: for telling a dead swarm from a problem in unified.
func (s *server) debugPeers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, `Each peer's "flags: A:B:C" (on its reqq line):
  A is us:   i = we want data from them, c = we choke them
  B is how:  U = uTP (else TCP), E/e = encrypted
  C is them: i = they want data from us, c = they choke us, so they send nothing
"last helpful" is when they last sent us useful data.

`)
	s.run.Engine().WriteStatus(w)
}

// debugMemory tells where unified's memory goes: the Go heap, the process
// as the kernel counts it (anonymous memory, and files mapped such as the
// program itself), and the container's file cache, which docker stats
// partly counts though the kernel frees it when memory runs short.
func (s *server) debugMemory(w http.ResponseWriter, r *http.Request) {
	const mb = 1 << 20
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	st := s.run.Snapshot()
	peers := 0
	for _, p := range slices.Concat(st.Active, st.Seeding) {
		peers += p.Peers
	}
	limit := debug.SetMemoryLimit(-1)
	if limit == math.MaxInt64 {
		limit = 0
	}
	out := map[string]any{
		"goHeapInUseMB":       ms.HeapInuse / mb,
		"goHeapIdleMB":        (ms.HeapIdle - ms.HeapReleased) / mb,
		"goStacksMB":          ms.StackInuse / mb,
		"goTotalFromOSMB":     ms.Sys / mb,
		"goMemoryLimitMB":     limit / mb,
		"goroutines":          runtime.NumGoroutine(),
		"torrentsDownloading": len(st.Active),
		"torrentsSeeding":     len(st.Seeding),
		"peerConnections":     peers,
	}
	// Linux only; elsewhere these are left out.
	if b, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			if kb, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64); err == nil {
				switch k {
				case "VmRSS":
					out["processRSSMB"] = kb / 1024
				case "RssAnon":
					out["processAnonMB"] = kb / 1024
				case "RssFile":
					out["processMappedFilesMB"] = kb / 1024
				}
			}
		}
	}
	// The memory group unified runs in: its container, or outside one its
	// service, not the whole machine.
	group := ""
	if b, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if p, ok := strings.CutPrefix(line, "0::"); ok {
				group = strings.TrimSpace(p)
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", group, "memory.stat")); err == nil && group != "" {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, _ := strings.Cut(line, " ")
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				switch k {
				case "anon":
					out["groupAnonMB"] = n / mb
				case "file":
					out["groupFileCacheMB"] = n / mb
				}
			}
		}
	}
	writeJSON(w, out)
}

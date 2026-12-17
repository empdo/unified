package library

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

// An indexer that fails is left alone for a while: Prowlarr's own pause when
// it says how long, otherwise this long.
const (
	indexerBackoff    = 5 * time.Minute
	maxIndexerBackoff = 6 * time.Hour
)

// IndexerHealth remembers which indexers failed recently, so a search round
// does not ask a failing indexer again for every item. The zero value is
// ready to use, and a nil one keeps nothing. It is safe to use from several
// goroutines: the search worker, the RSS fetch and the web handlers share
// the runner's.
type IndexerHealth struct {
	mu    sync.Mutex
	until map[string]time.Time
	why   map[string]string
}

// Down reports whether the indexer should be skipped, and until when.
func (h *IndexerHealth) Down(name string) (time.Time, bool) {
	until, _, down := h.State(name)
	return until, down
}

// State is Down with the error the indexer failed with, as it is worded
// without the indexer's name.
func (h *IndexerHealth) State(name string) (until time.Time, why string, down bool) {
	if h == nil {
		return time.Time{}, "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	until, ok := h.until[name]
	if !ok || !time.Now().Before(until) {
		return until, "", false
	}
	return until, h.why[name], true
}

// Recover forgets that an indexer failed, as when it answers well after being
// asked anyway.
func (h *IndexerHealth) Recover(name string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.until, name)
	delete(h.why, name)
}

// Fail records that an indexer failed and returns until when it is skipped.
func (h *IndexerHealth) Fail(name string, err error) time.Time {
	now := time.Now()
	until := now.Add(indexerBackoff)
	if t, ok := pausedUntil(err.Error()); ok && t.After(until) {
		until = t
		if limit := now.Add(maxIndexerBackoff); until.After(limit) {
			until = limit
		}
	}
	if h == nil {
		return until
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.until == nil {
		h.until = map[string]time.Time{}
	}
	if h.why == nil {
		h.why = map[string]string{}
	}
	h.until[name] = until
	h.why[name] = strings.TrimPrefix(err.Error(), name+": ")
	return until
}

// AllDown reports whether every named indexer is being skipped, and when the
// first comes back.
func (h *IndexerHealth) AllDown(names []string) (time.Time, bool) {
	var first time.Time
	for _, n := range names {
		until, down := h.Down(n)
		if !down {
			return time.Time{}, false
		}
		if first.IsZero() || until.Before(first) {
			first = until
		}
	}
	return first, len(names) > 0
}

// Prowlarr: "Indexer is disabled till 11/18/2026 7:43:09 PM due to recent failures."
var prowlarrPause = regexp.MustCompile(`disabled till (\d{1,2}/\d{1,2}/\d{4} \d{1,2}:\d{2}:\d{2} [AP]M)`)

func pausedUntil(msg string) (time.Time, bool) {
	m := prowlarrPause.FindStringSubmatch(msg)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("1/2/2006 3:04:05 PM", m[1], time.Local)
	return t, err == nil
}

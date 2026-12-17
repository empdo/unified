package runner

// What the loop does when the database fails, as when the volume it is on is
// full or another program holds it locked. The loop does not stop: the step
// that failed leaves the loop's own state as the database still has it, and
// is tried again on a later tick. Meanwhile the web UI shows that the
// database fails, and the log says so at most once a minute for each kind
// of work, so a failure that lasts does not flood it.

import (
	"fmt"
	"slices"
	"time"
)

// The kinds of work the loop retries when the database fails. Each is cleared
// when that work next goes through.
const (
	kindPlan      = "planning searches"
	kindSearch    = "searching"
	kindDownloads = "following downloads"
	kindQueue     = "starting queued downloads"
	kindFail      = "giving up on downloads"
	kindSeeds     = "stopping seeds"
	kindTotals    = "saving the transfer totals"
)

// warnEvery is how often the same kind of failure is logged again while it
// lasts.
const warnEvery = time.Minute

// dbFailed notes that the database failed while the loop did a kind of
// work, which it tries again later. Only the loop goroutine calls it.
func (r *Runner) dbFailed(kind string, err error) {
	if r.dbFailing == nil {
		r.dbFailing = map[string]string{}
	}
	msg := err.Error()
	r.dbFailing[kind] = msg
	r.mu.Lock()
	r.dbErr = msg
	r.mu.Unlock()
	r.warnThrottled(kind, "database error while %s, trying again: %v", kind, err)
}

// dbOK notes that a kind of work went through; once none fails any more,
// the database error is cleared. Only the loop goroutine calls it.
func (r *Runner) dbOK(kind string) {
	if _, failing := r.dbFailing[kind]; !failing {
		return
	}
	delete(r.dbFailing, kind)
	delete(r.warnedAt, kind)
	msg := ""
	if len(r.dbFailing) > 0 {
		// Another kind still fails: show its error, the same one each time.
		kinds := make([]string, 0, len(r.dbFailing))
		for k := range r.dbFailing {
			kinds = append(kinds, k)
		}
		slices.Sort(kinds)
		msg = r.dbFailing[kinds[0]]
	}
	r.mu.Lock()
	r.dbErr = msg
	r.mu.Unlock()
	if msg == "" {
		r.Logf("the database works again")
	}
}

// warnThrottled logs a warning unless one of the same key was logged in the
// last warnEvery. Only the loop goroutine calls it.
func (r *Runner) warnThrottled(key, format string, args ...any) {
	if r.warnedAt == nil {
		r.warnedAt = map[string]time.Time{}
	}
	if at, ok := r.warnedAt[key]; ok && time.Since(at) < warnEvery {
		return
	}
	r.warnedAt[key] = time.Now()
	r.Warnf("%s", fmt.Sprintf(format, args...))
}

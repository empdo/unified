package library

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestIndexerHealth(t *testing.T) {
	var h IndexerHealth
	if _, down := h.Down("a"); down {
		t.Fatal("an indexer that never failed is down")
	}

	pause := time.Now().Add(20 * time.Minute).Truncate(time.Second)
	msg := "prowlar: Indexer is disabled till " + pause.Format("1/2/2006 3:04:05 PM") + " due to recent failures."
	if until := h.Fail("a", errors.New(msg)); !until.Equal(pause) {
		t.Errorf("paused until %v, want Prowlarr's %v", until, pause)
	}
	if until := h.Fail("b", errors.New("connection refused")); time.Until(until) > indexerBackoff {
		t.Errorf("default backoff until %v", until)
	}

	if _, down := h.AllDown([]string{"a", "c"}); down {
		t.Error("all down while c is fine")
	}
	until, down := h.AllDown([]string{"a", "b"})
	if !down || time.Until(until) > indexerBackoff {
		t.Errorf("allDown = %v %v, want the earlier of the two", until, down)
	}

	// A nil health keeps nothing.
	var none *IndexerHealth
	none.Fail("a", errors.New("x"))
	if _, down := none.Down("a"); down {
		t.Error("nil health remembered a failure")
	}
}

// The runner's search worker, its RSS fetch and the web handlers all use one
// health; with -race this fails if it is not safe.
func TestIndexerHealthFromSeveralGoroutines(t *testing.T) {
	var h IndexerHealth
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			name := fmt.Sprint("ix", i%3)
			for range 200 {
				h.Fail(name, errors.New(name+": no answer"))
				h.Down(name)
				h.State(name)
				h.AllDown([]string{"ix0", "ix1", "ix2"})
				h.Recover(name)
			}
		})
	}
	wg.Wait()
}

func TestIndexerHealthKeepsWhy(t *testing.T) {
	var h IndexerHealth
	h.Fail("Lime", errors.New("Lime: no answer within 20s"))
	until, why, down := h.State("Lime")
	if !down || why != "no answer within 20s" || until.IsZero() {
		t.Errorf("state = %v %q %v", until, why, down)
	}
	h.Recover("Lime")
	if _, _, down := h.State("Lime"); down {
		t.Error("still down after it recovered")
	}
}

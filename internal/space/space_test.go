package space

import (
	"testing"

	"unified/internal/store"
)

func TestUseFull(t *testing.T) {
	for _, c := range []struct {
		u    Use
		want bool
	}{
		{Use{Used: 5}, false}, // no limit
		{Use{Used: 4, Limit: 5}, false},
		{Use{Used: 5, Limit: 5}, true},
		{Use{Used: 9, Limit: 5}, true},
	} {
		if got := c.u.Full(); got != c.want {
			t.Errorf("%+v full: %v, want %v", c.u, got, c.want)
		}
	}
}

func TestHeld(t *testing.T) {
	const bob, alice = 2, 3
	reqs := store.Requesters{7: {1: {bob}, 2: {bob, alice}, 3: {store.Owner, bob}}}
	use := map[int64]Use{bob: {Used: 9, Limit: 5}, alice: {Used: 1, Limit: 5}}
	item := func(season int) store.Item { return store.Item{MediaID: 7, Season: season, Episode: 1} }
	for season, want := range map[int]bool{
		1: true,  // only bob, who is out of space
		2: false, // alice has room
		3: false, // the owner wants it
		4: false, // nobody asked
	} {
		if got := held(use, reqs, item(season)); got != want {
			t.Errorf("season %d held: %v, want %v", season, got, want)
		}
	}
}

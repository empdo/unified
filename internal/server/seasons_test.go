package server

import (
	"testing"

	"unified/internal/tmdb"
)

func group(name string, order int, eps ...[2]int) tmdb.GroupSeason {
	g := tmdb.GroupSeason{Name: name, Order: order}
	for _, e := range eps {
		g.Episodes = append(g.Episodes, tmdb.EpisodeDetails{Season: e[0], Number: e[1]})
	}
	return g
}

func TestNewSeasonSplit(t *testing.T) {
	// Frieren: TMDB's one season of 38, as 28 and 10, specials apart.
	var s1, s2 [][2]int
	for e := 1; e <= 38; e++ {
		if e <= 28 {
			s1 = append(s1, [2]int{1, e})
		} else {
			s2 = append(s2, [2]int{1, e})
		}
	}
	frieren := []tmdb.GroupSeason{
		group("Season 1", 1, s1...), group("Specials", 0, [2]int{0, 1}), group("Season 2", 2, s2...),
	}
	sp := newSeasonSplit(map[int]int{0: 26, 1: 38}, frieren)
	if sp == nil || len(sp.seasons) != 2 {
		t.Fatalf("split: %+v", sp)
	}
	for _, c := range []struct{ s, e, ws, we int }{{1, 1, 1, 1}, {1, 28, 1, 28}, {1, 29, 2, 1}, {1, 38, 2, 10}, {0, 3, 0, 3}} {
		if s, e := sp.of(c.s, c.e); s != c.ws || e != c.we {
			t.Errorf("S%02dE%02d is shown as S%02dE%02d, want S%02dE%02d", c.s, c.e, s, e, c.ws, c.we)
		}
	}

	// An episode TMDB added after the group was made joins the last season.
	sp = newSeasonSplit(map[int]int{1: 40}, frieren)
	if s, e := sp.of(1, 40); sp == nil || s != 2 || e != 12 || sp.seasons[1].Episodes != 12 {
		t.Errorf("S01E40 is shown as S%02dE%02d", s, e)
	}

	for name, c := range map[string]struct {
		counts map[int]int
		groups []tmdb.GroupSeason
	}{
		"no more seasons than TMDB": {map[int]int{1: 2, 2: 2}, []tmdb.GroupSeason{
			group("A", 1, [2]int{1, 1}, [2]int{1, 2}), group("B", 2, [2]int{2, 1}, [2]int{2, 2}),
		}},
		"a gap": {map[int]int{1: 4}, []tmdb.GroupSeason{
			group("A", 1, [2]int{1, 1}), group("B", 2, [2]int{1, 3}, [2]int{1, 4}),
		}},
		"an episode twice": {map[int]int{1: 2}, []tmdb.GroupSeason{
			group("A", 1, [2]int{1, 1}, [2]int{1, 2}), group("B", 2, [2]int{1, 2}),
		}},
		"an episode TMDB lacks": {map[int]int{1: 2}, []tmdb.GroupSeason{
			group("A", 1, [2]int{1, 1}), group("B", 2, [2]int{1, 2}, [2]int{1, 3}),
		}},
		"a season left out": {map[int]int{1: 3, 2: 1}, []tmdb.GroupSeason{
			group("A", 1, [2]int{1, 1}), group("B", 2, [2]int{1, 2}), group("C", 3, [2]int{1, 3}),
		}},
	} {
		if sp := newSeasonSplit(c.counts, c.groups); sp != nil {
			t.Errorf("%s: split %+v", name, sp)
		}
	}
	var none *seasonSplit
	if s, e := none.of(3, 4); s != 3 || e != 4 {
		t.Errorf("nil split: S%02dE%02d", s, e)
	}
}

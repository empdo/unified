package library

import (
	"path/filepath"
	"testing"

	"unified/internal/store"
	"unified/internal/xem"
)

// TMDB lists Frieren as one season of 38 episodes; TVDB and releases split
// it into a season of 28 and one of 10.
func TestSceneNumbersByAbsoluteOrder(t *testing.T) {
	var items []store.Item
	var maps []xem.Mapping
	for ep := 1; ep <= 38; ep++ {
		items = append(items, store.Item{Season: 1, Episode: ep})
		s, e := 1, ep
		if ep > 28 {
			s, e = 2, ep-28
		}
		maps = append(maps, xem.Mapping{
			TVDB:  xem.Episode{Season: s, Episode: e, Absolute: ep},
			Scene: xem.Episode{Season: s, Episode: e, Absolute: e},
		})
	}
	got, _, _ := SceneNumbers(items, maps)
	if len(got) != 10 {
		t.Fatalf("mapped %d episodes, want 10: %v", len(got), got)
	}
	if got[[2]int{1, 29}] != [2]int{2, 1} || got[[2]int{1, 38}] != [2]int{2, 10} {
		t.Errorf("S01E29, S01E38 -> %v, %v; want S02E01, S02E10", got[[2]int{1, 29}], got[[2]int{1, 38}])
	}
}

// When TMDB numbers a show like TVDB, the XEM entry is used as it stands.
func TestSceneNumbersBySeasonAndEpisode(t *testing.T) {
	items := []store.Item{{Season: 1, Episode: 1}, {Season: 1, Episode: 2}, {Season: 2, Episode: 1}}
	maps := []xem.Mapping{
		{TVDB: xem.Episode{Season: 0, Episode: 1}, Scene: xem.Episode{Season: 1, Episode: 9}}, // a special
		{TVDB: xem.Episode{Season: 1, Episode: 1, Absolute: 1}, Scene: xem.Episode{Season: 1, Episode: 1}},
		{TVDB: xem.Episode{Season: 1, Episode: 2, Absolute: 2}, Scene: xem.Episode{Season: 1, Episode: 2}},
		{TVDB: xem.Episode{Season: 2, Episode: 1, Absolute: 3}, Scene: xem.Episode{Season: 1, Episode: 3}},
	}
	got, _, _ := SceneNumbers(items, maps)
	if len(got) != 1 || got[[2]int{2, 1}] != [2]int{1, 3} {
		t.Errorf("got %v, want only S02E01 -> S01E03", got)
	}
}

func TestWantForUsesSceneNumbering(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, _ := st.AddMedia(store.Media{Kind: "show", TMDBID: 209867, Title: "Frieren: Beyond Journey's End", Year: 2023})
	for ep := 1; ep <= 4; ep++ {
		st.UpsertItem(id, 1, ep, "", "2023-09-29", true)
	}
	if err := st.SetScene(id, []string{"Sousou no Frieren"}, map[[2]int][2]int{{1, 3}: {2, 1}, {1, 4}: {2, 2}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	m, _ := st.Media(id)

	w, _ := WantFor(st, m, 1, 4)
	if w.Season != 2 || w.Episode != 2 || len(w.Aliases) != 1 {
		t.Errorf("S01E04: want = %+v, want scene S02E02 with the alias", w)
	}
	if pack, _ := WantFor(st, m, 1, 0); pack.Season != 1 || pack.Count != 2 {
		t.Errorf("season 1 pack = %+v, want scene season 1 of 2 episodes", pack)
	}

	// Refreshing with no mapping puts the TMDB numbers back.
	st.SetScene(id, nil, nil, nil, nil)
	m, _ = st.Media(id)
	if w, _ := WantFor(st, m, 1, 4); w.Season != 1 || w.Episode != 4 || len(w.Aliases) != 0 {
		t.Errorf("after clearing: want = %+v", w)
	}
}

// Frieren as TheXEM has it: TMDB keeps it in one season of 38 episodes,
// TVDB and releases in two of 28 and 10.
func TestTVDBNumbers(t *testing.T) {
	var items []store.Item
	for e := 1; e <= 38; e++ {
		items = append(items, store.Item{Season: 1, Episode: e})
	}
	var maps []xem.Mapping
	for a := 1; a <= 38; a++ {
		ep := xem.Episode{Season: 1, Episode: a, Absolute: a}
		if a > 28 {
			ep = xem.Episode{Season: 2, Episode: a - 28, Absolute: a}
		}
		scene := ep
		scene.Absolute = ep.Episode
		maps = append(maps, xem.Mapping{TVDB: ep, Scene: scene})
	}
	scene, tvdb, _ := SceneNumbers(items, maps)
	if len(tvdb) != 10 || tvdb[[2]int{1, 29}] != [2]int{2, 1} || tvdb[[2]int{1, 38}] != [2]int{2, 10} {
		t.Errorf("tvdb %v", tvdb)
	}
	if scene[[2]int{1, 31}] != [2]int{2, 3} {
		t.Errorf("scene %v", scene)
	}
	if _, ok := tvdb[[2]int{1, 28}]; ok {
		t.Error("an episode numbered alike got TVDB numbers")
	}
}

// An episode's absolute number is its place in the show, specials left
// out, unless TheXEM numbers it; those after the last it numbers count on
// from there.
func TestAbsolute(t *testing.T) {
	items := []store.Item{
		{Season: 0, Episode: 1},
		{Season: 1, Episode: 1}, {Season: 1, Episode: 2},
		{Season: 2, Episode: 1}, {Season: 2, Episode: 2},
	}
	if got := Absolute(items, 2, 2); got != 4 {
		t.Errorf("S02E02 is %d, want 4", got)
	}
	// TheXEM leaves out a recap: S02E01 is 2, and S02E02 counts on to 3.
	items[3].SceneAbsolute = 2
	if got := Absolute(items, 2, 2); got != 3 {
		t.Errorf("after TheXEM: S02E02 is %d, want 3", got)
	}
	if Absolute(items, 0, 1) != 0 || Absolute(items, 3, 1) != 0 {
		t.Error("a special or a missing episode got a number")
	}
}

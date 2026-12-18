package runner

import (
	"errors"
	"testing"

	"unified/internal/store"
)

// grab grabs a release by hand, as from the releases page.
func grab(r *Runner, items []int64, title, link string) error {
	g := grabRequest{items: items, title: title, link: link, reply: make(chan error, 1)}
	r.grabByHand(g, true)
	return <-g.reply
}

// A torrent downloaded before can be grabbed again by hand once its files
// are deleted: it takes over its old record. A search never grabs it again
// by itself, and while it downloads it is not grabbed twice.
func TestRegrabAfterDeleting(t *testing.T) {
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)
	if err := grab(r, []int64{film.ID}, "Film.2020.1080p.WEB-DL-GRP", magnet(7)); err != nil {
		t.Fatal(err)
	}
	dls, _ := r.st.Downloads(false)
	first := dls[0]
	// Done, then its files deleted, as Delete files on the movie's page does.
	for id, a := range r.active {
		a.t.Drop()
		delete(r.active, id)
	}
	if err := r.st.FinishDownload(first.ID); err != nil {
		t.Fatal(err)
	}
	r.st.SetTransferred(first.ID, 1000, 500)
	if err := r.st.ClearItems(film.MediaID); err != nil {
		t.Fatal(err)
	}

	if _, err := r.start([]int64{film.ID}, "Film.2020.1080p.WEB-DL-GRP", magnet(7), "", 0, false); err == nil {
		t.Error("a search grabbed the torrent again")
	}
	if err := grab(r, []int64{film.ID}, "Film.2020.1080p.WEB-DL-GRP.REGRAB", magnet(7)); err != nil {
		t.Fatalf("grabbing it again by hand: %v", err)
	}
	dls, _ = r.st.Downloads(false)
	if len(dls) != 1 {
		t.Fatalf("%d downloads, want its one record", len(dls))
	}
	if d := dls[0]; d.ID != first.ID || d.State != store.Active || d.Name != "Film.2020.1080p.WEB-DL-GRP.REGRAB" || d.Downloaded != 1000 || d.Uploaded != 500 {
		t.Errorf("download %+v", d)
	}
	if got, _ := r.st.Item(film.ID); got.State != store.Downloading || got.Download.Int64 != first.ID {
		t.Errorf("film %+v", got)
	}
	if _, ok := r.active[first.ID]; !ok {
		t.Error("not downloading")
	}

	if err := grab(r, []int64{film.ID}, "Film.2020.1080p.WEB-DL-GRP", magnet(7)); !errors.Is(err, store.ErrItemDownloading) {
		t.Errorf("grabbing it while it downloads: %v", err)
	}
}

// A torrent still seeding stops seeding to download again when grabbed by
// hand.
func TestRegrabWhileSeeding(t *testing.T) {
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)
	if err := grab(r, []int64{film.ID}, "Film.2020.1080p.WEB-DL-GRP", magnet(8)); err != nil {
		t.Fatal(err)
	}
	dls, _ := r.st.Downloads(false)
	id := dls[0].ID
	a := r.active[id]
	delete(r.active, id)
	r.st.FinishDownload(id)
	r.st.SetSeeding(id, true)
	r.seeding[id] = a

	if err := grab(r, []int64{film.ID}, "Film.2020.1080p.WEB-DL-GRP", magnet(8)); err != nil {
		t.Fatalf("grabbing it again by hand: %v", err)
	}
	if _, ok := r.seeding[id]; ok {
		t.Error("still seeding")
	}
	if _, ok := r.active[id]; !ok {
		t.Error("not downloading")
	}
	if d, _ := r.st.DownloadByInfoHash(dls[0].InfoHash); d.State != store.Active || d.Seeding {
		t.Errorf("download %+v", d)
	}
}

// A grab by hand waits its turn on the loop, and a search round may grab
// for the same items meanwhile: the page saw them wanted, but by the time
// the loop gets to the grab they are downloading. It is turned down, and
// they keep the one download.
func TestHandGrabAfterSearchGrabbed(t *testing.T) {
	r := loopRunner(t)
	film := wantedMovie(t, r, "Film", 2020)
	// The page asks for a grab while the movie is wanted...
	g := grabRequest{items: []int64{film.ID}, title: "Film.2020.2160p.BRRip-GRP", link: magnet(2), reply: make(chan error, 1)}
	// ...and the search round's grab gets to the loop first.
	auto, err := r.start([]int64{film.ID}, "Film.2020.1080p.WEB-DL-GRP", magnet(1), "", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	r.grabByHand(g, true)
	if err := <-g.reply; !errors.Is(err, store.ErrItemDownloading) {
		t.Errorf("hand grab after the search's: %v, want ErrItemDownloading", err)
	}
	if dls, _ := r.st.Downloads(false); len(dls) != 1 || dls[0].ID != auto.ID {
		t.Errorf("downloads %+v, want the search's only", dls)
	}
	if len(r.active)+len(r.queue) != 1 {
		t.Errorf("%d running and %d queued, want one in all", len(r.active), len(r.queue))
	}

	// Should a grab get past the loop's check, the database turns it down.
	if _, err := r.start([]int64{film.ID}, "Film.2020.2160p.BRRip-GRP", magnet(2), "", 0, true); !errors.Is(err, store.ErrItemDownloading) {
		t.Errorf("second grab past the check: %v, want ErrItemDownloading", err)
	}
	if got, _ := r.st.Item(film.ID); got.Download.Int64 != auto.ID {
		t.Errorf("film's download is %d, want %d", got.Download.Int64, auto.ID)
	}
}

// A season pack grabbed by hand while one of its episodes downloads takes
// the others.
func TestHandGrabLeavesOutWhatDownloads(t *testing.T) {
	r := loopRunner(t)
	id, _ := r.st.AddMedia(store.Media{Kind: "show", TMDBID: 1, Title: "Show", Year: 2020})
	r.st.UpsertItem(id, 1, 1, "", "2020-01-01", true)
	r.st.UpsertItem(id, 1, 2, "", "2020-01-08", true)
	items, _ := r.st.Items(id)
	ep1, err := r.start([]int64{items[0].ID}, "Show.S01E01.1080p-GRP", magnet(1), "", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := grab(r, []int64{items[0].ID, items[1].ID}, "Show.S01.1080p-GRP", magnet(2)); err != nil {
		t.Fatal(err)
	}
	got, _ := r.st.Items(id)
	if got[0].Download.Int64 != ep1.ID || got[1].State != store.Downloading || got[1].Download.Int64 == ep1.ID {
		t.Errorf("items %+v / %+v", got[0], got[1])
	}
}

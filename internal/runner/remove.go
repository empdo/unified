package runner

// Removing movies and shows, deleting their files, and cancelling
// downloads, which the loop does on request from the web UI.

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"unified/internal/engine"
	"unified/internal/importer"
	"unified/internal/library"
	"unified/internal/store"
)

type removeRequest struct {
	media int64
	// Only these items of it: their files are deleted and they are no
	// longer wanted. Nil means all of it.
	items                    []int64
	deleteFiles, fromLibrary bool
	// With items: only stop their downloads, keeping files in the library.
	cancel bool
	reply  chan error
}

// Remove stops the downloads of a movie or show. With deleteFiles it also
// deletes its files, from the library and the download directory, and stops
// wanting it; with fromLibrary it is removed from the library.
func (r *Runner) Remove(ctx context.Context, media int64, deleteFiles, fromLibrary bool) error {
	return r.request(ctx, removeRequest{media: media, deleteFiles: deleteFiles, fromLibrary: fromLibrary})
}

// DeleteItems deletes the files of some episodes of a show and stops wanting
// them. Their downloads are stopped, unless a download still running also
// brings other episodes; then only those are imported when it finishes.
func (r *Runner) DeleteItems(ctx context.Context, media int64, items []int64) error {
	if len(items) == 0 {
		return nil
	}
	return r.request(ctx, removeRequest{media: media, items: items, deleteFiles: true})
}

// CancelItems stops the downloads of some items and stops wanting them,
// deleting what was downloaded. Files in the library stay. A download that
// also brings other items keeps running for those.
func (r *Runner) CancelItems(ctx context.Context, media int64, items []int64) error {
	if len(items) == 0 {
		return nil
	}
	return r.request(ctx, removeRequest{media: media, items: items, cancel: true})
}

func (r *Runner) request(ctx context.Context, req removeRequest) error {
	req.reply = make(chan error, 1)
	select {
	case r.removes <- req:
	case <-ctx.Done():
		return ctx.Err()
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
	select {
	case err := <-req.reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// remove does a removeRequest. Each download is stopped only once the
// database has it stopped: should the database fail, what was not stopped
// yet runs on as the database has it, and the error is the answer.
func (r *Runner) remove(req removeRequest) error {
	if req.items != nil {
		return r.removeItems(req)
	}
	defer r.publish()
	var downloaded []string
	stop := func(a *activeDownload) {
		if req.deleteFiles && engine.HasInfo(a.t) {
			for _, f := range a.t.Files() {
				downloaded = append(downloaded, filepath.Join(r.cfg().DownloadDir, f.Path()))
			}
		}
		a.t.Drop()
	}
	// Should stopping one fail, the files of those stopped already go, as
	// they were asked to.
	stopped := func(err error) error {
		if req.deleteFiles {
			if err := importer.Delete(r.cfg(), nil, downloaded); err != nil {
				r.Warnf("deleting what was downloaded: %v", err)
			}
		}
		return err
	}
	for id, a := range r.active {
		if a.mediaID == req.media {
			if err := r.st.CancelDownload(id); err != nil {
				return stopped(err)
			}
			stop(a)
			delete(r.active, id)
		}
	}
	for id, a := range r.seeding {
		if a.mediaID == req.media {
			if err := r.st.SetSeeding(id, false); err != nil {
				return stopped(err)
			}
			stop(a)
			delete(r.seeding, id)
		}
	}
	for _, q := range slices.Clone(r.queue) { // unqueue changes r.queue in place
		if q.mediaID == req.media {
			if err := r.st.CancelDownload(q.dl.ID); err != nil {
				return stopped(err)
			}
			r.unqueue(func(o queuedDownload) bool { return o.dl.ID == q.dl.ID })
		}
	}

	m, err := r.st.Media(req.media)
	if err != nil {
		return err
	}
	if req.deleteFiles {
		items, err := r.st.Items(m.ID)
		if err != nil {
			return err
		}
		var files []string
		for _, it := range items {
			if it.Path != "" {
				files = append(files, it.Path)
			}
		}
		// Whatever could not be deleted, nothing should be downloaded again.
		deleteErr := importer.Delete(r.cfg(), files, downloaded)
		r.reportChanged(files)
		if err := r.st.ClearItems(m.ID); err != nil {
			return err
		}
		if deleteErr != nil {
			r.Warnf("deleting the files of %s: %v", m.Title, deleteErr)
			return deleteErr
		}
		r.Logf("deleted the files of %s", m.Title)
		r.record(store.EventDeleted, m.ID, library.Describe(m, nil), fmt.Sprintf("%d files", len(files)))
	}
	if req.fromLibrary {
		r.Logf("removed %s from the library", m.Title)
		r.record(store.EventRemoved, m.ID, library.Describe(m, nil), "")
		return r.st.RemoveMedia(m.ID)
	}
	return nil
}

// removeItems deletes the files of some items of a movie or show. As in
// remove, a download is stopped only once the database has it stopped.
func (r *Runner) removeItems(req removeRequest) error {
	defer r.publish()
	removing := map[int64]bool{}
	for _, id := range req.items {
		removing[id] = true
	}
	// covers reports whether a download brings any of the items, and whether
	// it brings nothing else.
	covers := func(id int64) (some, only bool, err error) {
		items, err := r.st.DownloadItems(id)
		if err != nil {
			return false, false, err
		}
		only = len(items) > 0
		for _, it := range items {
			if removing[it.ID] {
				some = true
			} else {
				only = false
			}
		}
		return some, only, nil
	}
	var downloaded []string
	files := func(a *activeDownload) {
		if engine.HasInfo(a.t) {
			for _, f := range a.t.Files() {
				downloaded = append(downloaded, filepath.Join(r.cfg().DownloadDir, f.Path()))
			}
		}
	}
	// Should stopping one fail, the files of those stopped already go.
	stopped := func(err error) error {
		if err := importer.Delete(r.cfg(), nil, downloaded); err != nil {
			r.Warnf("deleting what was downloaded: %v", err)
		}
		return err
	}
	for id, a := range r.active {
		some, only, err := covers(id)
		if err != nil {
			return stopped(err)
		}
		if some && only {
			if err := r.st.CancelDownload(id); err != nil {
				return stopped(err)
			}
			files(a)
			a.t.Drop()
			delete(r.active, id)
		}
	}
	for _, q := range slices.Clone(r.queue) { // unqueue changes r.queue in place
		some, only, err := covers(q.dl.ID)
		if err != nil {
			return stopped(err)
		}
		if some && only {
			if err := r.st.CancelDownload(q.dl.ID); err != nil {
				return stopped(err)
			}
			r.unqueue(func(o queuedDownload) bool { return o.dl.ID == q.dl.ID })
		}
	}
	// A seeding torrent loses the files of the removed items, so it stops;
	// the files of other items stay, as when it reaches the seed ratio.
	// Cancelling leaves finished downloads alone.
	for id, a := range r.seeding {
		if req.cancel {
			break
		}
		some, only, err := covers(id)
		if err != nil {
			return stopped(err)
		}
		if some {
			if err := r.st.SetSeeding(id, false); err != nil {
				return stopped(err)
			}
			if only {
				files(a)
			}
			a.t.Drop()
			delete(r.seeding, id)
		}
	}

	m, err := r.st.Media(req.media)
	if err != nil {
		return err
	}
	all, err := r.st.Items(m.ID)
	if err != nil {
		return err
	}
	var items []store.Item
	var paths []string
	for _, it := range all {
		if removing[it.ID] {
			items = append(items, it)
			if it.Path != "" && !req.cancel {
				paths = append(paths, it.Path)
			}
		}
	}
	if req.cancel {
		deleteErr := importer.Delete(r.cfg(), nil, downloaded)
		if err := r.st.CancelItems(req.items); err != nil {
			return err
		}
		if deleteErr != nil {
			r.Warnf("cancelling the downloads of %s: %v", library.Describe(m, items), deleteErr)
			return deleteErr
		}
		r.Logf("cancelled the downloads of %s", library.Describe(m, items))
		r.record(store.EventCancelled, m.ID, library.Describe(m, items), "")
		return nil
	}
	deleteErr := importer.Delete(r.cfg(), paths, downloaded)
	r.reportChanged(paths)
	// Whatever could not be deleted, nothing should be downloaded again.
	if err := r.st.ClearItemsByID(req.items); err != nil {
		return err
	}
	if deleteErr != nil {
		r.Warnf("deleting the files of %s: %v", library.Describe(m, items), deleteErr)
		return deleteErr
	}
	r.Logf("deleted the files of %s", library.Describe(m, items))
	r.record(store.EventDeleted, m.ID, library.Describe(m, items), fmt.Sprintf("%d files", len(paths)))
	return nil
}

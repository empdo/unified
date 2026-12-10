package engine

// Reading a torrent's files while they download, to play them before the
// download is done.

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strconv"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

// minReadahead is how far ahead of where a player reads its pieces are
// wanted first, at least: about half a minute of a 1080p WEB release. The
// library's own readahead grows with how much has been read in a row, so
// a player that keeps reading gets more, and one that just jumped (to the
// end for an MKV's index, or to where someone skips to) gets this much.
const minReadahead = 16 << 20

// Torrent returns the torrent with the given info hash, in hex, if the
// client has it: a download that runs, or a seed.
func (e *Engine) Torrent(infoHash string) (*torrent.Torrent, bool) {
	var h metainfo.Hash
	if err := h.FromHexString(infoHash); err != nil {
		return nil, false
	}
	return e.client.Torrent(h)
}

// Downloads reports whether a file of a torrent is one it downloads, or has
// already: one left out, as the episodes not wanted of a season pack, is
// not. Reading a file sets its pieces to download, so only these are read.
func Downloads(f *torrent.File) bool {
	return f.Priority() != torrent.PiecePriorityNone || f.BytesCompleted() == f.Length()
}

// ErrNoInfo is returned for a torrent whose file list is not known yet.
var ErrNoInfo = errors.New("the torrent's file list is not known yet")

// OpenFile opens the file at index in a torrent's files for reading, as a
// player does: from anywhere in it, at once. A read of what is not
// downloaded yet waits for it, and has its pieces, and those just after,
// downloaded before the rest of the torrent; the rest goes on downloading as
// before, rarest first, which keeps the swarm healthy. Reads stop waiting
// when ctx ends, as when the player goes away. Close the reader when done.
func OpenFile(ctx context.Context, t *torrent.Torrent, index int) (torrent.Reader, *torrent.File, error) {
	if !HasInfo(t) {
		return nil, nil, ErrNoInfo
	}
	files := t.Files()
	if index < 0 || index >= len(files) {
		return nil, nil, errors.New("no such file in the torrent")
	}
	f := files[index]
	r := f.NewReader()
	r.SetContext(ctx)
	r.SetReadaheadFunc(func(c torrent.ReadaheadContext) int64 {
		return max(c.CurrentPos-c.ContiguousReadStartPos, minReadahead)
	})
	return r, f, nil
}

// StreamLink is the path, relative to unified's address, at which a
// player plays the file at index in a download's torrent, given the
// download's stream token (see store.StreamToken); name is the file's, for
// players to show.
func StreamLink(token string, index int, name string) string {
	return "stream/" + token + "/" + strconv.Itoa(index) + "/" + url.PathEscape(name)
}

// FileName is the name of a torrent's file, without its folders.
func FileName(f *torrent.File) string { return path.Base(f.DisplayPath()) }

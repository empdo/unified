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

// How far ahead of where a player reads its pieces are wanted first: as
// much as has been read in a row, so a player that keeps reading gets
// more, but at least minReadahead (about half a minute of a 1080p WEB
// release), as just after a jump, and at most maxReadahead, some minutes
// of a 4K release: past that it would only take pieces from the rest of
// the download, which goes on anyway.
const (
	minReadahead = 16 << 20
	maxReadahead = 256 << 20
)

// readahead is how far ahead of a reader its pieces are wanted first.
func readahead(c torrent.ReadaheadContext) int64 {
	return min(max(c.CurrentPos-c.ContiguousReadStartPos, minReadahead), maxReadahead)
}

// endBytes is how much of the start and of the end of a video is fetched
// before the rest: an MKV's header is at its start, and its index, which a
// player needs to jump to a time, mostly at its end; an MP4's index is at
// one or the other. Every player, and Jellyfin's ffmpeg anew at every jump,
// reads both before anything else.
const endBytes = 8 << 20

// FetchEndsFirst has the start and the end of a torrent's file downloaded
// before the rest of the torrent, so that it can be opened and jumped
// around in at once, however little of it is downloaded.
func FetchEndsFirst(f *torrent.File) {
	if f.Length() == 0 {
		return
	}
	t := f.Torrent()
	pieceLen := t.Info().PieceLength
	first := func(off int64) int { return int((f.Offset() + off) / pieceLen) }
	head := first(min(endBytes, f.Length()) - 1)
	tail := first(max(f.Length()-endBytes, 0))
	for i := f.BeginPieceIndex(); i < f.EndPieceIndex(); i++ {
		if i <= head || i >= tail {
			t.Piece(i).SetPriority(torrent.PiecePriorityHigh)
		}
	}
}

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
	r.SetReadaheadFunc(readahead)
	// Hand on what arrives without waiting for the rest of its piece, and
	// for the piece to be checked, which after a jump would hold the player
	// up for a whole piece, up to 16 MiB in a large torrent. Should a peer
	// have sent something wrong, the player shows a glitch; the piece is
	// still checked, and downloaded again, before anything is imported.
	r.SetResponsive()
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

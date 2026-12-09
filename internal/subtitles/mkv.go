package subtitles

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"

	"unified/internal/importer"
)

// Matroska element ids, with their length marker bits.
const (
	idEBML        = 0x1A45DFA3
	idSegment     = 0x18538067
	idTracks      = 0x1654AE6B
	idCluster     = 0x1F43B675
	idTrackEntry  = 0xAE
	idTrackType   = 0x83
	idLanguage    = 0x22B59C
	idLanguageIET = 0x22B59D
	idForced      = 0x55AA
	idHI          = 0x55AB
	idVideo       = 0xE0
	idPixelWidth  = 0xB0
	idPixelHeight = 0xBA
	trackVideo    = 0x01
	trackSubtitle = 0x11
)

// unknownSize is an element whose size was not known when it was written,
// as a live recording's segment; it runs to the end of its parent.
const unknownSize = -1

// Embedded lists the subtitle tracks inside an MKV file. Other formats have
// none it can read, and give nil.
func Embedded(path string) ([]Track, error) {
	info, err := Probe(path)
	return info.Subtitles, err
}

// Info is what Probe reads from a video file.
type Info struct {
	Subtitles []Track
	// The first video track's size in pixels; 0 when unknown.
	Width, Height int
}

// Probe reads an MKV file's tracks: its subtitles and its video's size.
// Other formats give nothing.
func Probe(path string) (Info, error) {
	if !strings.EqualFold(strings.TrimPrefix(extOf(path), "."), "mkv") {
		return Info{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	r := &ebml{r: bufio.NewReaderSize(f, 64<<10), f: f}

	id, size, err := r.header()
	if err != nil || id != idEBML {
		return Info{}, errors.New("not a Matroska file")
	}
	if err := r.skip(size); err != nil {
		return Info{}, err
	}
	if id, _, err = r.header(); err != nil || id != idSegment {
		return Info{}, errors.New("no Matroska segment")
	}
	// The tracks come before the first cluster of video data.
	for {
		id, size, err := r.header()
		if err != nil {
			return Info{}, err
		}
		switch id {
		case idTracks:
			return r.tracks(size)
		case idCluster:
			return Info{}, errors.New("no track list before the video data")
		}
		if size == unknownSize {
			return Info{}, errors.New("element of unknown size")
		}
		if err := r.skip(size); err != nil {
			return Info{}, err
		}
	}
}

func extOf(path string) string {
	if i := strings.LastIndexByte(path, '.'); i >= 0 {
		return path[i:]
	}
	return ""
}

type ebml struct {
	r   *bufio.Reader
	f   *os.File
	pos int64
}

func (e *ebml) byte() (byte, error) {
	b, err := e.r.ReadByte()
	if err == nil {
		e.pos++
	}
	return b, err
}

// vint reads a variable-length integer: its length is told by the leading
// zero bits of the first byte. Ids keep the marker bit, sizes drop it.
func (e *ebml) vint(keepMarker bool) (int64, error) {
	first, err := e.byte()
	if err != nil {
		return 0, err
	}
	n := 1
	for mask := byte(0x80); n <= 8 && first&mask == 0; mask >>= 1 {
		n++
	}
	if n > 8 {
		return 0, errors.New("invalid EBML number")
	}
	v := int64(first)
	allOnes := first|byte(0xFF<<(8-n)) == 0xFF
	if !keepMarker {
		v &= int64(0xFF >> n)
	}
	for i := 1; i < n; i++ {
		b, err := e.byte()
		if err != nil {
			return 0, err
		}
		allOnes = allOnes && b == 0xFF
		v = v<<8 | int64(b)
	}
	if !keepMarker && allOnes {
		return unknownSize, nil
	}
	return v, nil
}

func (e *ebml) header() (id, size int64, err error) {
	if id, err = e.vint(true); err != nil {
		return 0, 0, err
	}
	size, err = e.vint(false)
	return id, size, err
}

// skip passes over an element's body, seeking past large ones rather than
// reading them.
func (e *ebml) skip(size int64) error {
	if size < 0 {
		return errors.New("cannot skip an element of unknown size")
	}
	if size <= int64(e.r.Buffered()) {
		_, err := e.r.Discard(int(size))
		e.pos += size
		return err
	}
	e.pos += size
	if _, err := e.f.Seek(e.pos, io.SeekStart); err != nil {
		return err
	}
	e.r.Reset(e.f)
	return nil
}

func (e *ebml) read(size int64) ([]byte, error) {
	if size < 0 || size > 1<<20 {
		return nil, errors.New("element too large")
	}
	b := make([]byte, size)
	_, err := io.ReadFull(e.r, b)
	e.pos += size
	return b, err
}

func uintOf(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

func (e *ebml) tracks(size int64) (Info, error) {
	end := e.pos + size
	var out Info
	for size == unknownSize || e.pos < end {
		id, n, err := e.header()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return out, err
		}
		if id != idTrackEntry {
			if size == unknownSize && id == idCluster {
				return out, nil
			}
			if err := e.skip(n); err != nil {
				return out, err
			}
			continue
		}
		t, err := e.track(n)
		if err != nil {
			return out, err
		}
		switch t.kind {
		case trackSubtitle:
			out.Subtitles = append(out.Subtitles, t.Track)
		case trackVideo:
			if out.Width == 0 {
				out.Width, out.Height = t.width, t.height
			}
		}
	}
	return out, nil
}

type trackEntry struct {
	Track
	kind          uint64
	width, height int
}

func (e *ebml) track(size int64) (t trackEntry, err error) {
	if size < 0 {
		return t, errors.New("track of unknown size")
	}
	end := e.pos + size
	// Matroska's default language is English.
	lang, ietf := "eng", ""
	for e.pos < end {
		id, n, err := e.header()
		if err != nil {
			return t, err
		}
		switch id {
		case idVideo:
			if t.width, t.height, err = e.videoSize(n); err != nil {
				return t, err
			}
		case idTrackType, idLanguage, idLanguageIET, idForced, idHI:
			b, err := e.read(n)
			if err != nil {
				return t, err
			}
			switch id {
			case idTrackType:
				t.kind = uintOf(b)
			case idLanguage:
				lang = strings.TrimRight(string(b), "\x00")
			case idLanguageIET:
				ietf = strings.TrimRight(string(b), "\x00")
			case idForced:
				t.Forced = uintOf(b) == 1
			case idHI:
				t.HI = uintOf(b) == 1
			}
		default:
			if err := e.skip(n); err != nil {
				return t, err
			}
		}
	}
	if ietf != "" {
		lang, _, _ = strings.Cut(ietf, "-")
	}
	t.Language = importer.LanguageCode(lang)
	return t, nil
}

// videoSize reads the width and height out of a track's video settings.
func (e *ebml) videoSize(size int64) (width, height int, err error) {
	if size < 0 {
		return 0, 0, errors.New("video settings of unknown size")
	}
	end := e.pos + size
	for e.pos < end {
		id, n, err := e.header()
		if err != nil {
			return 0, 0, err
		}
		if id == idPixelWidth || id == idPixelHeight {
			b, err := e.read(n)
			if err != nil {
				return 0, 0, err
			}
			if id == idPixelWidth {
				width = int(uintOf(b))
			} else {
				height = int(uintOf(b))
			}
			continue
		}
		if err := e.skip(n); err != nil {
			return 0, 0, err
		}
	}
	return width, height, nil
}

// Resolution is the resolution a video's width stands for, as release
// names write it: "2160p", "1080p" ... Width tells it, as films are often
// cropped to less than the full height. "" when the width is unknown.
func Resolution(width int) string {
	switch {
	case width <= 0:
		return ""
	case width >= 3200:
		return "2160p"
	case width >= 1700:
		return "1080p"
	case width >= 1100:
		return "720p"
	case width >= 900:
		return "576p"
	}
	return "480p"
}

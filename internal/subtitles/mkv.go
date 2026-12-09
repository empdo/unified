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
	trackSubtitle = 0x11
)

// unknownSize is an element whose size was not known when it was written,
// as a live recording's segment; it runs to the end of its parent.
const unknownSize = -1

// Embedded lists the subtitle tracks inside an MKV file. Other formats have
// none it can read, and give nil.
func Embedded(path string) ([]Track, error) {
	if !strings.EqualFold(strings.TrimPrefix(extOf(path), "."), "mkv") {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := &ebml{r: bufio.NewReaderSize(f, 64<<10), f: f}

	id, size, err := r.header()
	if err != nil || id != idEBML {
		return nil, errors.New("not a Matroska file")
	}
	if err := r.skip(size); err != nil {
		return nil, err
	}
	if id, _, err = r.header(); err != nil || id != idSegment {
		return nil, errors.New("no Matroska segment")
	}
	// The tracks come before the first cluster of video data.
	for {
		id, size, err := r.header()
		if err != nil {
			return nil, err
		}
		switch id {
		case idTracks:
			return r.tracks(size)
		case idCluster:
			return nil, errors.New("no track list before the video data")
		}
		if size == unknownSize {
			return nil, errors.New("element of unknown size")
		}
		if err := r.skip(size); err != nil {
			return nil, err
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

func (e *ebml) tracks(size int64) ([]Track, error) {
	end := e.pos + size
	var out []Track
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
		t, sub, err := e.track(n)
		if err != nil {
			return out, err
		}
		if sub {
			out = append(out, t)
		}
	}
	return out, nil
}

func (e *ebml) track(size int64) (t Track, subtitle bool, err error) {
	if size < 0 {
		return t, false, errors.New("track of unknown size")
	}
	end := e.pos + size
	// Matroska's default language is English.
	lang, ietf := "eng", ""
	for e.pos < end {
		id, n, err := e.header()
		if err != nil {
			return t, false, err
		}
		switch id {
		case idTrackType, idLanguage, idLanguageIET, idForced, idHI:
			b, err := e.read(n)
			if err != nil {
				return t, false, err
			}
			switch id {
			case idTrackType:
				subtitle = uintOf(b) == trackSubtitle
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
				return t, false, err
			}
		}
	}
	if ietf != "" {
		lang, _, _ = strings.Cut(ietf, "-")
	}
	t.Language = importer.LanguageCode(lang)
	return t, subtitle, nil
}

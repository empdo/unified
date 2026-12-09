package subtitles

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// sampleMKV is a small valid file to start the fuzzing from.
func sampleMKV() []byte {
	track := func(kind byte, extra ...[]byte) []byte {
		return el(idTrackEntry, append([][]byte{el(idTrackType, []byte{kind})}, extra...)...)
	}
	return bytes.Join([][]byte{
		el(idEBML, el(0x4282, []byte("matroska"))),
		{0x18, 0x53, 0x80, 0x67, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
		el(idTracks,
			track(trackVideo, el(idVideo, el(idPixelWidth, []byte{0x07, 0x80}), el(idPixelHeight, []byte{0x04, 0x38}))),
			track(trackSubtitle, el(idLanguage, []byte("swe")), el(idForced, []byte{1})),
		),
		el(idCluster, make([]byte, 64)),
	}, nil)
}

// Probe reads files from the library, from inside the download loop: no
// file, however broken, may make it panic or hang.
func FuzzProbe(f *testing.F) {
	f.Add(sampleMKV())
	f.Add([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x80})
	f.Add([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, data []byte) {
		path := filepath.Join(dir, "v.mkv")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		Probe(path)
	})
}

// fromZip reads archives a subtitle site sent.
func FuzzFromZip(f *testing.F) {
	f.Add(zipOf(map[string]string{"Show.S01E02.srt": "x", "Show.S01E01.srt": "y"}), 1, 2)
	f.Add([]byte("PK\x03\x04"), 0, 0)
	f.Fuzz(func(t *testing.T, data []byte, season, episode int) {
		fromZip(data, season, episode)
	})
}

func FuzzToUTF8(f *testing.F) {
	f.Add([]byte("H\xe4r \xe4r v\xe5r b\xe5t"))
	f.Add([]byte("\xef\xbb\xbfplain"))
	f.Fuzz(func(t *testing.T, data []byte) { toUTF8(data) })
}

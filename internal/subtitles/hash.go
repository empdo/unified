package subtitles

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

const hashChunk = 64 << 10

// Hash is a video's OpenSubtitles hash: its size plus the sum of the 64-bit
// little-endian words of its first and last 64 KiB, as 16 hex digits.
// Subtitles uploaded for a file with the same hash are in sync with it.
func Hash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := fi.Size()
	if size < 2*hashChunk {
		return "", fmt.Errorf("%s is too small to hash", path)
	}
	sum := uint64(size)
	buf := make([]byte, hashChunk)
	for _, at := range []int64{0, size - hashChunk} {
		if _, err := f.ReadAt(buf, at); err != nil && err != io.EOF {
			return "", err
		}
		for i := 0; i < hashChunk; i += 8 {
			sum += binary.LittleEndian.Uint64(buf[i:])
		}
	}
	return fmt.Sprintf("%016x", sum), nil
}

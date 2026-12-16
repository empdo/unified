package engine

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// syncBuf is a buffer that engines left running by other tests may also
// log into, through the default logger.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestTorrentLogsOnlyAtDebug(t *testing.T) {
	old := slog.Default()
	defer slog.SetDefault(old)

	for _, tc := range []struct {
		level slog.Level
		want  bool
	}{{slog.LevelDebug, true}, {slog.LevelInfo, false}} {
		var buf syncBuf
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: tc.level})))
		l := torrentLogger().With("name", "x")
		l.Warn("peer gone", "n", 1)
		out := buf.String()
		if got := out != ""; got != tc.want {
			t.Fatalf("level %v: output %q, want output=%v", tc.level, out, tc.want)
		}
		if tc.want {
			for _, s := range []string{"level=DEBUG", "lib=torrent", "name=x", "n=1", "peer gone"} {
				if !strings.Contains(out, s) {
					t.Errorf("output %q lacks %q", out, s)
				}
			}
		}
	}
}

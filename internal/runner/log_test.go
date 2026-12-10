package runner

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// What goes wrong is logged as a warning and still shows in the Activity
// list.
func TestRunnerWarnf(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	r := &Runner{}
	r.Logf("  grabbed [1] Film")
	r.Warnf("could not send a notification: %v", "timeout")
	if out := buf.String(); !strings.Contains(out, `level=INFO msg="grabbed [1] Film"`) || !strings.Contains(out, `level=WARN msg="could not send a notification: timeout"`) {
		t.Errorf("log %q", out)
	}
	if st := r.Snapshot(); len(st.Log) != 2 || !strings.HasSuffix(st.Log[0], "could not send a notification: timeout") {
		t.Errorf("activity %q", st.Log)
	}
}

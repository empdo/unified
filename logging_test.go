package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"testing"
)

func TestPlainLog(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(logHandler(&buf, "info", "plain"))
	log.Debug("not shown")
	log.Info("searching: Film 2020")
	log.With("indexer", "slow one").WithGroup("req").Warn("indexer error", "status", 503, slog.Group("retry", "in", "5m"))
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines %q", lines)
	}
	stamp := `^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d `
	if !regexp.MustCompile(stamp + `INFO  searching: Film 2020$`).MatchString(lines[0]) {
		t.Errorf("info line %q", lines[0])
	}
	if !regexp.MustCompile(stamp + `WARN  indexer error indexer="slow one" req.status=503 req.retry.in=5m$`).MatchString(lines[1]) {
		t.Errorf("warn line %q", lines[1])
	}
}

func TestLogLevelAndJSON(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(logHandler(&buf, "WARN", "json"))
	log.Info("not shown")
	log.Warn("could not save transfer totals", "err", "disk full")
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("%v: %s", err, buf.String())
	}
	if rec["level"] != "WARN" || rec["msg"] != "could not save transfer totals" || rec["err"] != "disk full" {
		t.Errorf("record %v", rec)
	}
}

// What goes wrong is logged as a warning and still shows in the Activity
// list.
func TestRunnerWarnf(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(logHandler(&buf, "info", "plain")))
	t.Cleanup(func() { slog.SetDefault(old) })
	r := &runner{}
	r.logf("  grabbed [1] Film")
	r.warnf("could not send a notification: %v", "timeout")
	if out := buf.String(); !strings.Contains(out, "INFO  grabbed [1] Film\n") || !strings.Contains(out, "WARN  could not send a notification: timeout\n") {
		t.Errorf("log %q", out)
	}
	if st := r.Snapshot(); len(st.Log) != 2 || !strings.HasSuffix(st.Log[0], "could not send a notification: timeout") {
		t.Errorf("activity %q", st.Log)
	}
}

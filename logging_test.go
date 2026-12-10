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

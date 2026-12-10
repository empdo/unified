package main

// What unified logs goes through log/slog, to its output: in the container,
// the container's log, which Docker keeps and rotates. log_level picks what
// is written, log_format how. The runner's logf and warnf also keep the
// latest lines for the web UI's Activity list.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"unified/internal/config"
)

// setupLogging makes slog's default logger write as the config says, to
// standard error.
func setupLogging(c *config.Config) {
	slog.SetDefault(slog.New(logHandler(os.Stderr, c.LogLevel, c.LogFormat)))
}

// logHandler writes records of level at least level ("debug", "info", "warn"
// or "error"; "" is info) to w, as format says ("json", or "plain").
func logHandler(w io.Writer, level, format string) slog.Handler {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	}
	if strings.EqualFold(format, "json") {
		return slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l})
	}
	return &plainHandler{w: w, level: l, mu: &sync.Mutex{}}
}

// plainHandler writes a record as one line for people to read:
// "2026-12-10 14:03:12 WARN could not save transfer totals: disk full", with
// any attributes after it as key=value.
type plainHandler struct {
	w     io.Writer
	level slog.Level
	attrs []slog.Attr // from WithAttrs, already qualified by their groups
	group string      // prefix for attributes added from now on: "a.b."
	mu    *sync.Mutex // shared by the handlers derived from one, as is w
}

func (h *plainHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }

func (h *plainHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	fmt.Fprintf(&b, "%s %-5s %s", t.Format("2006-01-02 15:04:05"), r.Level, r.Message)
	write := func(a slog.Attr, prefix string) {
		writeAttr(&b, a, prefix)
	}
	for _, a := range h.attrs {
		write(a, "")
	}
	r.Attrs(func(a slog.Attr) bool {
		write(a, h.group)
		return true
	})
	b.WriteByte('\n')
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.w, b.String())
	return err
}

// writeAttr writes an attribute as " key=value", a group as its members.
func writeAttr(b *strings.Builder, a slog.Attr, prefix string) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p += a.Key + "."
		}
		for _, m := range a.Value.Group() {
			writeAttr(b, m, p)
		}
		return
	}
	v := a.Value.String()
	if v == "" || strings.ContainsAny(v, " \t\n\"=") {
		v = fmt.Sprintf("%q", v)
	}
	fmt.Fprintf(b, " %s%s=%s", prefix, a.Key, v)
}

func (h *plainHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	n := *h
	n.attrs = slices.Clone(h.attrs)
	for _, a := range attrs {
		if h.group != "" {
			a = slog.Group(strings.TrimSuffix(h.group, "."), a)
		}
		n.attrs = append(n.attrs, a)
	}
	return &n
}

func (h *plainHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	n := *h
	n.group = h.group + name + "."
	return &n
}

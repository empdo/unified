package engine

import (
	"context"
	"log/slog"
)

// torrentLogger returns the logger for the torrent library. The library is
// chatty and logs routine things at info and warn (a peer that hung up, a
// tracker that did not answer), which are no news to the person running
// unified, so all of it goes to the program's log at debug level, marked
// lib=torrent. log_level = debug shows it; the other levels do not.
func torrentLogger() *slog.Logger {
	return slog.New(debugHandler{})
}

// debugHandler passes records to the default logger's handler as they are
// made, not as it was when the engine started, lowered to debug level. ops
// are the With and WithGroup calls made on it, replayed on that handler.
type debugHandler struct {
	ops []func(slog.Handler) slog.Handler
}

func (h debugHandler) target() slog.Handler {
	t := slog.Default().Handler().WithAttrs([]slog.Attr{slog.String("lib", "torrent")})
	for _, op := range h.ops {
		t = op(t)
	}
	return t
}

func (h debugHandler) Enabled(ctx context.Context, _ slog.Level) bool {
	return slog.Default().Handler().Enabled(ctx, slog.LevelDebug)
}

func (h debugHandler) Handle(ctx context.Context, r slog.Record) error {
	t := h.target()
	if !t.Enabled(ctx, slog.LevelDebug) {
		return nil
	}
	r.Level = slog.LevelDebug
	return t.Handle(ctx, r)
}

func (h debugHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return h.with(func(t slog.Handler) slog.Handler { return t.WithAttrs(attrs) })
}

func (h debugHandler) WithGroup(name string) slog.Handler {
	return h.with(func(t slog.Handler) slog.Handler { return t.WithGroup(name) })
}

func (h debugHandler) with(op func(slog.Handler) slog.Handler) slog.Handler {
	ops := append(append([]func(slog.Handler) slog.Handler(nil), h.ops...), op)
	return debugHandler{ops: ops}
}

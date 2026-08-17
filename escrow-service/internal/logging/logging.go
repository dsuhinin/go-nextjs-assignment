// Package logging provides a configurable structured slog logger and helpers to
// carry a request-scoped logger through context.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

type ctxKey struct{}

// Config controls how the logger is built. Zero values are filled with sane
// defaults by New, so an empty Config yields a JSON info-level logger on stdout.
type Config struct {
	Level   slog.Level // minimum level to emit (default: info)
	Format  string     // "json" or "text" (default: json)
	Service string     // added as a "service" attribute on every line
	Output  io.Writer  // where logs go (default: os.Stdout)
}

// ConfigFromEnv reads logger settings from the environment:
//
//	LOG_LEVEL   debug | info | warn | error   (default info)
//	LOG_FORMAT  json | text                   (default json)
func ConfigFromEnv(service string) Config {
	return Config{
		Level:   ParseLevel(os.Getenv("LOG_LEVEL")),
		Format:  os.Getenv("LOG_FORMAT"),
		Service: service,
	}
}

// New builds a structured logger from cfg.
func New(cfg Config) *slog.Logger {
	out := cfg.Output
	if out == nil {
		out = os.Stdout
	}
	opts := &slog.HandlerOptions{Level: cfg.Level}

	var handler slog.Handler
	if strings.EqualFold(cfg.Format, "text") {
		handler = slog.NewTextHandler(out, opts)
	} else {
		handler = slog.NewJSONHandler(out, opts)
	}

	logger := slog.New(handler)
	if cfg.Service != "" {
		logger = logger.With("service", cfg.Service)
	}
	return logger
}

// ParseLevel maps a string (e.g. "debug") to an slog.Level, defaulting to info.
func ParseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// IntoContext returns a copy of ctx carrying the given logger.
func IntoContext(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, ctxKey{}, logger)
}

// FromContext returns the logger stored in ctx, or the default logger if none.
func FromContext(ctx context.Context) *slog.Logger {
	if logger, ok := ctx.Value(ctxKey{}).(*slog.Logger); ok {
		return logger
	}
	return slog.Default()
}

// Package logging builds the structured JSON logger used by every Hive
// subcommand. JSON on stdout keeps logs machine-parseable for the container
// runtime while staying readable in a terminal.
package logging

import (
	"log/slog"
	"os"
)

// New returns a JSON slog logger at the given level tagged with the service
// name. Callers may add further attributes (env, version) with With.
func New(level slog.Level, service string) *slog.Logger {
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	return slog.New(handler).With("service", service)
}

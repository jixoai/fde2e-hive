// Package migrations embeds the Hive Go baseline migrations into the binary.
//
// The embedded filesystem is passed to the goose provider in internal/db, so a
// deployed static binary never needs a migrations directory on disk. Down
// migrations are embedded too (used only by local resets, never by deploy).
package migrations

import "embed"

// FS is the embedded migration set (server/db/migrations/*.sql).
//
//go:embed *.sql
var FS embed.FS

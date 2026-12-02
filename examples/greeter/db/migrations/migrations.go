// Package migrations holds the database migrations, applied at startup by
// postgres.DB.Migrate.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS

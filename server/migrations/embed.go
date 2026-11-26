// Package migrations holds the SQL migration files of the Baton database.
package migrations

import "embed"

// FS contains every migration file in this directory.
//
//go:embed *.sql
var FS embed.FS

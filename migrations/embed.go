// Package migrations embeds SQL migration files applied at startup.
// Files are named NNNN_description.sql and applied in lexicographic order.
package migrations

import "embed"

// FS contains all migration SQL files.
//
//go:embed *.sql
var FS embed.FS

// Package migrations embeds the ordered SQL migrations. Files are applied in
// name order and recorded with a checksum; an applied file must never change.
package migrations

import "embed"

// FS holds the *.sql migration files.
//
//go:embed *.sql
var FS embed.FS

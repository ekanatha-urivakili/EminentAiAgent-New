package migrations

import "embed"

// FS embeds all SQL migration files so the gateway or migrate command can apply them deterministically.
//
//go:embed *.sql
var FS embed.FS

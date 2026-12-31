package migrations

import "embed"

// Files contains the versioned SQL migration files in this directory.
//
//go:embed *.sql
var Files embed.FS

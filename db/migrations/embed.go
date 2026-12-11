package migrations

import "embed"

//go:embed *.sql
var FS embed.FS

//go:embed ordinary_compose/*.sql
var OrdinaryComposeFS embed.FS

//go:embed source_recovery/*.sql
var SourceRecoveryFS embed.FS

package migrations

import "embed"

//go:embed *.sql
var FS embed.FS

//go:embed ordinary_compose/*.sql
var OrdinaryComposeFS embed.FS

//go:embed source_recovery/*.sql
var SourceRecoveryFS embed.FS

//go:embed s3_v2/*.sql
var S3V2FS embed.FS

//go:embed trash_v2/*.sql
var TrashV2FS embed.FS

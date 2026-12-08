package deploy

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/sourceretirement"
)

// SourceLaunchContinuationAccess supplies the existing authenticated database access.
type SourceLaunchContinuationAccess struct {
	App                       *pgxpool.Pool
	Owner                     *pgxpool.Pool
	VerifyEnrollment          func(context.Context, sourceretirement.DomainIdentity, string) ([32]byte, error)
	VerifyCompletedEnrollment func(context.Context, sourceretirement.DomainIdentity, string) ([32]byte, error)
	Close                     func()
}

// SourceLaunchContinuation identifies a prepared, closed registration.
type SourceLaunchContinuation struct {
	RecoveryID string `json:"recovery_id"`
	Revision   int64  `json:"revision"`
	Status     string `json:"status"`
}

//go:build linux

package deploy

import (
	"context"
	"os"

	"github.com/google/uuid"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/store"
)

// VerifyComposeSourceRecoveryNamespace checks the admitted successor's actual
// local marker using the stock administrator credential. The controller must
// already have checked this RID against the completed independent authority.
func VerifyComposeSourceRecoveryNamespace(ctx context.Context, rid string) error {
	id, err := uuid.Parse(rid)
	if ctx == nil || err != nil || id == uuid.Nil || id.String() != rid ||
		os.Getuid() != composeNamespaceUID || os.Geteuid() != composeNamespaceUID ||
		os.Getgid() != composeNamespaceGID || os.Getegid() != composeNamespaceGID {
		return ErrComposeLocalNamespace
	}
	password, err := readComposeNamespacePassword(composeNamespacePasswordPath)
	if err != nil {
		return ErrComposeLocalNamespace
	}
	defer clear(password)
	pool, err := openComposePostgres(ctx, composePostgresEndpoint{Host: composeDatabaseHost,
		Port: composeDatabasePort, Database: composeDatabaseName, Role: composeAdminRole, Password: string(password)})
	if err != nil {
		return ErrComposeLocalNamespace
	}
	defer pool.Close()
	admission, err := readSourceAdmission(ctx, pool)
	if err != nil || admission == nil || admission.RecoveryID != rid || admission.Generation <= 1 || admission.Mode != "active" {
		return ErrComposeLocalNamespace
	}
	repository := store.NewPostgresLocalBlobRepository(pool, nil, nil)
	namespace, err := repository.LoadLocalNamespace(ctx, composeNamespaceRoot)
	if err != nil || namespace.SourceRecoveryID == nil || *namespace.SourceRecoveryID != rid || namespace.AdmissionState != "active" {
		return ErrComposeLocalNamespace
	}
	blob, err := attachments.NewLocalBlobStore(ctx, composeNamespaceRoot, repository)
	if err != nil || blob.Close() != nil {
		return ErrComposeLocalNamespace
	}
	return nil
}

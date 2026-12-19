//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"reflect"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/sourceenrollment"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store/migrate"
)

func sourceRestoreSeal(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, request sourceRestoreRequest, capture sourceretirement.RecoveryCapture, endpoint [32]byte, c sourceRestoreCredentials, binding sourceretirement.RecoveryBinding, bootstrap, reader *pgxpool.Pool, provision, witness, recovery *sourceretirement.Authority) error {
	begin, err := sourceRestoreBeginJSON(p, capture, endpoint)
	if err != nil {
		return errSourceRestore
	}
	for {
		status, err := recovery.ReadRecovery(ctx, p.RecoveryID)
		if err != nil || status.Generation != capture.Generation+1 || status.EndpointDigest != endpoint {
			return errSourceRestore
		}
		if err := sourceRestoreCheckEvidenceRecord(p, begin); err != nil {
			return err
		}
		if status.Phase == "recovering" {
			if _, err := sourceRestoreProjectC85(ctx, app, p, begin); err != nil {
				return err
			}
			head, err := sourceRestoreReconcile(ctx, app, p, witness, recovery, capture, begin)
			if err != nil {
				return err
			}
			namespace, err := sourceRestoreNamespace(ctx, app, p, begin)
			if err != nil {
				return err
			}
			if sealed, err := recovery.SealCoverage(ctx, p.RecoveryID, namespace); err != nil ||
				sealed.EndpointDigest != endpoint || sourceRestoreCompareSeal(p, capture, head, sealed) != nil ||
				*sealed.NamespaceHandoffDigest != namespace {
				return errSourceRestore
			}
			continue
		}
		evidence, err := sourceRestoreCredentialManifest(p, c, status, binding)
		if err != nil {
			return err
		}
		if status.Phase == "coverage_sealed" {
			if err := sourceRestoreVerifyCoverage(ctx, app, p, witness, capture, begin, status); err != nil {
				return err
			}
			if err := sourceRestoreProducerRole(ctx, bootstrap, p, c, status, binding); err != nil {
				return err
			}
			if err := provision.BindPrincipal(ctx, c.Producer.Principal, "producer", status.Generation, ""); err != nil {
				return errSourceRestore
			}
			if err := sourceRestoreStageAPP(ctx, app, p, c, status, binding); err != nil {
				return err
			}
			if err := recovery.StageCredentials(ctx, p.RecoveryID, evidence.Principals, evidence.Commitments, evidence.Fingerprints, evidence.Manifest); err != nil {
				return errSourceRestore
			}
			continue
		}
		if status.CredentialManifestDigest == nil || status.CoverageSeal == nil || status.NamespaceHandoffDigest == nil {
			return errSourceRestore
		}
		var next string
		var proof [32]byte
		switch status.Phase {
		case "credentials_staged":
			stage, err := sourceRestoreStageC85(ctx, app, p, request, c, status)
			if err != nil {
				return err
			}
			next, proof = "witness_activated", sourceRestorePhaseProof(status, "witness_activated", stage)
		case "witness_activated":
			var activation []byte
			if err := app.QueryRow(ctx, `select record_platform_internal.source_compose_recovery_activate($1)`, p.RecoveryID).Scan(&activation); err != nil || len(activation) != 32 || [32]byte(activation) == [32]byte{} {
				return errSourceRestore
			}
			next, proof = "app_active_login_closed", [32]byte(activation)
		case "app_active_login_closed":
			if err := sourceRestoreProjectCredentials(p, c, status, binding, p.deployment()); err != nil {
				return err
			}
			if err := sourceRestoreVerifySealedFiles(ctx, app, p, c, status, p.deployment()); err != nil {
				return err
			}
			next, proof = "credentials_published", sourceRestorePhaseProof(status, "credentials_published", evidence.Manifest[:])
		case "credentials_published":
			if err := sourceRestoreOpenAPP(ctx, app, p, c, status, binding); err != nil {
				return err
			}
			if err := sourceRestoreAuthenticateAPP(ctx, app, c); err != nil {
				return err
			}
			next, proof = "logins_open", sourceRestorePhaseProof(status, "logins_open", evidence.Manifest[:])
		case "logins_open":
			if err := sourceRestoreAuthenticateAPP(ctx, app, c); err != nil {
				return err
			}
			if err := sourceRestoreVerifySealedFiles(ctx, app, p, c, status, p.deployment()); err != nil {
				return err
			}
			next, proof = "completed", sourceRestorePhaseProof(status, "completed", evidence.Manifest[:])
		case "completed":
			if err := sourceRestoreProducerRole(ctx, bootstrap, p, c, status, binding); err != nil {
				return err
			}
			return sourceRestoreCompletedCheck(p, capture, endpoint, c, reader, witness, recovery)(ctx, app, p, p.deployment())
		default:
			return errSourceRestore
		}
		if _, err := recovery.AdvanceRecovery(ctx, p.RecoveryID, status.Phase, next, *status.CoverageSeal, *status.CredentialManifestDigest, proof); err != nil {
			return errSourceRestore
		}
	}
}

func sourceRestoreStageC85(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, request sourceRestoreRequest, c sourceRestoreCredentials, status sourceretirement.RecoveryStatus) ([]byte, error) {
	var previousCenter, previousProcessor, manifestRaw []byte
	err := app.QueryRow(ctx, `select (anchor->'previous_launch'->>'center_binding')::bytea,
		(anchor->'previous_launch'->>'processor_binding')::bytea,h.manifest_digest
		from record_platform_internal.source_compose_recovery_read() cross join public.app_acl_manifest_head h where h.singleton`).Scan(&previousCenter, &previousProcessor, &manifestRaw)
	if err != nil || len(manifestRaw) != 32 {
		return nil, errSourceRestore
	}
	center, err := sourceRestoreLaunchWire(ctx, p, status, previousCenter, "center", "/usr/local/bin/houfeng-center")
	if err != nil {
		return nil, err
	}
	processor, err := sourceRestoreLaunchWire(ctx, p, status, previousProcessor, "content-processor", "/usr/local/bin/houfeng-content-processor")
	if err != nil {
		return nil, err
	}
	entries := sourceRestoreAPPEntries(c)
	commitments := make(map[string]string, len(entries))
	for i, purpose := range []string{"runtime", "admin", "worker", "migrator", "authority"} {
		digest := sourceenrollment.CredentialCommitment(purpose, entries[i].Principal, entries[i].Password)
		commitments[purpose] = hex.EncodeToString(digest[:])
	}
	stage, err := json.Marshal(struct {
		RecoveryID               string            `json:"recovery_id"`
		CoverageSeal             string            `json:"coverage_seal"`
		CredentialManifestDigest string            `json:"credential_manifest_digest"`
		NamespaceHandoffDigest   string            `json:"namespace_handoff_digest"`
		CredentialCommitments    map[string]string `json:"credential_commitments"`
		CenterBinding            string            `json:"center_binding"`
		ProcessorBinding         string            `json:"processor_binding"`
	}{p.RecoveryID, hex.EncodeToString(status.CoverageSeal[:]), hex.EncodeToString(status.CredentialManifestDigest[:]), hex.EncodeToString(status.NamespaceHandoffDigest[:]), commitments, hex.EncodeToString(center), hex.EncodeToString(processor)})
	if err != nil {
		return nil, errSourceRestore
	}
	var revision int64
	if err := app.QueryRow(ctx, `select record_platform_internal.source_compose_recovery_stage($1::jsonb)`, stage).Scan(&revision); err != nil || revision <= 0 {
		return nil, errSourceRestore
	}
	binding := sourceRestoreAuthorityBinding(p, status, [32]byte(manifestRaw))
	if err := sourceRestoreStageFiles(ctx, p, request.ReaderDatabaseURL, previousCenter, previousProcessor, center, processor, binding, c.Authority.Password); err != nil {
		return nil, err
	}
	var durable []byte
	if err := app.QueryRow(ctx, `select stage::text from record_platform_internal.source_compose_recovery_read()
		where stage->'request'=$1::jsonb and (stage->>'launch_revision')::bigint=$2`, stage, revision).Scan(&durable); err != nil || len(durable) == 0 {
		return nil, errSourceRestore
	}
	return durable, nil
}

func sourceRestoreLaunchWire(ctx context.Context, p sourceRestorePrepared, status sourceretirement.RecoveryStatus, predecessor []byte, kind, executable string) ([]byte, error) {
	value, err := recordbirth.DecodeLaunchBinding(predecessor)
	if err != nil || value.ProcessKind != kind || value.DeploymentID != p.Summary.Bundle.Identity.DeploymentID || value.BirthInstalled ||
		value.SourceGeneration+1 != status.Generation || value.Witness != sourceRestoreDomain(p.Summary.Source.Witness) {
		return nil, errSourceRestore
	}
	digest, err := restoreImageExecutableDigest(ctx, p.TargetImage, executable)
	if err != nil || !sourceCaptureHashPattern.MatchString(digest) {
		return nil, errSourceRestore
	}
	value.SourceGeneration = status.Generation
	if _, err := hex.Decode(value.BinaryDigest[:], []byte(digest)); err != nil {
		return nil, errSourceRestore
	}
	return recordbirth.EncodeLaunchBinding(value)
}

func sourceRestoreAuthorityBinding(p sourceRestorePrepared, status sourceretirement.RecoveryStatus, manifest [32]byte) recordauthority.ComposeRecoveryCredentialBinding {
	return recordauthority.ComposeRecoveryCredentialBinding{RecoveryID: p.RecoveryID, Generation: status.Generation,
		Application: sourceRestoreDomain(p.Application), Witness: sourceRestoreDomain(p.Summary.Source.Witness),
		ApplicationManifest: manifest, CredentialManifest: *status.CredentialManifestDigest}
}

func sourceRestoreVerifySealedFiles(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, credentials sourceRestoreCredentials, status sourceretirement.RecoveryStatus, root string) error {
	var manifest, center, processor []byte
	err := app.QueryRow(ctx, `select (stage->>'manifest')::bytea,decode(stage->'request'->>'center_binding','hex'),
		decode(stage->'request'->>'processor_binding','hex') from record_platform_internal.source_compose_recovery_read()`).Scan(&manifest, &center, &processor)
	if err != nil || len(manifest) != 32 || status.CredentialManifestDigest == nil {
		return errSourceRestore
	}
	for _, item := range []struct {
		name, kind string
		wire       []byte
	}{{"birth-launch.json", "center", center}, {"birth-launch-processor.json", "content-processor", processor}} {
		var binding recordbirth.LaunchBinding
		switch root {
		case p.deployment():
			binding, _, err = recordbirth.ReadArchivedLaunchBinding(p.directory(), item.kind)
		case p.Target:
			binding, _, err = recordbirth.ReadPublishedLaunchBinding(filepath.Join(root, "data", "center-config", item.name), item.kind)
		default:
			return errSourceRestore
		}
		if err != nil {
			return errSourceRestore
		}
		actual, err := recordbirth.EncodeLaunchBinding(binding)
		if err != nil || !bytes.Equal(actual, item.wire) {
			return errSourceRestore
		}
	}
	return sourceRestoreVerifyAuthorityCredential(p, credentials, sourceRestoreAuthorityBinding(p, status, [32]byte(manifest)), *status.CredentialManifestDigest, filepath.Join(root, "data", "records-authority"))
}

func sourceRestoreCompletedVerifier(ctx context.Context, reader *pgxpool.Pool, witness *sourceretirement.Authority, p sourceRestorePrepared, intent sourceRestoreIntent, capture sourceretirement.RecoveryCapture) (sourceRestoreVerifyCompleted, func(), error) {
	credentials, present, err := sourceRestoreReadCredentials(p)
	if err != nil || !present {
		return nil, nil, errSourceRestore
	}
	endpoint, err := sourceRestoreEndpoint(p, intent)
	if err != nil {
		return nil, nil, err
	}
	begin, err := sourceRestoreBeginJSON(p, capture, endpoint)
	if err != nil || sourceRestoreCheckEvidenceRecord(p, begin) != nil {
		return nil, nil, errSourceRestore
	}
	config := reader.Config()
	config.ConnConfig.User, config.ConnConfig.Password = credentials.Recovery.Principal, credentials.Recovery.Password
	platformmigrate.PinSourceRecoverySession(config)
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, nil, errSourceRestore
	}
	recovery, err := sourceretirement.NewAuthority(pool, capture.Witness)
	if err != nil {
		pool.Close()
		return nil, nil, errSourceRestore
	}
	return sourceRestoreCompletedCheck(p, capture, endpoint, credentials, reader, witness, recovery), pool.Close, nil
}

func sourceRestoreCompletedCheck(p sourceRestorePrepared, capture sourceretirement.RecoveryCapture, endpoint [32]byte, credentials sourceRestoreCredentials, reader *pgxpool.Pool, witness, recovery *sourceretirement.Authority) sourceRestoreVerifyCompleted {
	return func(ctx context.Context, app *pgx.Conn, current sourceRestorePrepared, root string) error {
		if !reflect.DeepEqual(current, p) || sourceRestorePostgresAnchor(root, p) != nil {
			return errSourceRestore
		}
		status, err := recovery.ReadRecovery(ctx, p.RecoveryID)
		if err != nil || status.Phase != "completed" || status.Generation != capture.Generation+1 || status.EndpointDigest != endpoint ||
			status.CoverageSeal == nil || status.CredentialManifestDigest == nil || status.NamespaceHandoffDigest == nil {
			return errSourceRestore
		}
		if err := sourceRestoreVerifyProducer(ctx, reader, capture.Witness, credentials.Producer, status); err != nil {
			return err
		}
		binding, err := recovery.ReadRecoveryBinding(ctx, p.RecoveryID)
		if err != nil || !sourceRestoreBindingMatches(p, credentials, binding) {
			return errSourceRestore
		}
		if _, err := sourceRestoreCredentialManifest(p, credentials, status, binding); err != nil {
			return err
		}
		enrolled, err := witness.ReadApplicationEnrollment(ctx, capture.DeploymentID)
		if err != nil || enrolled.Generation != status.Generation || enrolled.Application != sourceRestoreDomain(p.Application) || enrolled.ActivationDigest == nil {
			return errSourceRestore
		}
		begin, err := sourceRestoreBeginJSON(p, capture, endpoint)
		if err != nil {
			return err
		}
		if err := sourceRestoreCheckEvidenceRecord(p, begin); err != nil {
			return err
		}
		tx, err := app.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return errSourceRestore
		}
		defer tx.Rollback(ctx)
		var manifestRaw []byte
		var exact bool
		err = tx.QueryRow(ctx, `select (stage->>'manifest')::bytea,
			anchor->'request'=$1::jsonb and (receipt->>'acknowledgement')::bytea=$2
			and s.deployment_id=$3 and s.recovery_id=$4 and s.generation=$5 and s.mode='active'
			and s.coverage_seal=$6 and s.credential_manifest_digest=$7 and s.namespace_handoff_digest=$8
			from record_platform_internal.source_compose_recovery_read() cross join public.source_authority_admission s where s.singleton`,
			begin, enrolled.ActivationDigest[:], capture.DeploymentID, p.RecoveryID, int64(status.Generation), status.CoverageSeal[:], status.CredentialManifestDigest[:], status.NamespaceHandoffDigest[:],
		).Scan(&manifestRaw, &exact)
		if err != nil || !exact || len(manifestRaw) != 32 {
			return errSourceRestore
		}
		if _, err := migrate.VerifySourceRecoveryC85InTransaction(ctx, tx, p.Manifest, [32]byte(manifestRaw), nil); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return errSourceRestore
		}
		if err := sourceRestoreVerifyAPP(ctx, app, p, credentials, true); err != nil {
			return err
		}
		if err := sourceRestoreVerifyProjectedCredentials(p, credentials, status, binding, root); err != nil {
			return err
		}
		return sourceRestoreVerifySealedFiles(ctx, app, p, credentials, status, root)
	}
}

func sourceRestoreVerifyProducer(ctx context.Context, reader *pgxpool.Pool, domain sourceretirement.DomainIdentity, credential sourceRestoreCredential, status sourceretirement.RecoveryStatus) error {
	config := reader.Config()
	config.ConnConfig.User, config.ConnConfig.Password = credential.Principal, credential.Password
	platformmigrate.PinSourceRecoverySession(config)
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return errSourceRestore
	}
	defer pool.Close()
	authority, err := sourceretirement.NewAuthority(pool, domain)
	if err != nil {
		return errSourceRestore
	}
	observed, err := authority.Snapshot(ctx)
	if err != nil || observed.Mode != "active" || !observed.HandoffCompleted || observed.Generation != status.Generation || observed.RecoveryID != status.ID {
		return errSourceRestore
	}
	return nil
}

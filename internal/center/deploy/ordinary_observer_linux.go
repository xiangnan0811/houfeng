//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/store/migrate"
)

// The root controller uses this strictly read-only observer before fencing and
// after reconnecting to the isolated database. The validated parser rejects
// ambient PG/SSL overrides rather than changing process-wide environment.
func ordinaryOpenControlObserver(ctx context.Context, address, password, operationID string) (*pgx.Conn, ordinaryPhysicalDatabase, error) {
	var physical ordinaryPhysicalDatabase
	if ctx == nil || net.ParseIP(address) == nil || !validComposePassword(password) || !fenceRID.MatchString(operationID) {
		return nil, physical, errOrdinaryUpgrade
	}
	connectionURL := &url.URL{Scheme: "postgres", User: url.UserPassword(composeBootstrapRole, password), Host: net.JoinHostPort(address, strconv.Itoa(int(composeDatabasePort))), Path: "/" + composeDatabaseName, RawQuery: "sslmode=disable"}
	poolConfig, err := platformmigrate.ParseSourceAuthorityPostgresConfig(connectionURL.String())
	if err != nil {
		return nil, physical, errOrdinaryUpgrade
	}
	config := poolConfig.ConnConfig
	if config.RuntimeParams == nil {
		config.RuntimeParams = make(map[string]string)
	}
	digest := sha256.Sum256([]byte(operationID))
	application := "hf-cold-control-" + hex.EncodeToString(digest[:8])
	config.RuntimeParams["application_name"] = application
	config.RuntimeParams["default_transaction_read_only"] = "on"
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, physical, errOrdinaryUpgrade
	}
	var role, sessionRole, observedAddress, readOnly, actualApplication string
	var recovering bool
	err = conn.QueryRow(ctx, `select (select system_identifier::text from pg_catalog.pg_control_system()), (select oid from pg_catalog.pg_database where datname=current_database()), pg_postmaster_start_time(), current_user::text, session_user::text, host(inet_server_addr()), current_setting('transaction_read_only'), current_setting('application_name'), pg_is_in_recovery()`).Scan(&physical.SystemIdentifier, &physical.DatabaseOID, &physical.PostmasterStarted, &role, &sessionRole, &observedAddress, &readOnly, &actualApplication, &recovering)
	systemID, parseErr := strconv.ParseUint(physical.SystemIdentifier, 10, 64)
	if err != nil || parseErr != nil || systemID == 0 || physical.DatabaseOID == 0 || physical.PostmasterStarted.IsZero() || role != composeBootstrapRole || sessionRole != composeBootstrapRole || net.ParseIP(observedAddress) == nil || !net.ParseIP(observedAddress).Equal(net.ParseIP(address)) || readOnly != "on" || actualApplication != application || recovering {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = conn.Close(closeCtx)
		cancel()
		return nil, ordinaryPhysicalDatabase{}, errOrdinaryUpgrade
	}
	return conn, physical, nil
}

func ordinaryCloseControlObserver(conn *pgx.Conn) {
	if conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}

const (
	ordinaryPredecessorC80      = "c80-exact"
	ordinaryPredecessorC81      = "c81-current"
	ordinaryPredecessorC81Exact = "c81-exact"
	ordinaryPredecessorC82Exact = "c82-exact"
	ordinaryPredecessorC83Exact = "c83-exact"
	ordinaryPredecessorC84Exact = "c84-exact"
	ordinaryPredecessorC85Exact = "c85-exact"
	ordinaryPredecessorC87Exact = "c87-exact"
	ordinaryPredecessorC88Exact = "c88-exact"
	ordinaryPredecessorC89Exact = "c89-exact"
	ordinaryPredecessorC90Exact = "c90-exact"
	ordinaryPredecessorC91Exact = "c91-exact"
)

// A missing source table is acceptable only for the registered exact C80
// migration ledger and catalog. The checks share one read-only snapshot.
func ordinaryObservePredecessorClass(ctx context.Context, conn *pgx.Conn) (string, error) {
	catalog, err := ordinaryObservePredecessorCatalog(ctx, conn)
	return catalog.class, err
}

type ordinaryObservedCatalog struct {
	class      string
	head       [32]byte
	previous   [32]byte
	legacyC84  bool
	currentC85 bool
	legacyC85  bool
	currentC87 bool
	legacyC87  bool
	currentC88 bool
	legacyC88  bool
	currentC89 bool
	legacyC89  bool
	currentC90 bool
	legacyC90  bool
	currentC91 bool
	legacyC91  bool
	currentC92 bool
}

func ordinaryObservePredecessorCatalog(ctx context.Context, conn *pgx.Conn) (ordinaryObservedCatalog, error) {
	var catalog ordinaryObservedCatalog
	if ctx == nil || conn == nil {
		return catalog, errOrdinaryUpgrade
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return catalog, errOrdinaryUpgrade
	}
	defer tx.Rollback(ctx)
	var sourceExists, birthExists bool
	if err := tx.QueryRow(ctx, `select to_regclass('public.source_authority_admission') is not null,to_regclass('record_platform_internal.record_birth_lineage') is not null`).Scan(&sourceExists, &birthExists); err != nil {
		return catalog, errOrdinaryUpgrade
	}
	if sourceExists {
		var present bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from public.source_authority_admission)`).Scan(&present); err != nil || present {
			return catalog, errOrdinaryUpgrade
		}
		if birthExists {
			if err := tx.QueryRow(ctx, `select exists(select 1 from record_platform_internal.record_birth_lineage)`).Scan(&present); err != nil || present {
				return catalog, errOrdinaryUpgrade
			}
		}
	} else {
		var partial bool
		if birthExists || tx.QueryRow(ctx, `select exists(select 1 from unnest(array[
			'public.source_application_principals', 'public.source_retirement_barriers',
			'public.source_retirement_outbox', 'public.source_retirement_pins',
			'public.source_retirement_coverage_unknown',
			'record_platform_internal.record_birth_keys', 'record_platform_internal.record_birth_bindings',
			'record_platform_internal.record_birth_enabled', 'record_platform_internal.record_birth_launch_state',
			'record_platform_internal.record_birth_allocations', 'record_platform_internal.record_birth_checkpoint_head',
			'record_platform_internal.record_birth_checkpoints'
		]) as n(name) where to_regclass(n.name) is not null)`).Scan(&partial) != nil || partial {
			return catalog, errOrdinaryUpgrade
		}
	}
	var currentEndpoint, c87Endpoint, c88Endpoint, c89Endpoint, c90Endpoint, c91Endpoint, c92Endpoint bool
	if err := tx.QueryRow(ctx, `select exists(select 1 from public.schema_migrations where name >= '0084' collate "C"), exists(select 1 from public.schema_migrations where name >= '0087' collate "C"), exists(select 1 from public.schema_migrations where name >= '0088' collate "C"), exists(select 1 from public.schema_migrations where name >= '0089' collate "C"), exists(select 1 from public.schema_migrations where name >= '0090' collate "C"), exists(select 1 from public.schema_migrations where name >= '0091' collate "C"), exists(select 1 from public.schema_migrations where name >= '0092' collate "C")`).Scan(&currentEndpoint, &c87Endpoint, &c88Endpoint, &c89Endpoint, &c90Endpoint, &c91Endpoint, &c92Endpoint); err != nil {
		return catalog, errOrdinaryUpgrade
	}
	var snapshot migrate.OrdinaryComposeAppACLSnapshot
	if c92Endpoint {
		snapshot, err = migrate.ReadOrdinaryComposeC92SnapshotInTransaction(ctx, tx)
		catalog.currentC92 = err == nil && !snapshot.LegacyC84 && !snapshot.LegacyC85 && !snapshot.LegacyC87 && !snapshot.LegacyC88 && !snapshot.LegacyC89 && !snapshot.LegacyC90 && !snapshot.LegacyC91
	} else if c91Endpoint {
		snapshot, err = migrate.ReadOrdinaryComposeC91SnapshotInTransaction(ctx, tx)
		catalog.currentC91 = err == nil && !snapshot.LegacyC84 && !snapshot.LegacyC85 && !snapshot.LegacyC87 && !snapshot.LegacyC88 && !snapshot.LegacyC89 && !snapshot.LegacyC90
		catalog.legacyC91 = catalog.currentC91
	} else if c90Endpoint {
		snapshot, err = migrate.ReadOrdinaryComposeC90SnapshotInTransaction(ctx, tx)
		catalog.currentC90 = err == nil && !snapshot.LegacyC84 && !snapshot.LegacyC85 && !snapshot.LegacyC87 && !snapshot.LegacyC88 && !snapshot.LegacyC89
		catalog.legacyC90 = catalog.currentC90
	} else if c89Endpoint {
		snapshot, err = migrate.ReadOrdinaryComposeC89SnapshotInTransaction(ctx, tx)
		catalog.currentC89 = err == nil && !snapshot.LegacyC84 && !snapshot.LegacyC85 && !snapshot.LegacyC87 && !snapshot.LegacyC88
		catalog.legacyC89 = catalog.currentC89
	} else if c88Endpoint {
		snapshot, err = migrate.ReadOrdinaryComposeC88SnapshotInTransaction(ctx, tx)
		catalog.currentC88 = err == nil && !snapshot.LegacyC84 && !snapshot.LegacyC85 && !snapshot.LegacyC87
		catalog.legacyC88 = catalog.currentC88
	} else if c87Endpoint {
		snapshot, err = migrate.ReadOrdinaryComposeC87SnapshotInTransaction(ctx, tx)
		catalog.currentC87 = err == nil && !snapshot.LegacyC84 && !snapshot.LegacyC85
		catalog.legacyC87 = catalog.currentC87
	} else if currentEndpoint {
		snapshot, err = migrate.ReadOrdinaryComposeC85SnapshotInTransaction(ctx, tx)
		catalog.legacyC84 = snapshot.LegacyC84
		catalog.currentC85 = err == nil && !snapshot.LegacyC84
		catalog.legacyC85 = catalog.currentC85
	} else {
		snapshot, err = migrate.ReadOrdinaryComposeAppACLSnapshotInTransaction(ctx, tx)
	}
	if err != nil || snapshot.LegacyC80 != !sourceExists || snapshot.Manifest.Head == nil || len(snapshot.Manifest.Manifests) == 0 {
		return catalog, errOrdinaryUpgrade
	}
	catalog.class = ordinaryPredecessorC81
	if snapshot.LegacyC80 {
		catalog.class = ordinaryPredecessorC80
	} else if snapshot.LegacyC81 {
		catalog.class = ordinaryPredecessorC81Exact
	} else if snapshot.LegacyC82 {
		catalog.class = ordinaryPredecessorC82Exact
	} else if snapshot.LegacyC83 {
		catalog.class = ordinaryPredecessorC83Exact
	}
	catalog.head = snapshot.Manifest.Head.ManifestDigest
	catalog.previous = snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1].PreviousManifestDigest
	if err := tx.Commit(ctx); err != nil {
		return ordinaryObservedCatalog{}, errOrdinaryUpgrade
	}
	return catalog, nil
}

// After C81 convergence both tables must exist and contain no installation.
func ordinaryObserverRequireCurrentSourceAbsent(ctx context.Context, conn *pgx.Conn) error {
	if ctx == nil || conn == nil {
		return errOrdinaryUpgrade
	}
	var source, birth, sourcePresent, birthPresent bool
	if err := conn.QueryRow(ctx, `select to_regclass('public.source_authority_admission') is not null,to_regclass('record_platform_internal.record_birth_lineage') is not null`).Scan(&source, &birth); err != nil || !source || !birth {
		return errOrdinaryUpgrade
	}
	if err := conn.QueryRow(ctx, `select exists(select 1 from public.source_authority_admission),exists(select 1 from record_platform_internal.record_birth_lineage)`).Scan(&sourcePresent, &birthPresent); err != nil || sourcePresent || birthPresent {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryObserverRequireIntentSourceAbsent(ctx context.Context, conn *pgx.Conn, intent ordinaryUpgradeIntent) error {
	catalog, err := ordinaryObservePredecessorCatalog(ctx, conn)
	if err != nil {
		return errOrdinaryUpgrade
	}
	if catalog.currentC85 && intent.Predecessor.CatalogClass != ordinaryPredecessorC84Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC85Exact && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC81 && ordinaryIntentC85(intent)) {
		return errOrdinaryUpgrade
	}
	if catalog.currentC87 && intent.Predecessor.CatalogClass != ordinaryPredecessorC84Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC85Exact && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC87Exact && (ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent))) && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC81 && ordinaryIntentC87(intent)) {
		return errOrdinaryUpgrade
	}
	if catalog.currentC88 && intent.Predecessor.CatalogClass != ordinaryPredecessorC84Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC85Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC87Exact && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC88Exact && (ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent))) && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC81 && ordinaryIntentC88(intent)) {
		return errOrdinaryUpgrade
	}
	if catalog.currentC89 && intent.Predecessor.CatalogClass != ordinaryPredecessorC84Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC85Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC87Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC88Exact && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC89Exact && (ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent))) && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC81 && ordinaryIntentC89(intent)) {
		return errOrdinaryUpgrade
	}
	if catalog.currentC90 && intent.Predecessor.CatalogClass != ordinaryPredecessorC84Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC85Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC87Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC88Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC89Exact && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC90Exact && (ordinaryIntentC91(intent) || ordinaryIntentC92(intent))) && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC81 && ordinaryIntentC90(intent)) {
		return errOrdinaryUpgrade
	}
	if catalog.currentC91 && intent.Predecessor.CatalogClass != ordinaryPredecessorC84Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC85Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC87Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC88Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC89Exact && intent.Predecessor.CatalogClass != ordinaryPredecessorC90Exact && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC91Exact && ordinaryIntentC92(intent)) && !(intent.Predecessor.CatalogClass == ordinaryPredecessorC81 && ordinaryIntentC91(intent)) {
		return errOrdinaryUpgrade
	}
	if catalog.currentC92 && !(ordinaryIntentC92(intent) && ((ordinaryPinnedPredecessor(intent.Predecessor.CatalogClass) && ordinaryPredecessorSupportsTarget(intent.Predecessor.CatalogClass, 92)) || intent.Predecessor.CatalogClass == ordinaryPredecessorC81)) {
		return errOrdinaryUpgrade
	}
	switch intent.Predecessor.CatalogClass {
	case ordinaryPredecessorC80:
		if catalog.class != ordinaryPredecessorC80 && catalog.class != ordinaryPredecessorC81 {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC81:
		if catalog.class != ordinaryPredecessorC81 || ordinaryIntentC85(intent) != catalog.currentC85 || ordinaryIntentC87(intent) != catalog.currentC87 || ordinaryIntentC88(intent) != catalog.currentC88 || ordinaryIntentC89(intent) != catalog.currentC89 || ordinaryIntentC90(intent) != catalog.currentC90 || ordinaryIntentC91(intent) != catalog.currentC91 || ordinaryIntentC92(intent) != catalog.currentC92 {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC81Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !((catalog.class == ordinaryPredecessorC81Exact && bytes.Equal(catalog.head[:], pinned)) || (catalog.class == ordinaryPredecessorC81 && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC82Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !((catalog.class == ordinaryPredecessorC82Exact && bytes.Equal(catalog.head[:], pinned)) || (catalog.class == ordinaryPredecessorC81 && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC83Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !((catalog.class == ordinaryPredecessorC83Exact && bytes.Equal(catalog.head[:], pinned)) || (catalog.class == ordinaryPredecessorC81 && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC84Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !((catalog.legacyC84 && bytes.Equal(catalog.head[:], pinned)) || (((ordinaryIntentC85(intent) && catalog.currentC85) || (ordinaryIntentC87(intent) && catalog.currentC87) || (ordinaryIntentC88(intent) && catalog.currentC88) || (ordinaryIntentC89(intent) && catalog.currentC89) || (ordinaryIntentC90(intent) && catalog.currentC90) || (ordinaryIntentC91(intent) && catalog.currentC91) || (ordinaryIntentC92(intent) && catalog.currentC92)) && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC85Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !(ordinaryIntentC87(intent) || ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent)) || !((catalog.legacyC85 && bytes.Equal(catalog.head[:], pinned)) || ((catalog.currentC87 || catalog.currentC88 || catalog.currentC89 || catalog.currentC90 || catalog.currentC91 || catalog.currentC92) && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC87Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !(ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent)) || !((catalog.legacyC87 && bytes.Equal(catalog.head[:], pinned)) || ((catalog.currentC88 || catalog.currentC89 || catalog.currentC90 || catalog.currentC91 || catalog.currentC92) && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC88Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !(ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent)) || !((catalog.legacyC88 && bytes.Equal(catalog.head[:], pinned)) || ((catalog.currentC89 || catalog.currentC90 || catalog.currentC91 || catalog.currentC92) && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC89Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !(ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent)) || !((catalog.legacyC89 && bytes.Equal(catalog.head[:], pinned)) || ((catalog.currentC90 || catalog.currentC91 || catalog.currentC92) && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC90Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !(ordinaryIntentC91(intent) || ordinaryIntentC92(intent)) || !((catalog.legacyC90 && bytes.Equal(catalog.head[:], pinned)) || ((catalog.currentC91 || catalog.currentC92) && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	case ordinaryPredecessorC91Exact:
		pinned, err := hex.DecodeString(intent.Predecessor.CatalogManifestSHA256)
		if err != nil || len(pinned) != 32 || !ordinaryIntentC92(intent) || !((catalog.legacyC91 && bytes.Equal(catalog.head[:], pinned)) || (catalog.currentC92 && bytes.Equal(catalog.previous[:], pinned))) {
			return errOrdinaryUpgrade
		}
	default:
		return errOrdinaryUpgrade
	}
	return nil
}

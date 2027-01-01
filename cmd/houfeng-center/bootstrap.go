package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"houfeng/internal/center/accessadmin"
	"houfeng/internal/center/activity"
	"houfeng/internal/center/agentupgrade"
	centerapp "houfeng/internal/center/app"
	"houfeng/internal/center/attachments"
	"houfeng/internal/center/auth"
	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/config"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/enrollment"
	centerevidence "houfeng/internal/center/evidence"
	centerhttp "houfeng/internal/center/http"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/ids"
	incidentservice "houfeng/internal/center/incidents"
	"houfeng/internal/center/installer"
	"houfeng/internal/center/ipquality"
	"houfeng/internal/center/notify"
	"houfeng/internal/center/portability"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordcollaboration"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/recordreadiness"
	centerrecords "houfeng/internal/center/records"
	"houfeng/internal/center/recordsearch"
	"houfeng/internal/center/retention"
	"houfeng/internal/center/runtimefacts"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store"
	"houfeng/internal/center/store/migrate"
	"houfeng/internal/center/subscriptioncosts"
	"houfeng/internal/center/syncing"
	"houfeng/internal/center/vpsoverview"
)

type appRunner interface {
	Run(context.Context) error
}

type postgresDB interface {
	Close()
	Pool() *pgxpool.Pool
	MaxConns() int32
}

type bootstrapDeps struct {
	backupFence                 *backupfence.Participant
	openPostgres                func(context.Context, string) (postgresDB, error)
	applyMigrations             func(context.Context, postgresDB) error
	admitRuntime                func(context.Context, postgresDB) error
	admitOrdinaryC92            func(context.Context, postgresDB) error
	loadRuntimeLaunch           func(string, string) (recordbirth.LaunchBinding, [32]byte, error)
	verifyRuntimeLaunch         func(context.Context, *pgxpool.Pool, *recordbirth.PostgresAuthority, recordbirth.LaunchBinding) error
	newRecordAdmissionGate      func(config.CenterConfig) (store.AdmissionGate, error)
	ensureSearchGeneration      func(context.Context, postgresDB) error
	ensureActivityGeneration    func(context.Context, postgresDB) error
	newActivityProjectionWorker func(*pgxpool.Pool, string) (centerapp.Worker, error)
	newReceiverHealthObserver   func(context.Context, *pgxpool.Pool) (centerapp.Worker, error)
	newSubjectActivityHandler   func(
		*pgxpool.Pool,
		*store.PostgresVPSAssetRepository,
		*store.PostgresMonitoringInstanceRepository,
		*store.PostgresTargetRepository,
		[]byte,
	) (http.Handler, error)
	newVPSOverviewHandler func(
		*pgxpool.Pool,
		*store.PostgresVPSAssetRepository,
		*store.PostgresVPSMonitoringInstanceLinkRepository,
		*store.PostgresIPQualityRepository,
		*store.PostgresSettingsRepository,
		*store.PostgresSubscriptionRepository,
		*store.PostgresAssetServiceRepository,
		*store.PostgresAssetDomainRepository,
		*store.PostgresMonitoringInstanceRepository,
		*store.PostgresTargetRepository,
		[]byte,
		bool,
	) (http.Handler, error)
	seedInitialUser               func(context.Context, auth.UserRepository, config.CenterConfig) error
	newSessionRepository          func(*pgxpool.Pool, []byte) (auth.SessionRepository, error)
	newIncidentNotifier           func(centersettings.NotificationSettingsSource) incidentservice.Notifier
	newRouter                     func(centerhttp.RouterOptions) http.Handler
	newApp                        func(string, http.Handler, ...centerapp.Worker) appRunner
	recordPlatformAdmissionGate   store.AdmissionGate
	recordSubjectTombstoneWitness *pgxpool.Pool
}

type pgxPostgresDB struct {
	pool *pgxpool.Pool
}

type recordCollaborationRuntime struct {
	watchesHandler             http.Handler
	inboxHandler               http.Handler
	portabilityHandler         http.Handler
	clientCleanup              *store.PostgresRecordClientCleanupRepository
	projectionWorker           *recordcollaboration.NotificationProjectionWorker
	searchRebuildWorker        *recordsearch.RebuildWorker
	activityDeletionAdapter    recorddeletion.Adapter
	portabilityDeletionAdapter recorddeletion.Adapter
	ordinaryReadiness          *recordreadiness.OrdinaryEvaluator
	comparisonHealthWorker     centerapp.Worker
	trashReader                handlers.RecordTrashReader
	trashPolicy                recordTrashRuntime
	closeBlob                  func()
}

func bootstrapCenter(ctx context.Context, cfg config.CenterConfig, version string, deps bootstrapDeps) (appRunner, func(), error) {
	started := time.Now()
	deps = deps.withDefaults()
	if os.Getenv(attachments.ManagedLocalBootEnv) == "true" && cfg.RecordPlatformMode != config.RecordPlatformModeRuntimeAdmission {
		return nil, nil, errors.New("managed local boot requires runtime launch admission")
	}

	databaseURL := cfg.DatabaseURL
	var launch recordbirth.LaunchBinding
	var launchDigest [32]byte
	if cfg.RecordPlatformMode == config.RecordPlatformModeRuntimeAdmission {
		var err error
		launch, launchDigest, err = deps.loadRuntimeLaunch(cfg.BirthLaunchFile, "center")
		if err != nil {
			return nil, nil, fmt.Errorf("load record birth launch: %w", err)
		}
		if launch.ProcessKind != "center" || launch.DeploymentID == "" || launch.DeploymentID != cfg.RecordDeploymentID {
			return nil, nil, errors.New("record birth launch deployment mismatch")
		}
		if os.Getenv(attachments.ManagedLocalBootEnv) == "true" {
			if _, err := attachments.ReadManagedLocalBootRuntime(launch.DeploymentID); err != nil {
				return nil, nil, fmt.Errorf("managed local boot receipt: %w", err)
			}
		}
		databaseURL, err = recordbirth.WithRuntimeLaunch(databaseURL, launchDigest)
		if err != nil {
			return nil, nil, fmt.Errorf("bind record birth launch to APP connection: %w", err)
		}
	}
	db, err := deps.openPostgres(ctx, databaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("open postgres: %w", err)
	}
	var birthAuthority recordbirth.Authority
	var birthReader recordbirth.ContinuityReader
	var closeBirthReader func()
	var closeBirth func()
	var closeBlob func()
	var closeOnce sync.Once
	cleanup := func() {
		closeOnce.Do(func() {
			if closeBlob != nil {
				closeBlob()
			}
			if closeBirth != nil {
				closeBirth()
			}
			if closeBirthReader != nil {
				closeBirthReader()
			}
			if witness := deps.recordSubjectTombstoneWitness; witness != nil && witness != db.Pool() {
				witness.Close()
			}
			db.Close()
		})
	}
	transferred := false
	defer func() {
		if !transferred {
			cleanup()
		}
	}()
	if deps.recordSubjectTombstoneWitness == nil {
		witnessURL := strings.TrimSpace(os.Getenv("HOUFENG_DELETION_WITNESS_DATABASE_URL"))
		witnessApplication := config.DeploymentSettingApplicationInactive
		if witnessURL != "" {
			witnessApplication = config.DeploymentSettingApplicationStartup
		}
		cfg.DeploymentSettings = cfg.DeploymentSettings.WithConfiguredOnly(
			"HOUFENG_DELETION_WITNESS_DATABASE_URL",
			config.DeploymentSettingGroupDatabase,
			witnessApplication,
			witnessURL != "",
		)
		if witnessURL != "" {
			witnessPool, err := pgxpool.New(ctx, witnessURL)
			if err != nil {
				return nil, nil, fmt.Errorf("open deletion witness: %w", err)
			}
			deps.recordSubjectTombstoneWitness = witnessPool
		}
	}

	var hostIOEnabled bool
	switch cfg.RecordPlatformMode {
	case config.RecordPlatformModeLegacy:
		if err := deps.applyMigrations(ctx, db); err != nil {
			return nil, nil, fmt.Errorf("apply migrations: %w", err)
		}
	case config.RecordPlatformModeRuntimeAdmission:
		admit := deps.admitRuntime
		if deletionWorkerWired(os.Getenv("HOUFENG_RECORD_DELETION_WORKER_WIRED"), cfg.Attachment.BlobBackend, launch) {
			admit = deps.admitOrdinaryC92
			hostIOEnabled = true // Only the admitted ordinary C92 profile has the four columns.
		}
		if err := admit(ctx, db); err != nil {
			return nil, nil, fmt.Errorf("admit app runtime: %w", err)
		}
	default:
		return nil, nil, fmt.Errorf("unknown record-platform mode %d", cfg.RecordPlatformMode)
	}
	if cfg.RecordPlatformMode == config.RecordPlatformModeRuntimeAdmission {
		var reader *recordbirth.PostgresAuthority
		var readerPool *pgxpool.Pool
		if launch.BirthInstalled {
			reader, readerPool, err = openProductionBirthReader(ctx, cfg, db.Pool(), deps.recordSubjectTombstoneWitness)
			if err != nil {
				return nil, nil, fmt.Errorf("open record birth continuity reader: %w", err)
			}
			closeBirthReader = readerPool.Close
			birthReader = reader
		}
		if err := deps.verifyRuntimeLaunch(ctx, db.Pool(), reader, launch); err != nil {
			return nil, nil, fmt.Errorf("verify record birth launch: %w", err)
		}
		if launch.BirthInstalled {
			var birthPool *pgxpool.Pool
			birthAuthority, birthPool, err = openProductionBirthAuthority(ctx, cfg, db.Pool(), deps.recordSubjectTombstoneWitness, readerPool)
			if err != nil {
				return nil, nil, fmt.Errorf("open record birth authority: %w", err)
			}
			if birthPool != nil {
				closeBirth = birthPool.Close
			}
		}
	} else {
		// Preserve the legacy configuration rejection without opening W2.
		if _, _, err := openProductionBirthAuthority(ctx, cfg, db.Pool(), deps.recordSubjectTombstoneWitness, nil); err != nil {
			return nil, nil, fmt.Errorf("open record birth authority: %w", err)
		}
	}
	// The search projector only writes published or building generations, so one
	// has to exist before the first record commits or nothing would be indexed.
	if err := deps.ensureSearchGeneration(ctx, db); err != nil {
		return nil, nil, err
	}
	// The activity worker waits when no generation is active, so a fresh install
	// needs one before the first pass or nothing would be projected.
	if err := deps.ensureActivityGeneration(ctx, db); err != nil {
		return nil, nil, err
	}

	monitoringInstanceRepo := store.NewPostgresMonitoringInstanceRepositoryWithTokenHMACKey(db.Pool(), cfg.SessionHMACKey)
	targetRepo := store.NewPostgresTargetRepository(db.Pool())
	providerRepo := store.NewPostgresProviderRepository(db.Pool())
	vpsAssetRepo := store.NewPostgresVPSAssetRepository(db.Pool())
	assetDomainRepo := store.NewPostgresAssetDomainRepository(db.Pool())
	assetServiceRepo := store.NewPostgresAssetServiceRepository(db.Pool())
	assetRelationRepo := store.NewPostgresAssetRelationRepository(db.Pool())
	vpsFollowupRepo := store.NewPostgresVPSFollowupRepository(db.Pool())
	vpsMaintenanceRepo := store.NewPostgresVPSMaintenanceRepository(db.Pool())
	assetLifecycleRepo := store.NewPostgresAssetLifecycleRepository(db.Pool())
	ipQualityRepo := store.NewPostgresIPQualityRepository(db.Pool())
	subscriptionRepo := store.NewPostgresSubscriptionRepository(db.Pool())
	subscriptionCostRepo := store.NewPostgresSubscriptionCostRepository(db.Pool())
	vpsMonitoringInstanceLinkRepo := store.NewPostgresVPSMonitoringInstanceLinkRepository(db.Pool())
	renewalDecisionRepo := store.NewPostgresRenewalDecisionRepository(db.Pool())
	runtimeFactsRepo := store.NewPostgresRuntimeFactsRepository(db.Pool())
	incidentRepo := store.NewPostgresIncidentRepository(db.Pool())
	deploymentDefaults := centersettings.DeploymentDefaults{
		Telegram: centersettings.TelegramSettings{
			BotToken: cfg.TelegramBotToken,
			ChatID:   cfg.TelegramChatID,
		},
		IncidentSweepIntervalSeconds: centersettings.NormalizeIncidentSweepInterval(cfg.IncidentSweepInterval),
		IncidentSweepSource:          cfg.IncidentSweepSource,
	}
	dashboardRepo := store.NewPostgresDashboardRepository(db.Pool(), deploymentDefaults)
	commandAuditRepo := store.NewPostgresCommandAuditRepository(db.Pool())
	assetDecisionRepo := store.NewPostgresAssetDecisionRepository(db.Pool())
	settingsRepo := store.NewPostgresSettingsRepository(db.Pool(), deploymentDefaults)
	retentionRepo := store.NewPostgresRetentionRepository(db.Pool())
	retentionWorker := retention.NewWorker(retentionRepo, settingsRepo, slog.Default(), retention.DefaultWorkerInterval)
	intelligenceWorker, err := ipquality.NewIntelligenceWorker(ipQualityRepo, settingsRepo, slog.Default())
	if err != nil {
		return nil, nil, fmt.Errorf("initialize IP quality intelligence worker: %w", err)
	}
	receiverHealthObserver, err := deps.newReceiverHealthObserver(ctx, db.Pool())
	if err != nil {
		return nil, nil, fmt.Errorf("initialize receiver health: %w", err)
	}
	sparklinesRepo := store.NewPostgresMonitoringInstanceSparklinesRepository(db.Pool())
	runtimeSummariesRepo := store.NewPostgresMonitoringInstanceRuntimeSummariesRepository(db.Pool())
	targetSparklinesRepo := store.NewPostgresTargetSparklinesRepository(db.Pool())
	snapshotReader := incidentservice.NewPostgresSnapshotReader(db.Pool())
	enrollmentSvc := enrollment.NewService(monitoringInstanceRepo)
	syncRepo := store.NewPostgresSyncRepositoryWithTokenHMACKey(db.Pool(), cfg.SessionHMACKey)
	upgradeSvc, err := agentupgrade.New(db.Pool(), os.Getenv("HOUFENG_AGENT_UPGRADE_SIGNING_KEY_FILE"), os.Getenv("HOUFENG_AGENT_RELEASE_REPO"), cfg.SessionHMACKey)
	if err != nil {
		return nil, nil, fmt.Errorf("initialize agent upgrades: %w", err)
	}
	upgradeSvc.SetSyncTokenVerifier(syncRepo.MatchesUpgradeSyncToken)
	syncRepo.SetAgentUpgradeExchange(upgradeSvc.Exchange)
	streamHub := runtimefacts.NewStreamHub()
	notifier := deps.newIncidentNotifier(settingsRepo)
	subscriptionDispatcher := incidentservice.NewSettingsAwareNotificationDispatcher(
		settingsRepo,
		func(botToken, chatID string) incidentservice.Notifier {
			return notify.NewTelegramNotifier(botToken, chatID)
		},
		func(webhookURL string) incidentservice.Notifier {
			return notify.NewFeishuNotifier(webhookURL)
		},
	)
	subscriptionCostSvc := subscriptioncosts.NewService(subscriptionCostRepo, settingsRepo, map[string]subscriptioncosts.ExchangeRateProvider{
		string(centersettings.SubscriptionExchangeRateProviderFrankfurter): subscriptioncosts.NewFrankfurterProvider(nil),
		string(centersettings.SubscriptionExchangeRateProviderFixer):       subscriptioncosts.NewSettingsAwareFixerProvider(nil, settingsRepo),
	})
	exchangeRateWorker := subscriptioncosts.NewExchangeRateWorker(subscriptionCostSvc, slog.Default(), subscriptioncosts.DefaultExchangeRateWorkerInterval)
	subscriptionReminderSvc := subscriptioncosts.NewReminderService(subscriptionCostRepo, settingsRepo, subscriptionDispatcher, slog.Default())
	subscriptionReminderWorker := subscriptioncosts.NewReminderWorker(subscriptionReminderSvc, subscriptioncosts.DefaultReminderWorkerInterval)
	incidentSvc := incidentservice.NewSettingsBackedService(
		monitoringInstanceRepo,
		targetRepo,
		snapshotReader,
		incidentRepo,
		notifier,
		settingsRepo,
		slog.Default(),
		5*time.Second,
		time.Duration(deploymentDefaults.IncidentSweepIntervalSeconds)*time.Second,
	)
	ipQualityCollectRequests := ipquality.NewCollectRequests(func() (string, error) { return ids.New("ipqc") })
	incidentTasks := handlers.NewSyncIncidentTasks(incidentSvc, db.MaxConns())
	receiver, _ := receiverHealthObserver.(*store.ReceiverHealthObserver)
	diag := &centerDiagnostics{
		started: started, version: version, pool: db.Pool(), receiver: receiver, retention: retentionWorker,
		storage: store.NewDiagnosticSampler(db.Pool()), local: diagnostics.NewLocal(upgradeSvc.ReleaseCache()),
	}
	incidentSvc.SetDiagnostics(&diag.alerts)
	incidentSvc.SetHeartbeatReceiver(func() incidentservice.HeartbeatReceiverSnapshot {
		snapshot := receiver.DiagnosticSnapshot()
		return incidentservice.HeartbeatReceiverSnapshot{
			Status: snapshot.Status, CheckedAt: snapshot.CheckedAt, HealthySince: snapshot.HealthySince,
			LastFault: snapshot.LastFault, LastFaultAt: snapshot.LastFaultAt,
		}
	})
	incidentTasks.SetDiagnostics(&diag.alerts)
	syncSvc := syncing.NewService(syncRepo, syncing.NewCompositePostSyncProcessor(nil, streamHub)).
		WithIPQualityCollectCoordinator(ipQualityCollectRequests)

	userRepo := store.NewPostgresUserRepository(db.Pool())
	sessionRepo, err := deps.newSessionRepository(db.Pool(), cfg.SessionHMACKey)
	if err != nil {
		return nil, nil, fmt.Errorf("create session repository: %w", err)
	}
	if err := deps.seedInitialUser(ctx, userRepo, cfg); err != nil {
		return nil, nil, fmt.Errorf("seed initial user: %w", err)
	}
	authSvc := auth.New(userRepo, sessionRepo, auth.Options{
		SessionTTL:         cfg.SessionTTL,
		Now:                time.Now,
		PasswordBcryptCost: cfg.PasswordBcryptCost,
	})
	accessAdminSvc := accessadmin.New(store.NewPostgresAccessAdminRepository(db.Pool()), accessadmin.Options{
		Now:                time.Now,
		PasswordBcryptCost: cfg.PasswordBcryptCost,
	})
	scopeRepo := store.NewPostgresRecordAuthorizationRepository(db.Pool())
	sessionCleanup := auth.NewSessionCleanupWorker(sessionRepo, slog.Default(), auth.DefaultSessionCleanupInterval)
	authMiddleware := func(next http.Handler) http.Handler {
		return centerhttp.RequireSameOrigin(cfg.PublicBaseURL)(centerhttp.RequireSession(authSvc, scopeRepo)(next))
	}
	recordsEnabled := cfg.RecordPlatformMode == config.RecordPlatformModeRuntimeAdmission
	runtimeCapabilities := handlers.RuntimeCapabilities{
		Records:     recordsEnabled,
		Comparison:  recordsEnabled && cfg.ComparisonEnabled,
		Portability: recordsEnabled && cfg.PortabilityEnabled,
	}
	if recordsEnabled && nilBootstrapAdmissionGate(deps.recordPlatformAdmissionGate) {
		gate, gateErr := deps.newRecordAdmissionGate(cfg)
		if gateErr != nil {
			return nil, nil, fmt.Errorf("create record platform admission gate: %w", gateErr)
		}
		deps.recordPlatformAdmissionGate = gate
	}
	var recordsHandler http.Handler
	var recordSearchHandler http.Handler
	var subjectActivityHandler http.Handler
	var vpsOverviewHandler http.Handler
	var recordActionsHandler http.Handler
	var recordCommentsHandler http.Handler
	var collaborationRuntime recordCollaborationRuntime
	var recordDraftsHandler http.Handler
	var recordDeletionsHandler http.Handler
	var evidenceHandler http.Handler
	var attachmentUploadsHandler http.Handler
	var attachmentsHandler http.Handler
	var evidenceMaintenance *centerevidence.MaintenanceWorker
	if recordsEnabled {
		var workerBinding *deletionworker.Binding
		if deletionWorkerWired(os.Getenv("HOUFENG_RECORD_DELETION_WORKER_WIRED"), cfg.Attachment.BlobBackend, launch) {
			workerBinding = &deletionworker.Binding{DeploymentID: launch.DeploymentID, LaunchSHA256: launchDigest}
		}
		reservedKeyPaths := comparisonReservedKeyPaths(&cfg)
		recordsHandler, recordSearchHandler, recordActionsHandler, recordCommentsHandler, recordDraftsHandler, recordDeletionsHandler, evidenceHandler,
			attachmentUploadsHandler, attachmentsHandler, collaborationRuntime, evidenceMaintenance, err = newRecordsHTTPHandlers(
			ctx,
			db.Pool(),
			vpsAssetRepo,
			monitoringInstanceRepo,
			targetRepo,
			cfg.Attachment,
			productionEvidenceSources{
				IPQuality: ipQualityRepo, Monitoring: runtimeFactsRepo, Events: incidentRepo,
				SubscriptionCosts: subscriptionCostRepo, CommandAudits: commandAuditRepo,
			},
			deps.recordPlatformAdmissionGate,
			cfg,
			deps.recordSubjectTombstoneWitness,
			birthReader,
			birthAuthority,
			comparisonRuntimeConfig{
				Enabled:          cfg.ComparisonEnabled,
				AdmissionBudget:  cfg.ComparisonAdmissionBudget,
				IntentKeyring:    cfg.ComparisonIntentKeyring,
				IntentKeyID:      cfg.ComparisonIntentKeyID,
				ReservedKeyPaths: reservedKeyPaths,
			},
			workerBinding,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("create records handlers: %w", err)
		}
		closeBlob = collaborationRuntime.closeBlob
		runtimeCapabilities.PermanentDelete = collaborationRuntime.trashPolicy.issuer != nil
		subjectActivityHandler, err = deps.newSubjectActivityHandler(
			db.Pool(),
			vpsAssetRepo,
			monitoringInstanceRepo,
			targetRepo,
			cfg.SessionHMACKey,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("create subject activity handler: %w", err)
		}
	}
	vpsOverviewHandler, err = deps.newVPSOverviewHandler(
		db.Pool(),
		vpsAssetRepo,
		vpsMonitoringInstanceLinkRepo,
		ipQualityRepo,
		settingsRepo,
		subscriptionRepo,
		assetServiceRepo,
		assetDomainRepo,
		monitoringInstanceRepo,
		targetRepo,
		cfg.SessionHMACKey,
		recordsEnabled,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("create vps overview handler: %w", err)
	}

	var matrixObserver *matrixObserver
	var readiness func(context.Context) string
	if collaborationRuntime.trashPolicy.issuer != nil {
		matrixObserver = newMatrixObserver(collaborationRuntime.ordinaryReadiness)
		readiness = matrixObserver.state
	}
	trashPolicy := store.NewPostgresRecordTrashPolicyWithReadiness(db.Pool(), readiness)
	observedPolicy := &observedRecordTrashPolicy{policy: trashPolicy, observer: matrixObserver, worker: collaborationRuntime.trashPolicy.worker}
	var activation handlers.RecordTrashActivationControl
	if collaborationRuntime.trashPolicy.issuer != nil {
		activation = &recordTrashActivationControl{issuer: collaborationRuntime.trashPolicy.issuer, policy: trashPolicy, worker: collaborationRuntime.trashPolicy.worker, observer: matrixObserver}
	}
	backupClient := handlers.NewBackupClient("/run/houfeng-backup/manage.sock")
	router := deps.newRouter(centerhttp.RouterOptions{
		Version:                                   version,
		HostIOEnabled:                             hostIOEnabled,
		WebDistDir:                                cfg.WebDistDir,
		DashboardHandler:                          handlers.Dashboard(dashboardRepo),
		EventsHandler:                             handlers.Events(dashboardRepo),
		CommandAuditsHandler:                      handlers.CommandAudits(commandAuditRepo),
		IncidentsHandler:                          handlers.Incidents(incidentRepo),
		SettingsHandler:                           handlers.Settings(settingsRepo, exchangeRateWorker, deploymentDefaults),
		DeploymentSettingsHandler:                 handlers.DeploymentSettings(accessAdminSvc, cfg.DeploymentSettings),
		DiagnosticsHandler:                        handlers.CenterDiagnostics(accessAdminSvc, diag.snapshot),
		BackupSettingsHandler:                     handlers.Backups(accessAdminSvc, backupClient),
		RecordTrashSettingsHandler:                handlers.RecordTrashSettings(accessAdminSvc, observedPolicy, collaborationRuntime.trashReader),
		RecordTrashActivationHandler:              handlers.RecordTrashActivation(accessAdminSvc, activation),
		RecordTrashItemsHandler:                   handlers.RecordTrashItems(accessAdminSvc, trashPolicy, collaborationRuntime.trashReader),
		AgentUpgradesHandler:                      handlers.AgentUpgrades(upgradeSvc, cfg.PublicBaseURL, version, os.Getenv("HOUFENG_AGENT_RELEASE_REPO")),
		AgentUpgradeSetupHandler:                  handlers.AgentUpgradeSetup(upgradeSvc, cfg.PublicBaseURL),
		RecordsEnabled:                            runtimeCapabilities.Records,
		ComparisonEnabled:                         runtimeCapabilities.Comparison,
		PortabilityEnabled:                        runtimeCapabilities.Portability,
		RecordsHandler:                            recordsHandler,
		RecordSearchHandler:                       recordSearchHandler,
		SubjectActivityHandler:                    subjectActivityHandler,
		RecordActionsHandler:                      recordActionsHandler,
		RecordCommentsHandler:                     recordCommentsHandler,
		RecordWatchesHandler:                      collaborationRuntime.watchesHandler,
		RecordInboxHandler:                        collaborationRuntime.inboxHandler,
		RecordDraftsHandler:                       recordDraftsHandler,
		RecordDeletionsHandler:                    recordDeletionsHandler,
		RecordClientCleanupHandler:                handlers.RecordClientCleanupStream(collaborationRuntime.clientCleanup, authSvc),
		RecordClientCleanupReconcileHandler:       handlers.RecordClientCleanupReconcile(collaborationRuntime.clientCleanup),
		RecordPortabilityHandler:                  collaborationRuntime.portabilityHandler,
		EvidenceHandler:                           evidenceHandler,
		AttachmentUploadsHandler:                  attachmentUploadsHandler,
		AttachmentsHandler:                        attachmentsHandler,
		AssetDomainsCollectionHandler:             handlers.AssetDomainsCollection(assetDomainRepo),
		AssetServicesCollectionHandler:            handlers.AssetServicesCollection(assetServiceRepo),
		AssetServiceStatusHandler:                 handlers.AssetServiceStatus(assetServiceRepo),
		AssetDomainStatusHandler:                  handlers.AssetDomainStatus(assetDomainRepo),
		AssetDecisionOverviewHandler:              handlers.AssetDecisionOverview(assetDecisionRepo),
		AssetDecisionGroupsHandler:                handlers.AssetDecisionGroups(assetDecisionRepo),
		AssetDecisionGroupHandler:                 handlers.AssetDecisionGroup(assetDecisionRepo),
		AssetDecisionManualGroupsHandler:          handlers.AssetDecisionManualGroups(assetDecisionRepo),
		AssetDecisionManualGroupHandler:           handlers.AssetDecisionManualGroup(assetDecisionRepo),
		AssetDecisionScenarioTemplatesHandler:     handlers.AssetDecisionScenarioTemplates(assetDecisionRepo),
		AssetDecisionScenarioTemplateHandler:      handlers.AssetDecisionScenarioTemplate(assetDecisionRepo),
		AssetDecisionRecordsHandler:               handlers.AssetDecisionRecords(assetDecisionRepo),
		AssetDecisionRecordHandler:                handlers.AssetDecisionRecord(assetDecisionRepo),
		ProvidersCollectionHandler:                handlers.ProvidersCollection(providerRepo),
		ProviderItemHandler:                       handlers.ProviderItem(providerRepo),
		VPSCollectionHandler:                      handlers.VPSCollection(vpsAssetRepo, vpsMonitoringInstanceLinkRepo, assetLifecycleRepo, ipQualityRepo, settingsRepo),
		VPSItemHandler:                            handlers.VPSItem(vpsAssetRepo, vpsMonitoringInstanceLinkRepo, assetLifecycleRepo, ipQualityRepo, settingsRepo),
		VPSOverviewHandler:                        vpsOverviewHandler,
		VPSMonitoringInstancesHandler:             handlers.VPSMonitoringInstances(vpsMonitoringInstanceLinkRepo, monitoringInstanceRepo),
		VPSSubscriptionsHandler:                   handlers.VPSSubscriptions(subscriptionRepo, exchangeRateWorker),
		VPSTimelineHandler:                        handlers.VPSTimeline(renewalDecisionRepo),
		VPSExperienceLogsHandler:                  handlers.VPSExperienceLogs(renewalDecisionRepo),
		VPSDomainsHandler:                         handlers.VPSDomains(assetDomainRepo),
		VPSServicesHandler:                        handlers.VPSServices(assetServiceRepo),
		VPSServiceAssociationsHandler:             handlers.VPSAssetAssociations(assetRelationRepo, "service"),
		VPSDomainAssociationsHandler:              handlers.VPSAssetAssociations(assetRelationRepo, "domain"),
		VPSFollowupsHandler:                       handlers.VPSFollowups(vpsFollowupRepo),
		VPSMaintenanceHandler:                     handlers.VPSMaintenance(vpsMaintenanceRepo),
		VPSIPQualityHandler:                       handlers.VPSIPQuality(ipQualityRepo),
		VPSIPQualityCollectHandler:                handlers.VPSIPQualityCollect(vpsMonitoringInstanceLinkRepo, settingsRepo, ipQualityCollectRequests),
		VPSExtendValidityHandler:                  handlers.VPSExtendValidity(assetLifecycleRepo),
		VPSArchiveReviewHandler:                   handlers.VPSArchiveReview(assetLifecycleRepo),
		VPSArchiveHandler:                         handlers.VPSArchive(assetLifecycleRepo),
		VPSRestoreFromArchiveHandler:              handlers.VPSRestoreFromArchive(assetLifecycleRepo, exchangeRateWorker),
		AssetContextTargetsHandler:                handlers.AssetContextTargets(assetLifecycleRepo),
		SubscriptionsCollectionHandler:            handlers.SubscriptionsCollection(subscriptionRepo, subscriptionCostSvc, exchangeRateWorker),
		SubscriptionItemHandler:                   handlers.SubscriptionItem(subscriptionRepo, exchangeRateWorker),
		SubscriptionOverviewHandler:               handlers.SubscriptionOverview(subscriptionCostSvc),
		SubscriptionStatisticsHandler:             handlers.SubscriptionStatistics(subscriptionCostSvc),
		SubscriptionSettingsHandler:               handlers.SubscriptionSettings(subscriptionCostSvc, exchangeRateWorker),
		SubscriptionExchangeRateRefreshHandler:    handlers.SubscriptionExchangeRateRefresh(exchangeRateWorker),
		SubscriptionExchangeRateStatusHandler:     handlers.SubscriptionExchangeRateStatus(exchangeRateWorker),
		SubscriptionBudgetsHandler:                handlers.SubscriptionBudgets(subscriptionCostSvc),
		SubscriptionMonthlyBudgetsHandler:         handlers.SubscriptionMonthlyBudgets(subscriptionCostSvc),
		MonitoringInstancesCollectionHandler:      handlers.MonitoringInstancesCollection(monitoringInstanceRepo),
		MonitoringInstanceItemHandler:             handlers.MonitoringInstanceItem(monitoringInstanceRepo),
		MonitoringInstanceVPSHandler:              handlers.MonitoringInstanceVPS(vpsMonitoringInstanceLinkRepo),
		MonitoringInstanceRuntimeFactsHandler:     handlers.MonitoringInstanceRuntimeFacts(runtimeFactsRepo),
		MonitoringInstanceRuntimeStreamHandler:    handlers.MonitoringInstanceRuntimeStream(monitoringInstanceRepo, streamHub, authSvc),
		MonitoringInstanceRuntimeControlHandler:   handlers.MonitoringInstanceRuntimeControls(monitoringInstanceRepo),
		MonitoringInstanceManagementReviewHandler: handlers.MonitoringInstanceManagementReview(monitoringInstanceRepo),
		MonitoringInstancePhasesHandler:           handlers.MonitoringInstancePhases(monitoringInstanceRepo),
		MonitoringInstanceLifecycleRetireHandler:  handlers.MonitoringInstanceLifecycleRetire(monitoringInstanceRepo),
		MonitoringInstanceOnboardingHandler:       handlers.MonitoringInstanceOnboarding(monitoringInstanceRepo),
		MonitoringInstanceEnrollmentTokenHandler:  handlers.MonitoringInstanceEnrollmentToken(monitoringInstanceRepo),
		MonitoringInstanceInstallCommandHandler: handlers.MonitoringInstanceInstallCommand(monitoringInstanceRepo, handlers.InstallCommandOptions{
			PublicBaseURL:  cfg.PublicBaseURL,
			AgentVersion:   version,
			ReleaseRepo:    os.Getenv("HOUFENG_AGENT_RELEASE_REPO"),
			UpgradeService: upgradeSvc,
		}),
		MonitoringInstanceBindingConfirmRebindHandler: handlers.MonitoringInstanceBindingConfirmRebind(monitoringInstanceRepo),
		MonitoringInstanceBindingRejectPendingHandler: handlers.MonitoringInstanceBindingRejectPending(monitoringInstanceRepo),
		MonitoringInstanceBindingResetHandler:         handlers.MonitoringInstanceBindingReset(monitoringInstanceRepo),
		MonitoringInstanceSparklinesHandler:           handlers.MonitoringInstanceSparklines(sparklinesRepo),
		MonitoringInstanceRuntimeSummariesHandler:     handlers.MonitoringInstanceRuntimeSummaries(runtimeSummariesRepo),
		MonitoringInstanceActionsHandler:              handlers.MonitoringInstanceActions(monitoringInstanceRepo),
		MonitoringInstanceBatchHandler:                handlers.MonitoringInstanceBatch(monitoringInstanceRepo),
		TargetsCollectionHandler:                      handlers.TargetsCollection(targetRepo),
		TargetItemHandler:                             handlers.TargetItem(targetRepo),
		TargetProbeItemsHandler:                       handlers.TargetProbeItems(targetRepo),
		TargetRuntimeFactsHandler:                     handlers.TargetRuntimeFacts(runtimeFactsRepo),
		TargetRuntimeControlHandler:                   handlers.TargetRuntimeControls(targetRepo),
		TargetLifecycleReviewHandler:                  handlers.TargetLifecycleReview(targetRepo),
		TargetSparklinesHandler:                       handlers.TargetSparklines(targetSparklinesRepo),
		AgentEnrollHandler:                            handlers.AgentEnrollWithOptions(enrollmentSvc, handlers.AgentEndpointOptions{TrustedProxies: cfg.TrustedProxies}),
		AgentSyncHandler: handlers.AgentSyncWithOptions(syncSvc, handlers.AgentEndpointOptions{
			TrustedProxies: cfg.TrustedProxies,
			IncidentTasks:  incidentTasks,
			Diagnostics:    &diag.sync,
			ReceptionFailure: func(_ context.Context, reason string) {
				store.NoteReceiverHealthFault(reason)
			},
		}),
		InstallerScriptHandler: handlers.InstallerScript(installer.Script),
		AgentReleaseHandler:    handlers.MeasureAgentReleases(upgradeSvc.ReleaseCache(), &diag.sync),
		AuthLoginHandler: handlers.LoginWithOptions(authSvc, handlers.LoginOptions{
			TrustedProxies: cfg.TrustedProxies,
		}),
		AuthLogoutHandler:         handlers.Logout(authSvc),
		AuthMeHandler:             handlers.Me(authSvc, runtimeCapabilities),
		AuthChangePasswordHandler: handlers.ChangePassword(authSvc),
		AccessAdminHandler:        handlers.AccessAdmin(accessAdminSvc),
		AuthMiddleware:            authMiddleware,
	})
	router = centerhttp.SecurityHeaders(strings.HasPrefix(cfg.PublicBaseURL, "https://"))(router)
	router = centerhttp.RequireAllowedHost(cfg.PublicBaseURL)(router)

	router = centerhttp.BackupFenceWithDiagnostics(deps.backupFence, router, &diag.sync)
	workers := []centerapp.Worker{
		incidentSvc,
		retentionWorker,
		receiverHealthObserver,
		sessionCleanup,
		exchangeRateWorker,
		subscriptionReminderWorker,
		intelligenceWorker,
	}
	if recordsEnabled {
		if collaborationRuntime.trashPolicy.worker != nil {
			workers = append(workers, collaborationRuntime.trashPolicy.worker)
		}
		if collaborationRuntime.projectionWorker != nil {
			workers = append(workers, collaborationRuntime.projectionWorker)
		}
		if evidenceMaintenance != nil {
			workers = append(workers, evidenceMaintenance)
		}
		workers = append(workers, collaborationRuntime.searchRebuildWorker)

		activityOwnerID, err := ids.New("rao")
		if err != nil {
			return nil, nil, fmt.Errorf("mint activity projection owner id: %w", err)
		}
		activityWorker, err := deps.newActivityProjectionWorker(db.Pool(), activityOwnerID)
		if err != nil {
			return nil, nil, fmt.Errorf("create activity projection worker: %w", err)
		}
		workers = append(workers, activityWorker)
	}
	fencedWorkers := centerapp.FenceWorkers(deps.backupFence, workers)
	// Passive sampling has no effects to drain and remains available during backups.
	fencedWorkers = append(fencedWorkers, diag.storage, diag.local)
	// Each incident task holds its HTTP effect through completion. A freeze
	// drains those leases rather than cancelling and restarting the supervisor.
	fencedWorkers = append(fencedWorkers, incidentTasks)
	fencedWorkers = append(fencedWorkers, &backupHealthWorker{client: backupClient, dispatcher: subscriptionDispatcher, enabledMarker: "/run/houfeng-backup/automatic.enabled"})
	if matrixObserver != nil {
		fencedWorkers = append(fencedWorkers, matrixObserver)
	}
	if collaborationRuntime.comparisonHealthWorker != nil {
		// Health is read-only and must remain available while effects are frozen.
		fencedWorkers = append(fencedWorkers, collaborationRuntime.comparisonHealthWorker)
	}
	transferred = true
	return deps.newApp(cfg.HTTPAddr, router, fencedWorkers...), cleanup, nil
}

func newActivityExportReader(pool *pgxpool.Pool) (*activity.ExportReader, error) {
	namespace := activity.Namespace{ProjectID: "default"}
	repository, err := store.NewActivityProjectionRepository(pool)
	if err != nil {
		return nil, err
	}
	recordDomain, err := store.NewRecordDomainActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	monitoringEvents, err := store.NewMonitoringEventActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	commandAudits, err := store.NewCommandAuditActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	evidenceSource, err := store.NewEvidenceActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	assetHistory, err := store.NewAssetHistoryActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	return activity.NewExportReader(activity.ExportReaderDeps{
		HeadStore: repository,
		Pages:     repository,
		Adapters: []activity.ExportReadySourceAdapter{
			recordDomain, monitoringEvents, commandAudits, evidenceSource, assetHistory,
		},
	})
}

func newActivityProjectionWorker(pool *pgxpool.Pool, ownerID string) (*activity.Worker, error) {
	namespace := activity.Namespace{ProjectID: "default"}
	repository, err := store.NewActivityProjectionRepository(pool)
	if err != nil {
		return nil, err
	}
	recordDomain, err := store.NewRecordDomainActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	monitoringEvents, err := store.NewMonitoringEventActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	commandAudits, err := store.NewCommandAuditActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	evidence, err := store.NewEvidenceActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	assetHistory, err := store.NewAssetHistoryActivitySource(pool, namespace)
	if err != nil {
		return nil, err
	}
	projector, err := activity.NewProjector(activity.ProjectorOptions{
		Namespace: namespace,
		Adapters: []activity.SourceAdapter{
			recordDomain, monitoringEvents, commandAudits, evidence, assetHistory,
		},
		Checkpoints: repository,
		Publisher:   repository,
	})
	if err != nil {
		return nil, err
	}
	return activity.NewWorker(activity.WorkerOptions{
		Projector:   projector,
		Leases:      repository,
		Generations: repository,
		OwnerID:     ownerID,
		Logger:      slog.Default(),
	})
}

func newSubjectActivityHandler(
	pool *pgxpool.Pool,
	vpsRepository *store.PostgresVPSAssetRepository,
	monitoringInstanceRepository *store.PostgresMonitoringInstanceRepository,
	targetRepository *store.PostgresTargetRepository,
	sessionHMACKey []byte,
) (http.Handler, error) {
	subjects, err := centerrecords.NewSubjectAdapterRegistry([]centerrecords.SubjectSourceAdapter{
		store.NewVPSRecordSubjectAdapter(vpsRepository),
		store.NewMonitoringInstanceRecordSubjectAdapter(monitoringInstanceRepository),
		store.NewTargetRecordSubjectAdapter(targetRepository),
	})
	if err != nil {
		return nil, fmt.Errorf("subject registry: %w", err)
	}
	repository, err := store.NewActivityProjectionRepository(pool)
	if err != nil {
		return nil, err
	}
	codec, err := activity.NewCursorCodec(sessionHMACKey)
	if err != nil {
		return nil, fmt.Errorf("activity cursor codec: %w", err)
	}
	service, err := activity.NewService(
		repository,
		repository,
		store.NewActivityLiveSubjectResolver(subjects),
		codec,
	)
	if err != nil {
		return nil, err
	}
	return handlers.SubjectActivity(service), nil
}

func newVPSOverviewHandler(
	pool *pgxpool.Pool,
	vpsRepository *store.PostgresVPSAssetRepository,
	monitoringLinks *store.PostgresVPSMonitoringInstanceLinkRepository,
	ipQuality *store.PostgresIPQualityRepository,
	settingsRepository *store.PostgresSettingsRepository,
	subscriptionRepository *store.PostgresSubscriptionRepository,
	serviceRepository *store.PostgresAssetServiceRepository,
	domainRepository *store.PostgresAssetDomainRepository,
	monitoringInstanceRepository *store.PostgresMonitoringInstanceRepository,
	targetRepository *store.PostgresTargetRepository,
	sessionHMACKey []byte,
	recordsEnabled bool,
) (http.Handler, error) {
	sources, err := store.NewVPSOverviewRepository(
		vpsRepository, monitoringLinks, ipQuality, settingsRepository, subscriptionRepository,
		serviceRepository, domainRepository,
	)
	if err != nil {
		return nil, err
	}
	if !recordsEnabled {
		service, err := vpsoverview.NewService(sources, unavailableOverviewActivity{})
		if err != nil {
			return nil, err
		}
		return handlers.VPSOverview(service), nil
	}
	subjects, err := centerrecords.NewSubjectAdapterRegistry([]centerrecords.SubjectSourceAdapter{
		store.NewVPSRecordSubjectAdapter(vpsRepository),
		store.NewMonitoringInstanceRecordSubjectAdapter(monitoringInstanceRepository),
		store.NewTargetRecordSubjectAdapter(targetRepository),
	})
	if err != nil {
		return nil, fmt.Errorf("subject registry: %w", err)
	}
	repository, err := store.NewActivityProjectionRepository(pool)
	if err != nil {
		return nil, err
	}
	codec, err := activity.NewCursorCodec(sessionHMACKey)
	if err != nil {
		return nil, fmt.Errorf("activity cursor codec: %w", err)
	}
	activityService, err := activity.NewService(
		repository, repository, store.NewActivityLiveSubjectResolver(subjects), codec,
	)
	if err != nil {
		return nil, err
	}
	overviewService, err := vpsoverview.NewService(sources, activityService)
	if err != nil {
		return nil, err
	}
	return handlers.VPSOverview(overviewService), nil
}

// Core VPS management does not depend on Records admission. An explicitly
// unavailable activity section preserves that boundary without hiding the VPS.
type unavailableOverviewActivity struct{}

func (unavailableOverviewActivity) List(context.Context, activity.ListRequest) (activity.ListResult, error) {
	return activity.ListResult{}, vpsoverview.ErrActivityDisabled
}

func newProductionWitnessedRecordSubjectTombstoneSource(
	cfg config.CenterConfig,
	local *pgxpool.Pool,
	witness *pgxpool.Pool,
) (*store.WitnessedRecordSubjectTombstoneReader, *sourceretirement.Authority, error) {
	authority, err := configuredSourceAuthority(local, witness)
	if err != nil {
		return nil, nil, err
	}
	reader, err := store.NewWitnessedRecordSubjectTombstoneReader(
		recordplatform.DeploymentID(strings.TrimSpace(cfg.RecordDeploymentID)),
		recordauth.ProjectIDDefault,
		authority,
		optionalRecordSubjectQueryer(local),
	)
	return reader, authority, err
}

func optionalRecordSubjectQueryer(pool *pgxpool.Pool) *pgxpool.Pool {
	if pool == nil {
		return nil
	}
	return pool
}

func newProductionRecordPlatformAdmissionGate(cfg config.CenterConfig) (store.AdmissionGate, error) {
	instanceID := strings.TrimSpace(cfg.RecordInstanceID)
	deploymentID := strings.TrimSpace(cfg.RecordDeploymentID)
	instanceKind := strings.TrimSpace(cfg.RecordInstanceKind)
	capability := strings.TrimSpace(cfg.RecordInstanceCapability)
	set := 0
	for _, value := range []string{instanceID, deploymentID, instanceKind, capability} {
		if value != "" {
			set++
		}
	}
	if set == 0 {
		return nil, nil
	}
	if set != 4 {
		return nil, fmt.Errorf("record admission identity is incomplete")
	}
	return store.NewDeploymentMembershipAdmissionGate(store.DeploymentMembershipIdentity{
		InstanceID:   instanceID,
		DeploymentID: recordplatform.DeploymentID(deploymentID),
		ProjectID:    recordplatform.ProjectIDDefault,
		InstanceKind: instanceKind,
		Capability:   capability,
	})
}

func nilBootstrapAdmissionGate(gate store.AdmissionGate) bool {
	if gate == nil {
		return true
	}
	value := reflect.ValueOf(gate)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice, reflect.UnsafePointer:
		return value.IsNil()
	default:
		return false
	}
}

func comparisonReservedKeyPaths(cfg *config.CenterConfig) []string {
	reserved := make([]string, 0, 2)
	if path := strings.TrimSpace(os.Getenv("HOUFENG_SESSION_HMAC_KEY_FILE")); path != "" {
		reserved = append(reserved, path)
	}
	recordDeletionPath := strings.TrimSpace(os.Getenv("HOUFENG_RECORD_DELETION_KEY_FILE"))
	backupHMACPath := strings.TrimSpace(os.Getenv("HOUFENG_BACKUP_HMAC_KEY_FILE"))
	if cfg != nil {
		cfg.DeploymentSettings = cfg.DeploymentSettings.WithConfiguredOnly(
			"HOUFENG_RECORD_DELETION_KEY_FILE",
			config.DeploymentSettingGroupRecords,
			config.DeploymentSettingApplicationReservationOnly,
			recordDeletionPath != "",
		)
		cfg.DeploymentSettings = cfg.DeploymentSettings.WithConfiguredOnly(
			"HOUFENG_BACKUP_HMAC_KEY_FILE",
			config.DeploymentSettingGroupRecords,
			config.DeploymentSettingApplicationReservationOnly,
			backupHMACPath != "",
		)
		if cfg.BirthProducer.CredentialFile != "" {
			reserved = append(reserved, cfg.BirthProducer.CredentialFile)
		}
	}
	if recordDeletionPath != "" {
		reserved = append(reserved, recordDeletionPath)
	}
	if backupHMACPath != "" {
		reserved = append(reserved, backupHMACPath)
	}
	return reserved
}

func newRecordsHTTPHandlers(
	ctx context.Context,
	pool *pgxpool.Pool,
	vpsRepository *store.PostgresVPSAssetRepository,
	monitoringInstanceRepository *store.PostgresMonitoringInstanceRepository,
	targetRepository *store.PostgresTargetRepository,
	attachmentConfig config.AttachmentConfig,
	evidenceSources productionEvidenceSources,
	gate store.AdmissionGate,
	cfg config.CenterConfig,
	tombstoneWitness *pgxpool.Pool,
	birthReader recordbirth.ContinuityReader,
	birthAuthority recordbirth.Authority,
	comparison comparisonRuntimeConfig,
	workerBinding *deletionworker.Binding,
) (http.Handler, http.Handler, http.Handler, http.Handler, http.Handler, http.Handler, http.Handler, http.Handler, http.Handler, recordCollaborationRuntime, *centerevidence.MaintenanceWorker, error) {
	effectiveGate := gate
	if nilBootstrapAdmissionGate(effectiveGate) {
		effectiveGate = nil
	}
	birthApplication := store.NewPostgresRecordBirthRepository(pool, effectiveGate, nil)
	birthCoordinator, err := recordbirth.NewCoordinator(birthApplication, birthReader, birthAuthority)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record birth coordinator: %w", err)
	}
	birthRepository := store.NewPostgresRecordBirthRepository(pool, effectiveGate, birthCoordinator)
	subjects, err := centerrecords.NewSubjectAdapterRegistry([]centerrecords.SubjectSourceAdapter{
		store.NewVPSRecordSubjectAdapter(vpsRepository),
		store.NewMonitoringInstanceRecordSubjectAdapter(monitoringInstanceRepository),
		store.NewTargetRecordSubjectAdapter(targetRepository),
	})
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record subject registry: %w", err)
	}
	witness, sourceAuthority, err := newProductionWitnessedRecordSubjectTombstoneSource(cfg, pool, tombstoneWitness)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, err
	}
	subjectResolver := store.NewRecordSubjectReadResolver(subjects, witness)
	authorizations := store.NewPostgresCurrentRecordAuthorizationSource(pool, subjectResolver, effectiveGate)
	var evidenceComposition *productionEvidenceComposition
	if effectiveGate != nil {
		evidenceComposition, err = newProductionEvidenceComposition(productionEvidenceCompositionDependencies{
			Pool: pool, Gate: effectiveGate, Subjects: subjects, Sources: evidenceSources,
			Birth: birthCoordinator, Allocations: birthRepository,
			Tombstones:        witness,
			ComparisonEnabled: comparison.Enabled,
			Comparison:        comparison,
		})
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create evidence composition: %w", err)
		}
		authorizations = evidenceComposition.authorizations
	}

	// The deployment-membership authority owns the injected gate. The default
	// nil/typed-nil path registers stable transports while every record and
	// evidence operation remains closed.
	collaborationMembers := store.NewPostgresCollaborationMembershipReader()
	var comparisonSigner centerevidence.ComparisonIntentSigner
	if evidenceComposition != nil {
		comparisonSigner = evidenceComposition.comparisonSigner
	}
	recordRepository, err := store.NewPostgresRecordRepository(pool, effectiveGate, []centerrecords.RevisionParticipant{
		store.NewRecordAttachmentRevisionParticipant(),
		store.NewCollaborationRevisionParticipant(collaborationMembers),
		store.NewComparisonRevisionParticipant(comparisonSigner),
		store.NewRecordEvidenceRevisionParticipant(),
		store.NewRecordSearchRevisionParticipant(),
	}, authorizations, birthCoordinator)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record repository: %w", err)
	}
	draftRepository := store.NewPostgresRecordDraftRepository(pool, effectiveGate)
	if err := draftRepository.ConfigureRecordMutationAuthorization(collaborationMembers, authorizations); err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("configure draft mutation authorization: %w", err)
	}
	attachmentRepository := store.NewPostgresAttachmentRepository(pool)
	if err := attachmentRepository.ConfigureRecordMutationAuthorization(collaborationMembers, authorizations); err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("configure attachment mutation authorization: %w", err)
	}
	contentLeaseRepository := store.NewPostgresRecordPlatformRepository(pool, effectiveGate)
	localRepository := store.NewPostgresLocalBlobRepository(pool, witness, birthCoordinator)
	blob, err := newAttachmentBlobStore(ctx, attachmentConfig, localRepository, cfg.RecordDeploymentID)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create attachment Blob store: %w", err)
	}
	keepBlob := false
	defer func() {
		if !keepBlob {
			if local, ok := blob.(*attachments.LocalBlobStore); ok {
				_ = local.Close()
			}
		}
	}()
	writer, err := attachments.NewManagedBlobWriter(blob, attachmentConfig.BlobBackend, localRepository)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create managed attachment writer: %w", err)
	}
	var localCleanup *attachments.LocalCleanupCoordinator
	if local, ok := blob.(*attachments.LocalBlobStore); ok {
		coordinator, cleanupErr := attachments.NewLocalCleanupCoordinator(local, localRepository)
		if cleanupErr == nil {
			cleanupErr = attachmentRepository.ConfigureAttachmentDeletionLocalCleanup(coordinator)
		}
		if cleanupErr != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("configure local attachment cleanup: %w", cleanupErr)
		}
		localCleanup = coordinator
	} else if err := attachmentRepository.ConfigureAttachmentDeletionBlobStore(attachmentConfig.BlobBackend, blob); err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("configure attachment deletion Blob store: %w", err)
	}
	scanner, err := newAttachmentScanner(attachmentConfig)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create attachment scanner readiness: %w", err)
	}
	uploadService, err := attachments.NewUploadService(
		draftRepository,
		attachmentRepository,
		blob,
		attachments.UploadServiceOptions{
			Writer:                  writer,
			TransportKind:           attachments.TransportKind(attachmentConfig.BlobBackend),
			Limits:                  attachmentConfig.Limits,
			ArchiveScannerReadiness: newArchiveScannerReadiness(scanner),
			ProcessorMaxAttempts:    attachmentConfig.ProcessorMaxAttempts,
		},
	)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create attachment upload service: %w", err)
	}
	downloadService, err := attachments.NewDownloadService(
		attachmentRepository,
		authorizations,
		contentLeaseRepository,
		blob,
		attachments.DownloadServiceOptions{Limits: attachmentConfig.Limits},
	)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create attachment download service: %w", err)
	}

	readService, err := centerrecords.NewRecordReadService(authorizations, authorizations, recordRepository)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record read service: %w", err)
	}
	revisionService, err := centerrecords.NewRevisionService(subjects, authorizations, recordRepository, birthCoordinator)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record revision service: %w", err)
	}
	lifecycleService, err := centerrecords.NewRecordLifecycleService(authorizations, recordRepository)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record lifecycle service: %w", err)
	}
	draftService, err := centerrecords.NewDraftService(draftRepository, authorizations)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record draft service: %w", err)
	}
	application, err := centerrecords.NewApplication(
		readService,
		revisionService,
		lifecycleService,
		draftService,
		centerrecords.ApplicationOptions{
			IdempotencyOwnerID: "records_api",
			OwnerLeaseDuration: time.Minute,
			IdempotencyTTL:     24 * time.Hour,
			OutboxTTL:          24 * time.Hour,
		},
	)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create records application: %w", err)
	}
	actionRepository := store.NewPostgresRecordActionRepository(pool, effectiveGate, collaborationMembers, authorizations)
	actionService, err := recordcollaboration.NewActionService(authorizations, actionRepository)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record action service: %w", err)
	}
	actionApplication, err := recordcollaboration.NewActionApplication(
		actionService,
		recordcollaboration.ActionApplicationOptions{
			IdempotencyOwnerID: "record_actions_api",
			OwnerLeaseDuration: time.Minute,
			IdempotencyTTL:     24 * time.Hour,
			OutboxTTL:          24 * time.Hour,
		},
	)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record action application: %w", err)
	}
	commentRepository := store.NewPostgresRecordCommentRepository(pool, effectiveGate, collaborationMembers, authorizations)
	commentService, err := recordcollaboration.NewCommentService(authorizations, commentRepository)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record comment service: %w", err)
	}
	commentApplication, err := recordcollaboration.NewCommentApplication(
		commentService,
		recordcollaboration.CommentApplicationOptions{
			IdempotencyOwnerID: "record_comments_api",
			OwnerLeaseDuration: time.Minute,
			IdempotencyTTL:     24 * time.Hour,
			OutboxTTL:          24 * time.Hour,
		},
	)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record comment application: %w", err)
	}
	watchRepository := store.NewPostgresRecordWatchRepository(pool, effectiveGate, collaborationMembers, authorizations)
	watchService, err := recordcollaboration.NewWatchService(authorizations, watchRepository)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record watch service: %w", err)
	}
	watchApplication, err := recordcollaboration.NewWatchApplication(
		watchService,
		recordcollaboration.WatchApplicationOptions{
			IdempotencyOwnerID: "record_watches_api",
			OwnerLeaseDuration: time.Minute,
			IdempotencyTTL:     24 * time.Hour,
		},
	)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record watch application: %w", err)
	}
	notificationRepository := store.NewPostgresRecordNotificationRepository(
		pool, effectiveGate, collaborationMembers, authorizations, 30*24*time.Hour,
	)
	notificationQueue := store.NewPostgresRecordPlatformRepository(pool, effectiveGate)
	notificationProjector, err := recordcollaboration.NewNotificationProjector(notificationQueue, notificationRepository, 5*time.Second)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record notification projector: %w", err)
	}
	collaborationRuntime := recordCollaborationRuntime{
		watchesHandler: handlers.RecordWatches(watchApplication),
		inboxHandler:   handlers.RecordInbox(notificationRepository),
		trashReader:    application,
	}
	if effectiveGate != nil {
		collaborationRuntime.projectionWorker, err = recordcollaboration.NewNotificationProjectionWorker(
			notificationProjector,
			recordcollaboration.NotificationProjectionWorkerOptions{
				OwnerID: "record_notifications_projector", OwnerLeaseDuration: time.Minute,
				PollInterval: time.Second, Logger: slog.Default(),
			},
		)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record notification projection worker: %w", err)
		}
	}
	// Search hydrates through the same read service the record endpoints use, so
	// one authorization decision covers both surfaces.
	searchService, err := recordsearch.NewService(store.NewPostgresRecordSearchStore(pool, effectiveGate), readService)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record search service: %w", err)
	}
	// A process-unique owner lets a restarted center wait out a dead lease
	// without taking over a generation still being written by a live process.
	rebuildOwnerID, err := ids.New("rso")
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("mint record search rebuild owner id: %w", err)
	}
	// Backfill records predating the index and resume abandoned generations.
	collaborationRuntime.searchRebuildWorker, err = recordsearch.NewRebuildWorker(
		store.NewPostgresRecordSearchRebuildStore(pool, effectiveGate),
		recordsearch.RebuildWorkerOptions{
			OwnerID:            rebuildOwnerID,
			OwnerLeaseDuration: recordsearch.DefaultRebuildLeaseDuration,
			BatchSize:          recordsearch.DefaultRebuildBatchSize,
			PollInterval:       recordsearch.DefaultRebuildPollInterval,
			Logger:             slog.Default(),
		},
	)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record search rebuild worker: %w", err)
	}
	var evidencePreparer *centerevidence.RevisionPreparer
	var evidenceHandler http.Handler = handlers.Evidence(nil)
	var evidenceWorker *centerevidence.MaintenanceWorker
	if evidenceComposition != nil {
		evidencePreparer = evidenceComposition.preparer
		evidenceHandler = evidenceComposition.handler
		evidenceWorker = evidenceComposition.worker
	}
	// Activity deletion adapter is constructed here so Child 7's surface is not
	// forgotten when the permanent-deletion transport opens. Later Records
	// children still own the remaining adapters and ledger/witness clients;
	// until every RequiredAdapterNames member is wired and healthy, the
	// production deletion transport remains explicitly closed.
	deletionRepository := store.NewPostgresRecordDeletionRepository(pool, effectiveGate)
	if localCleanup != nil {
		if err := deletionRepository.ConfigurePortabilityDeletionLocalCleanup(localCleanup); err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("configure local portability cleanup: %w", err)
		}
	}
	if attachmentConfig.BlobBackend == attachments.BackendKindS3 {
		if err := deletionRepository.ConfigurePortabilityDeletionBlobStore(attachmentConfig.BlobBackend, blob); err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("configure S3 portability cleanup: %w", err)
		}
	}
	activityDeletionAdapter, err := activity.NewDeletionAdapter(deletionRepository)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create activity deletion adapter: %w", err)
	}
	var _ recorddeletion.Adapter = activityDeletionAdapter
	portabilityDeletionAdapter, err := portability.NewDeletionAdapter(deletionRepository)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record portability deletion adapter: %w", err)
	}
	var _ recorddeletion.Adapter = portabilityDeletionAdapter
	collaborationRuntime.activityDeletionAdapter = activityDeletionAdapter
	collaborationRuntime.portabilityDeletionAdapter = portabilityDeletionAdapter
	readiness, err := newProductionRecordReadinessRegistry(
		deletionRepository,
		attachmentRepository,
		evidenceComposition,
		activityDeletionAdapter,
		portabilityDeletionAdapter,
		collaborationRuntime.searchRebuildWorker,
		effectiveGate,
		witness,
		pool,
		workerBinding,
	)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record readiness registry: %w", err)
	}
	var qualification *recordreadiness.OrdinaryQualification
	if local, ok := blob.(*attachments.LocalBlobStore); ok && workerBinding != nil {
		qualification = recordreadiness.NewOrdinaryQualification(*workerBinding, local)
	}
	authority := func(ctx context.Context) ([32]byte, bool, bool) {
		if workerBinding == nil {
			return [32]byte{}, false, false
		}
		return store.ObserveOrdinaryAuthority(ctx, pool, effectiveGate, witness, workerBinding.DeploymentID, workerBinding.LaunchSHA256)
	}
	searchHealth, activityHealth := ordinaryProjectionHealth(pool, effectiveGate, collaborationRuntime.searchRebuildWorker)
	collaborationRuntime.ordinaryReadiness = recordreadiness.NewOrdinaryEvaluator(readiness, qualification, authority, searchHealth, activityHealth)
	// Static support requires the admitted ordinary local package. Live health
	// is checked separately for every new issuance.
	supported := qualification != nil && qualification.Installed() && effectiveGate != nil && evidenceComposition != nil
	collaborationRuntime.trashPolicy, err = newRecordTrashRuntime(supported, deletionRepository, recordplatform.DeploymentID(cfg.RecordDeploymentID), birthCoordinator, recorddeletion.UnavailableDeletionBackupInventorySource{}, sourceAuthority, collaborationRuntime.ordinaryReadiness)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create trash policy runtime: %w", err)
	}
	if supported {
		readService.ConfigurePermanentDelete(store.NewPostgresRecordTrashPolicy(pool).Protected)
	}
	if workerBinding != nil && evidenceComposition != nil {
		collaborationRuntime.comparisonHealthWorker = comparisonHealthServer{
			binding: *workerBinding,
			probe:   evidenceComposition.repository.RecordComparisonContinuationHealth,
		}
	}

	if cfg.PortabilityEnabled {
		backendKind := "local"
		if attachmentConfig.BlobBackend == attachments.BackendKindS3 {
			backendKind = "s3"
		}
		comparisonKind, err := centerevidence.NewComparisonResultKind()
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create comparison result kind: %w", err)
		}
		activityReader, err := newActivityExportReader(pool)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create activity export reader: %w", err)
		}
		var evidenceExporter portability.EvidenceExporter
		var snapshotSource portability.SnapshotSource
		if evidenceComposition != nil {
			evidenceExporter = evidenceComposition.export
			snapshotSource = evidenceComposition.repository
		}
		portabilityOptions := portability.Options{
			Enabled:             true,
			BackendKind:         backendKind,
			Documents:           application,
			Jobs:                store.NewPostgresRecordPortabilityRepository(pool, effectiveGate, witness, birthCoordinator),
			Evidence:            evidenceExporter,
			Snapshots:           snapshotSource,
			Comparison:          comparisonKind,
			Activity:            activityReader,
			PDF:                 portability.NewIsolatedDocumentPDFRenderer(contentProcessorPDFBinary()),
			Imports:             store.NewPostgresRecordPortabilityRepository(pool, effectiveGate, witness, birthCoordinator),
			Importer:            application,
			BirthCoordinator:    birthCoordinator,
			BirthAllocations:    birthRepository,
			ImportAuthorization: authorizations,
			EvidenceImports:     portability.NewKnownKindEvidenceImporter(),
			Subjects:            subjects,
			Rebuilder:           portability.NewAuthoritativeProjectionRebuilder(),
			Staging:             portability.NewLeasedBlobStore(blob, writer),
			Attachments:         portability.NewDownloadAttachmentSource(downloadService),
			AttachmentBlobs:     blob,
			AttachmentWriter:    writer,
			ImportBlobGC:        attachmentRepository,
		}
		if evidenceComposition != nil {
			portabilityOptions.Kinds = evidenceComposition.registry
		}
		portabilityService, err := portability.NewService(portabilityOptions)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, recordCollaborationRuntime{}, nil, fmt.Errorf("create record portability service: %w", err)
		}
		collaborationRuntime.portabilityHandler = handlers.RecordPortability(portabilityService)
	}

	recordOptions := handlers.RecordHandlerOptions{
		Birth: birthCoordinator, Allocations: birthRepository,
		CreateReplay:              recordRepository.LookupCompletedRecordCreate,
		RevisionPublicationReplay: recordRepository,
		EvidencePreparer:          evidencePreparer,
	}
	if evidenceComposition != nil {
		recordOptions.ComparisonReplay = evidenceComposition.application
	}
	if comparison.Enabled && evidenceComposition != nil {
		recordOptions.ComparisonSave = evidenceComposition.application
	}
	collaborationRuntime.clientCleanup = store.NewPostgresRecordClientCleanupRepository(pool, effectiveGate, authorizations)
	if local, ok := blob.(*attachments.LocalBlobStore); ok {
		collaborationRuntime.closeBlob = func() { _ = local.Close() }
	}
	keepBlob = true
	deletionsHandler := handlers.RecordDeletions(nil)
	if collaborationRuntime.trashPolicy.issuer != nil {
		deletionsHandler = handlers.RecordDeletions(collaborationRuntime.trashPolicy.issuer)
	}
	return handlers.RecordsWithOptions(application, recordOptions),
		handlers.RecordSearch(searchService),
		handlers.RecordActions(actionApplication), handlers.RecordComments(commentApplication), handlers.RecordDrafts(application), deletionsHandler, evidenceHandler,
		handlers.AttachmentUploads(uploadService), handlers.AttachmentsWithOptions(downloadService), collaborationRuntime, evidenceWorker, nil
}

func newProductionRecordReadinessRegistry(
	deletionRepository *store.PostgresRecordDeletionRepository,
	attachmentRepository *store.PostgresAttachmentRepository,
	evidenceComposition *productionEvidenceComposition,
	activityDeletion recorddeletion.Adapter,
	portabilityDeletion recorddeletion.Adapter,
	searchRebuildWorker *recordsearch.RebuildWorker,
	gate store.AdmissionGate,
	witness store.WitnessedRecordSubjectTombstoneSource,
	pool *pgxpool.Pool,
	workerBinding *deletionworker.Binding,
) (*recordreadiness.Registry, error) {
	deletions, err := newProductionRecordDeletionAdapters(deletionRepository, attachmentRepository, evidenceComposition, activityDeletion, portabilityDeletion, workerBinding)
	if err != nil {
		return nil, err
	}

	recoveries := make([]recordreadiness.RecoveryAdapter, 0, 4)
	// Core replay is available only through the management coordinator's held
	// maintenance fence and independently verified ledger, not this runtime pool.
	if _, err := attachments.NewRecoveryAdapter(attachmentRepository); err == nil {
		recoveries = append(recoveries, recordreadiness.NewPresentRecovery(
			recordreadiness.CapabilityRecoveryRecordAttachments, recordreadiness.CapabilityContractVersionV1,
		))
	}
	// Evidence restoration requires an authenticated maintenance executor;
	// the ordinary runtime repository does not supply that authority.
	// Search presence requires the scheduled worker and its admission gate.
	if searchRebuildWorker != nil && !nilBootstrapAdmissionGate(gate) {
		recoveries = append(recoveries, recordreadiness.NewPresentRecovery(
			recordreadiness.CapabilityRecoveryRecordSearch, recordreadiness.CapabilityContractVersionV1,
		))
	}
	if activityStore, err := store.NewActivityProjectionRepository(pool); err == nil {
		if _, err := activity.NewRecoveryAdapter(activityStore); err == nil {
			recoveries = append(recoveries, recordreadiness.NewPresentRecovery(
				recordreadiness.CapabilityRecoveryRecordActivityProjection, recordreadiness.CapabilityContractVersionV1,
			))
		}
	}

	input := recordreadiness.RegistryInput{
		DeletionAdapters: deletions,
		RecoveryAdapters: recoveries,
	}
	if !nilBootstrapAdmissionGate(gate) {
		input.Membership = recordreadiness.MembershipAuthority(gate)
		input.Witness = recordreadiness.WitnessAuthority(witness)
	}
	return recordreadiness.NewRegistry(input)
}

func newProductionRecordDeletionAdapters(
	deletionRepository *store.PostgresRecordDeletionRepository,
	attachmentRepository *store.PostgresAttachmentRepository,
	evidenceComposition *productionEvidenceComposition,
	activityDeletion recorddeletion.Adapter,
	portabilityDeletion recorddeletion.Adapter,
	workerBinding *deletionworker.Binding,
) ([]recorddeletion.Adapter, error) {
	deletions := make([]recorddeletion.Adapter, 0, 9)
	core, err := recorddeletion.NewCoreAdapter(deletionRepository)
	if err != nil {
		return nil, fmt.Errorf("core deletion adapter: %w", err)
	}
	deletions = append(deletions, core)
	attachmentDeletion, err := attachments.NewDeletionAdapter(attachmentRepository)
	if err != nil {
		return nil, fmt.Errorf("attachment deletion adapter: %w", err)
	}
	deletions = append(deletions, attachmentDeletion)
	if evidenceComposition != nil && evidenceComposition.deletion != nil {
		deletions = append(deletions, evidenceComposition.deletion)
	}
	searchDeletion, err := recordsearch.NewDeletionAdapter(deletionRepository)
	if err != nil {
		return nil, fmt.Errorf("search deletion adapter: %w", err)
	}
	deletions = append(deletions, searchDeletion)
	deletions = append(deletions, activityDeletion, portabilityDeletion)
	collaborationDeletion, err := recordcollaboration.NewDeletionAdapter(deletionRepository)
	if err != nil {
		return nil, fmt.Errorf("collaboration deletion adapter: %w", err)
	}
	deletions = append(deletions, collaborationDeletion)
	if workerBinding != nil && evidenceComposition != nil {
		markdown, err := newWorkerReadinessAdapter(*workerBinding, recorddeletion.AdapterNameRecordMarkdownClient, nil)
		if err != nil {
			return nil, err
		}
		comparison, err := newWorkerReadinessAdapter(*workerBinding, recorddeletion.AdapterNameRecordComparison, evidenceComposition.repository.RecordComparisonHealth)
		if err != nil {
			return nil, err
		}
		deletions = append(deletions, markdown, comparison)
	}
	return deletions, nil
}

func contentProcessorPDFBinary() string {
	if path, err := exec.LookPath("houfeng-content-processor"); err == nil && strings.TrimSpace(path) != "" {
		return path
	}
	if executable, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(executable), "houfeng-content-processor")
		if info, statErr := os.Stat(sibling); statErr == nil && !info.IsDir() {
			return sibling
		}
	}
	return "houfeng-content-processor"
}

type attachmentBlobStore interface {
	attachments.BlobStore
	attachments.BlobGCDeleter
}

func newAttachmentBlobStore(ctx context.Context, attachmentConfig config.AttachmentConfig, repository attachments.LocalNamespaceRepository, deploymentID string) (attachmentBlobStore, error) {
	if os.Getenv(attachments.ManagedLocalBootEnv) == "true" && attachmentConfig.BlobBackend != attachments.BackendKindLocal {
		return nil, errors.New("managed local boot requires local Blob backend")
	}
	switch attachmentConfig.BlobBackend {
	case attachments.BackendKindLocal:
		return attachments.NewComposeLocalBlobStore(ctx, attachmentConfig.BlobRoot, repository, deploymentID)
	case attachments.BackendKindS3:
		client, err := minio.New(attachmentConfig.S3Endpoint, &minio.Options{
			Creds:  credentials.NewStaticV4(attachmentConfig.S3AccessKey, attachmentConfig.S3SecretKey, ""),
			Secure: attachmentConfig.S3Secure,
		})
		if err != nil {
			return nil, errors.New("create S3 client")
		}
		return attachments.NewS3BlobStore(client, attachmentConfig.S3Bucket)
	default:
		return nil, errors.New("unsupported attachment Blob backend")
	}
}

func newAttachmentScanner(attachmentConfig config.AttachmentConfig) (attachments.ProcessorScanner, error) {
	if attachmentConfig.ClamAVAddress == "" {
		return nil, nil
	}
	scanner, err := attachments.NewClamAVScanner(attachments.ClamAVScannerConfig{
		Network:          attachmentConfig.ClamAVNetwork,
		Address:          attachmentConfig.ClamAVAddress,
		DialTimeout:      attachmentConfig.ClamAVDialTimeout,
		OperationTimeout: attachmentConfig.ClamAVOperationTimeout,
		ChunkSize:        attachmentConfig.ClamAVChunkSize,
		MaxInputBytes:    attachmentConfig.Limits.MaxFileBytes,
		MaxResponseBytes: attachmentConfig.ClamAVResponseLimit,
	})
	if err != nil {
		return nil, err
	}
	return attachments.ProcessorScanner(scanner.Scan), nil
}

func newArchiveScannerReadiness(scanner attachments.ProcessorScanner) attachments.ArchiveScannerReadiness {
	if scanner == nil {
		return nil
	}
	return func(ctx context.Context) (attachments.ScannerStatus, error) {
		code, err := scanner(ctx, bytes.NewReader(nil))
		if err != nil || code != attachments.ProcessorResultCodeClean {
			return attachments.ScannerStatusUnhealthy, nil
		}
		return attachments.ScannerStatusHealthy, nil
	}
}

func (d bootstrapDeps) withDefaults() bootstrapDeps {
	if d.openPostgres == nil {
		d.openPostgres = func(ctx context.Context, databaseURL string) (postgresDB, error) {
			pool, err := store.OpenPostgres(ctx, databaseURL)
			if err != nil {
				return nil, err
			}
			return pgxPostgresDB{pool: pool}, nil
		}
	}
	if d.loadRuntimeLaunch == nil {
		d.loadRuntimeLaunch = recordbirth.LoadRuntimeLaunchBinding
	}
	if d.verifyRuntimeLaunch == nil {
		d.verifyRuntimeLaunch = recordbirth.VerifyRuntimeLaunch
	}
	if d.newRecordAdmissionGate == nil {
		d.newRecordAdmissionGate = newProductionRecordPlatformAdmissionGate
	}
	if d.applyMigrations == nil {
		d.applyMigrations = func(ctx context.Context, db postgresDB) error {
			return migrate.Apply(ctx, db.Pool())
		}
	}
	if d.admitRuntime == nil {
		d.admitRuntime = func(ctx context.Context, db postgresDB) error {
			return migrate.AdmitAppACLCurrentRuntime(ctx, db.Pool())
		}
	}
	if d.admitOrdinaryC92 == nil {
		d.admitOrdinaryC92 = func(ctx context.Context, db postgresDB) error {
			return migrate.AdmitOrdinaryComposeC92Runtime(ctx, db.Pool())
		}
	}
	if d.ensureSearchGeneration == nil {
		d.ensureSearchGeneration = func(ctx context.Context, db postgresDB) error {
			return store.EnsurePublishedRecordSearchGeneration(ctx, db.Pool())
		}
	}
	if d.ensureActivityGeneration == nil {
		d.ensureActivityGeneration = func(ctx context.Context, db postgresDB) error {
			return store.EnsureActiveActivityProjectionGeneration(ctx, db.Pool())
		}
	}
	if d.newActivityProjectionWorker == nil {
		d.newActivityProjectionWorker = func(pool *pgxpool.Pool, ownerID string) (centerapp.Worker, error) {
			return newActivityProjectionWorker(pool, ownerID)
		}
	}
	if d.newSubjectActivityHandler == nil {
		d.newSubjectActivityHandler = newSubjectActivityHandler
	}
	if d.newVPSOverviewHandler == nil {
		d.newVPSOverviewHandler = newVPSOverviewHandler
	}
	if d.seedInitialUser == nil {
		d.seedInitialUser = func(ctx context.Context, repo auth.UserRepository, cfg config.CenterConfig) error {
			return auth.SeedInitialUserWithOptions(ctx, repo, auth.SeedInitialUserOptions{
				Username:           cfg.InitialUsername,
				Password:           cfg.InitialPassword,
				DisplayName:        cfg.InitialDisplayName,
				Now:                time.Now,
				PasswordBcryptCost: cfg.PasswordBcryptCost,
			})
		}
	}
	if d.newSessionRepository == nil {
		d.newSessionRepository = func(pool *pgxpool.Pool, hmacKey []byte) (auth.SessionRepository, error) {
			return store.NewPostgresSessionRepository(pool, hmacKey)
		}
	}
	if d.newIncidentNotifier == nil {
		d.newIncidentNotifier = func(source centersettings.NotificationSettingsSource) incidentservice.Notifier {
			return incidentservice.NewSettingsAwareNotifier(
				source,
				func(botToken, chatID string) incidentservice.Notifier {
					return notify.NewTelegramNotifier(botToken, chatID)
				},
			)
		}
	}
	if d.newRouter == nil {
		d.newRouter = centerhttp.New
	}
	if d.newApp == nil {
		d.newApp = func(addr string, handler http.Handler, workers ...centerapp.Worker) appRunner {
			return centerapp.New(addr, handler, workers...)
		}
	}
	if d.newReceiverHealthObserver == nil {
		d.newReceiverHealthObserver = func(ctx context.Context, pool *pgxpool.Pool) (centerapp.Worker, error) {
			return store.NewReceiverHealthObserver(ctx, pool)
		}
	}
	return d
}

func (p pgxPostgresDB) Close() {
	p.pool.Close()
}

func (p pgxPostgresDB) Pool() *pgxpool.Pool {
	return p.pool
}

func (p pgxPostgresDB) MaxConns() int32 {
	return p.pool.Config().MaxConns
}

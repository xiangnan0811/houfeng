package incidents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/notify"
	"houfeng/internal/center/observations"
	"houfeng/internal/center/runtimefacts"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/syncing"
	"houfeng/internal/center/targets"
	"houfeng/internal/contracts/agentapi"
)

const (
	defaultHeartbeatInterval                 = 5 * time.Second
	heartbeatRecoverySuccesses               = 3
	maxHeartbeatNotificationDisplayNameRunes = 80
	// Every accepted agent sync contains at most syncing.MaxBatchItems heartbeat
	// rows. Three batch-widths therefore contain the first row from at least the
	// three newest accepted batches. Direct writers that violate the ingress
	// contract can only delay recovery; they cannot manufacture recovery proof.
	HeartbeatRecoveryCandidateLimit = heartbeatRecoverySuccesses * syncing.MaxBatchItems
)

var errNotificationSuppressed = errors.New("incident notification suppressed")

type MonitoringInstanceRepository interface {
	GetMonitoringInstance(context.Context, string) (monitoringinstances.Record, error)
	MonitoringInstanceSummaryCurrent(context.Context, string) (bool, error)
	ListIncidentMonitoringInstanceIDs(context.Context) ([]string, error)
}

type TargetRepository interface {
	GetIncidentTargetState(context.Context, string) (targets.TargetRecord, error)
	ListIncidentTargetIDs(context.Context) ([]string, error)
}

type SnapshotReader interface {
	GetObjectRowVersion(context.Context, ObjectType, string) (string, error)
	ListActiveIncidents(context.Context, ObjectType, string) ([]IncidentRecord, error)
	ListRecentLiveHeartbeatReceipts(context.Context, string, time.Time) ([]LiveHeartbeatReceipt, error)
	GetLatestDiskSample(context.Context, string, time.Time) (*runtimefacts.HostSample, error)
	GetHostTrendSummary(context.Context, string, time.Time) (HostTrendSummary, error)
	ListResourceWindowHostSamples(context.Context, string, time.Time) ([]runtimefacts.HostSample, error)
	CountHostSamples(context.Context, string, time.Time, time.Time) (int64, error)
	ListProbeSeriesSummaries(context.Context, string, time.Time) ([]ProbeSeriesSummary, error)
	GetTargetTrendSummary(context.Context, string, time.Time) (TargetTrendSummary, error)
	ListMonitoringInstanceHostDailyAggregates(context.Context, string, time.Time, time.Time) ([]MonitoringInstanceHostDailyAggregate, error)
	ListTargetProbeDailyAggregates(context.Context, string, time.Time, time.Time) ([]TargetProbeDailyAggregate, error)
}

type MutationWriter interface {
	ApplyIncidentMutation(context.Context, IncidentMutation) error
	AppendNotificationRecords(context.Context, []NotificationRecordWrite) error
}

type SettingsRepository interface {
	GetSettings(context.Context) (centersettings.CenterSettings, error)
}

type effectiveIncidentDefaultsSource interface {
	GetEffectiveIncidentDefaults(context.Context) (centersettings.IncidentDefaults, bool, error)
}

type Notifier interface {
	Send(context.Context, string) error
}

type NotificationDelivery struct {
	Channel NotificationChannel
	Status  DeliveryStatus
	Error   error
}

type NotificationDispatcher interface {
	Dispatch(context.Context, string) []NotificationDelivery
}

type NotificationChannelResolver interface {
	NotificationChannels(context.Context) []NotificationChannel
}

type SettingsAwareNotifierFactory func(botToken, chatID string) Notifier
type FeishuNotifierFactory func(webhookURL string) Notifier

// Keep source failures generic because delivery errors may be persisted or exposed in logs.
var errNotificationSettingsUnavailable = errors.New("notification settings unavailable")

type settingsAwareNotifier struct {
	settingsSource      centersettings.NotificationSettingsSource
	newTelegramNotifier SettingsAwareNotifierFactory
	newFeishuNotifier   FeishuNotifierFactory
}

func NewSettingsAwareNotifier(source centersettings.NotificationSettingsSource, newNotifier SettingsAwareNotifierFactory) Notifier {
	return &settingsAwareNotifier{
		settingsSource:      source,
		newTelegramNotifier: newNotifier,
		newFeishuNotifier: func(webhookURL string) Notifier {
			return notify.NewFeishuNotifier(webhookURL)
		},
	}
}

func NewSettingsAwareNotificationDispatcher(source centersettings.NotificationSettingsSource, newTelegramNotifier SettingsAwareNotifierFactory, newFeishuNotifier FeishuNotifierFactory) NotificationDispatcher {
	return &settingsAwareNotifier{
		settingsSource:      source,
		newTelegramNotifier: newTelegramNotifier,
		newFeishuNotifier:   newFeishuNotifier,
	}
}

func (n *settingsAwareNotifier) notificationSettings(ctx context.Context) (centersettings.NotificationSettings, error) {
	if n == nil || n.settingsSource == nil {
		return centersettings.NotificationSettings{}, errNotificationSettingsUnavailable
	}
	settings, err := n.settingsSource.GetNotificationSettings(ctx)
	if err != nil {
		return centersettings.NotificationSettings{}, errNotificationSettingsUnavailable
	}
	return settings, nil
}

func (n *settingsAwareNotifier) Send(ctx context.Context, summary string) error {
	return dispatchError(n.Dispatch(ctx, summary))
}

func (n *settingsAwareNotifier) NotificationChannels(ctx context.Context) []NotificationChannel {
	settings, err := n.notificationSettings(ctx)
	if err != nil {
		return nil
	}

	channels := make([]NotificationChannel, 0, 2)
	if settings.Telegram.Enabled() {
		channels = append(channels, NotificationChannelTelegram)
	}
	if settings.FeishuEnabled && strings.TrimSpace(settings.FeishuWebhookURL) != "" {
		channels = append(channels, NotificationChannelFeishu)
	}
	return uniqueNotificationChannels(channels)
}

func (n *settingsAwareNotifier) Dispatch(ctx context.Context, summary string) []NotificationDelivery {
	settings, err := n.notificationSettings(ctx)
	// A queued task may still persist earlier outcomes after its send deadline.
	// If lookup consumed the budget, no channel was attempted for this decision.
	if ctx.Err() != nil && syncing.IsIncidentTask(ctx) {
		return nil
	}
	if err != nil {
		return []NotificationDelivery{{
			Channel: NotificationChannelTelegram,
			Status:  DeliveryStatusFailed,
			Error:   err,
		}}
	}

	deliveries := make([]NotificationDelivery, 0, 2)
	if settings.Telegram.Enabled() {
		deliveries = append(deliveries, n.dispatchTelegram(ctx, summary, settings.Telegram))
	}
	if settings.FeishuEnabled && strings.TrimSpace(settings.FeishuWebhookURL) != "" {
		deliveries = append(deliveries, n.dispatchFeishu(ctx, summary, settings.FeishuWebhookURL))
	}
	if len(deliveries) == 0 {
		return []NotificationDelivery{{
			Channel: NotificationChannelTelegram,
			Status:  DeliveryStatusSuppressed,
			Error:   errNotificationSuppressed,
		}}
	}
	return deliveries
}

func (n *settingsAwareNotifier) dispatchTelegram(ctx context.Context, summary string, telegram centersettings.TelegramSettings) NotificationDelivery {
	if !telegram.Enabled() {
		return NotificationDelivery{Channel: NotificationChannelTelegram, Status: DeliveryStatusSuppressed, Error: errNotificationSuppressed}
	}
	if n.newTelegramNotifier == nil {
		return NotificationDelivery{Channel: NotificationChannelTelegram, Status: DeliveryStatusFailed, Error: errors.New("telegram notifier factory is nil")}
	}
	notifier := n.newTelegramNotifier(telegram.BotToken, telegram.ChatID)
	if notifier == nil {
		return NotificationDelivery{Channel: NotificationChannelTelegram, Status: DeliveryStatusFailed, Error: errors.New("telegram notifier is nil")}
	}
	return dispatchWithNotifier(ctx, NotificationChannelTelegram, notifier, summary)
}

func (n *settingsAwareNotifier) dispatchFeishu(ctx context.Context, summary, webhookURL string) NotificationDelivery {
	if n.newFeishuNotifier == nil {
		return NotificationDelivery{Channel: NotificationChannelFeishu, Status: DeliveryStatusFailed, Error: errors.New("feishu notifier factory is nil")}
	}
	notifier := n.newFeishuNotifier(webhookURL)
	if notifier == nil {
		return NotificationDelivery{Channel: NotificationChannelFeishu, Status: DeliveryStatusFailed, Error: errors.New("feishu notifier is nil")}
	}
	return dispatchWithNotifier(ctx, NotificationChannelFeishu, notifier, summary)
}

type notifierDispatcher struct {
	channel  NotificationChannel
	notifier Notifier
}

func (d notifierDispatcher) NotificationChannels(context.Context) []NotificationChannel {
	if d.notifier == nil {
		return nil
	}
	return []NotificationChannel{d.channel}
}

func (d notifierDispatcher) Dispatch(ctx context.Context, summary string) []NotificationDelivery {
	if d.notifier == nil {
		return []NotificationDelivery{{Channel: d.channel, Status: DeliveryStatusSuppressed, Error: errNotificationSuppressed}}
	}
	return []NotificationDelivery{dispatchWithNotifier(ctx, d.channel, d.notifier, summary)}
}

func dispatchWithNotifier(ctx context.Context, channel NotificationChannel, notifier Notifier, summary string) NotificationDelivery {
	if notifier == nil {
		return NotificationDelivery{Channel: channel, Status: DeliveryStatusSuppressed, Error: errNotificationSuppressed}
	}
	if err := notifier.Send(ctx, summary); err != nil {
		if errors.Is(err, errNotificationSuppressed) {
			return NotificationDelivery{Channel: channel, Status: DeliveryStatusSuppressed, Error: err}
		}
		return NotificationDelivery{Channel: channel, Status: DeliveryStatusFailed, Error: err}
	}
	return NotificationDelivery{Channel: channel, Status: DeliveryStatusSent}
}

func dispatchError(deliveries []NotificationDelivery) error {
	var lastErr error
	sent := false
	for _, delivery := range deliveries {
		switch delivery.Status {
		case DeliveryStatusFailed:
			lastErr = delivery.Error
		case DeliveryStatusSent:
			sent = true
		case DeliveryStatusSuppressed:
			if lastErr == nil {
				lastErr = delivery.Error
			}
		}
	}
	if sent && (lastErr == nil || errors.Is(lastErr, errNotificationSuppressed)) {
		return nil
	}
	return lastErr
}

func notificationDispatcherFor(notifier Notifier) NotificationDispatcher {
	if notifier == nil {
		return nil
	}
	if dispatcher, ok := notifier.(NotificationDispatcher); ok {
		return dispatcher
	}
	return notifierDispatcher{channel: NotificationChannelTelegram, notifier: notifier}
}

type Service struct {
	diagnostics               *diagnostics.Alerts
	heartbeatReceiver         func() HeartbeatReceiverSnapshot
	monitoringInstances       MonitoringInstanceRepository
	targets                   TargetRepository
	snapshots                 SnapshotReader
	writer                    MutationWriter
	dispatcher                NotificationDispatcher
	settingsRepo              SettingsRepository
	logger                    *slog.Logger
	now                       func() time.Time
	fallbackHeartbeatInterval time.Duration
	fallbackSweepInterval     time.Duration
	projectionConflictWarnMu  sync.Mutex
	projectionConflictWarnAt  map[ObjectType]time.Time
	hostChecks                hostCheckSchedule
}

func NewService(monitoringInstancesRepo MonitoringInstanceRepository, targetsRepo TargetRepository, snapshots SnapshotReader, writer MutationWriter, notifier Notifier, logger *slog.Logger, heartbeatInterval, sweepInterval time.Duration) *Service {
	return NewSettingsBackedService(monitoringInstancesRepo, targetsRepo, snapshots, writer, notifier, nil, logger, heartbeatInterval, sweepInterval)
}

func NewSettingsBackedService(monitoringInstancesRepo MonitoringInstanceRepository, targetsRepo TargetRepository, snapshots SnapshotReader, writer MutationWriter, notifier Notifier, settingsRepo SettingsRepository, logger *slog.Logger, heartbeatInterval, sweepInterval time.Duration) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if heartbeatInterval <= 0 || heartbeatInterval > maxHeartbeatIncidentInterval {
		heartbeatInterval = defaultHeartbeatInterval
	}
	if sweepInterval <= 0 {
		sweepInterval = 5 * time.Second
	}
	return &Service{
		monitoringInstances:       monitoringInstancesRepo,
		targets:                   targetsRepo,
		snapshots:                 snapshots,
		writer:                    writer,
		dispatcher:                notificationDispatcherFor(notifier),
		settingsRepo:              settingsRepo,
		logger:                    logger,
		now:                       func() time.Time { return time.Now().UTC() },
		fallbackHeartbeatInterval: heartbeatInterval,
		fallbackSweepInterval:     sweepInterval,
		projectionConflictWarnAt:  make(map[ObjectType]time.Time),
	}
}

// SetDiagnostics configures counters before the service is used.
func (s *Service) SetDiagnostics(alerts *diagnostics.Alerts) {
	s.diagnostics = alerts
}

func (s *Service) AfterSuccessfulSync(ctx context.Context, batch syncing.Batch, result syncing.Result) error {
	// While queued, newer receipts and samples may already have committed.
	// Keep the carrier's provenance but timestamp each fresh snapshot at use.
	evaluationTime := func() time.Time {
		if syncing.IsIncidentTask(ctx) || result.AcceptedAt.IsZero() {
			return s.now()
		}
		return result.AcceptedAt
	}
	heartbeatTrigger := heartbeatEvaluationTriggerForSync(batch.Heartbeats)
	if err := s.evaluateMonitoringInstanceWithTrigger(ctx, batch.MonitoringInstanceID, evaluationTime(), heartbeatTrigger); err != nil {
		s.logger.Error("evaluate monitoring instance incidents after sync failed", "monitoring_instance_id", batch.MonitoringInstanceID, "error", incidentFailureReason(err))
	}
	for _, targetID := range uniqueTargetIDs(batch.Observations.ProbeObservations) {
		if ctx.Err() != nil {
			s.diagnostics.Interrupted(ctx, ctx.Err())
			break
		}
		if err := s.evaluateTarget(ctx, targetID, evaluationTime(), diagnostics.PostSync); err != nil {
			s.logger.Error("evaluate target incidents after sync failed", "target_id", targetID, "error", incidentFailureReason(err))
		}
	}
	return nil
}

func incidentFailureReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "evaluation_failed"
	}
}

func (s *Service) Run(ctx context.Context) error {
	timer := time.NewTimer(s.sweepIntervalFor(ctx))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case tick := <-timer.C:
			if err := s.EvaluatePeriodicState(ctx, tick.UTC()); err != nil {
				return err
			}
			nextTick := tick.Add(s.sweepIntervalFor(ctx))
			delay := time.Until(nextTick)
			if delay < 0 {
				delay = 0
			}
			timer.Reset(delay)
		}
	}
}

func (s *Service) EvaluatePeriodicState(ctx context.Context, now time.Time) error {
	if err := s.EvaluateStaleMonitoringInstances(ctx, now); err != nil {
		return err
	}
	if s.targets == nil {
		return nil
	}
	targetIDs, err := s.targets.ListIncidentTargetIDs(ctx)
	if err != nil {
		return fmt.Errorf("list targets for periodic sweep: %w", err)
	}
	for _, id := range targetIDs {
		if err := s.evaluateTarget(ctx, id, now, diagnostics.Periodic); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) EvaluateStaleMonitoringInstances(ctx context.Context, now time.Time) error {
	ids, err := s.monitoringInstances.ListIncidentMonitoringInstanceIDs(ctx)
	if err != nil {
		return fmt.Errorf("list monitoring instances for stale sweep: %w", err)
	}
	for _, id := range ids {
		if err := s.evaluateMonitoringInstanceHeartbeatOnly(ctx, id, now); err != nil {
			return err
		}
	}
	return nil
}

func isInactiveMonitoringInstance(record monitoringinstances.Record) bool {
	if record.MonitoringStatus == monitoringinstances.MonitoringPaused || record.MonitoringStatus == monitoringinstances.MonitoringMaintenance {
		return true
	}
	if record.LifecycleStatus == monitoringinstances.LifecycleRetired {
		return true
	}
	if record.ArchivedAt != nil || record.VPSLifecycleStatus == "archived" {
		return true
	}
	return false
}

func shouldRecoverIncidentsForTarget(record targets.TargetRecord) bool {
	if record.LifecycleStatus == targets.LifecycleRetired {
		return true
	}
	switch record.RunStatus {
	case targets.RunStatusPaused, targets.RunStatusMaintenance:
		return true
	default:
		return false
	}
}

func (s *Service) evaluateMonitoringInstanceHeartbeatOnly(ctx context.Context, monitoringInstanceID string, now time.Time) error {
	return s.evaluateObjectWithRetry(ctx, diagnostics.Periodic, ObjectTypeMonitoringInstance, monitoringInstanceID, now, func(attemptNow time.Time) evaluationAttemptResult {
		return s.evaluateMonitoringInstanceHeartbeatOnlyAttempt(ctx, monitoringInstanceID, attemptNow)
	})
}

func (s *Service) evaluateMonitoringInstance(ctx context.Context, monitoringInstanceID string, now time.Time) error {
	return s.evaluateMonitoringInstanceWithTrigger(ctx, monitoringInstanceID, now, heartbeatEvaluationTrigger{})
}

type heartbeatEvaluationTrigger struct {
	suppressTransitions bool
}

func heartbeatEvaluationTriggerForSync(heartbeats []syncing.HeartbeatPayload) heartbeatEvaluationTrigger {
	if len(heartbeats) == 0 {
		return heartbeatEvaluationTrigger{}
	}
	for _, heartbeat := range heartbeats {
		if !heartbeat.IsBackfilled {
			return heartbeatEvaluationTrigger{}
		}
	}
	return heartbeatEvaluationTrigger{suppressTransitions: true}
}

func (s *Service) evaluateMonitoringInstanceWithTrigger(ctx context.Context, monitoringInstanceID string, now time.Time, heartbeatTrigger heartbeatEvaluationTrigger) error {
	// A conflict invalidates the decision as well as the facts. Only the
	// initial queued attempt can omit work from an earlier committed check.
	var prior hostCheck
	if syncing.IsIncidentTask(ctx) {
		prior = s.hostChecks.take(monitoringInstanceID)
	}
	return s.evaluateObjectWithRetry(ctx, diagnostics.PostSync, ObjectTypeMonitoringInstance, monitoringInstanceID, now, func(attemptNow time.Time) evaluationAttemptResult {
		result := s.evaluateMonitoringInstanceAttempt(ctx, monitoringInstanceID, attemptNow, heartbeatTrigger, prior)
		prior = hostCheck{}
		return result
	})
}

func (s *Service) evaluateMonitoringInstanceHeartbeatOnlyAttempt(ctx context.Context, monitoringInstanceID string, now time.Time) evaluationAttemptResult {
	rowVersion, err := s.objectRowVersion(ctx, ObjectTypeMonitoringInstance, monitoringInstanceID)
	if err != nil {
		return evaluationAttemptResult{err: err}
	}
	record, err := s.monitoringInstances.GetMonitoringInstance(ctx, monitoringInstanceID)
	if err != nil {
		if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
			return evaluationAttemptResult{err: ErrIncidentProjectionObjectNotFound}
		}
		return evaluationAttemptResult{err: fmt.Errorf("get monitoring instance %q for incident evaluation: %w", monitoringInstanceID, err)}
	}
	previous, err := s.snapshots.ListActiveIncidents(ctx, ObjectTypeMonitoringInstance, monitoringInstanceID)
	if err != nil {
		return evaluationAttemptResult{err: fmt.Errorf("list previous monitoring instance incidents for %q: %w", monitoringInstanceID, err)}
	}
	if isInactiveMonitoringInstance(record) {
		if len(previous) == 0 {
			return evaluationAttemptResult{}
		}
		mutation := buildAdministrativeRecoveryMutation(ObjectTypeMonitoringInstance, monitoringInstanceID, rowVersion, previous, now, administrativeRecoverySummaryForMonitoringInstance(record))
		return s.applyEvaluationAttempt(ctx, mutation, nil, false)
	}
	previousByClass := incidentsByClass(previous)
	policySnapshot, err := s.resolveIncidentPolicySnapshot(ctx)
	if err != nil {
		return evaluationAttemptResult{err: err}
	}
	heartbeatPrevious := previousByClass[IncidentMonitoringInstanceHeartbeatMissing]
	heartbeat, err := s.evaluateHeartbeat(ctx, &record, now, heartbeatPrevious, policySnapshot.heartbeat)
	if err != nil {
		return evaluationAttemptResult{err: err}
	}
	// A healthy sweep must not invalidate a concurrent full evaluation just
	// to copy unrelated incidents. Still repair a stale persisted summary.
	if heartbeatPrevious == nil && heartbeat.Current == nil && heartbeat.Event == nil && heartbeat.Notification == nil {
		current, err := s.monitoringInstances.MonitoringInstanceSummaryCurrent(ctx, monitoringInstanceID)
		if err != nil {
			return evaluationAttemptResult{err: err}
		}
		if current {
			return evaluationAttemptResult{}
		}
	}
	evaluations := []classEvaluation{{
		class:  IncidentMonitoringInstanceHeartbeatMissing,
		result: heartbeat,
	}}
	mutation := buildMutation(ObjectTypeMonitoringInstance, monitoringInstanceID, rowVersion, previous, evaluations)
	result := s.applyEvaluationAttempt(ctx, mutation, evaluations, true)
	result.notificationPolicy = &policySnapshot.notification
	result.monitoringInstance = &record
	return result
}

func (s *Service) evaluateMonitoringInstanceAttempt(ctx context.Context, monitoringInstanceID string, now time.Time, heartbeatTrigger heartbeatEvaluationTrigger, prior hostCheck) evaluationAttemptResult {
	rowVersion, err := s.objectRowVersion(ctx, ObjectTypeMonitoringInstance, monitoringInstanceID)
	if err != nil {
		return evaluationAttemptResult{err: err}
	}
	record, err := s.monitoringInstances.GetMonitoringInstance(ctx, monitoringInstanceID)
	if err != nil {
		if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
			return evaluationAttemptResult{err: ErrIncidentProjectionObjectNotFound}
		}
		return evaluationAttemptResult{err: fmt.Errorf("get monitoring instance %q for incident evaluation: %w", monitoringInstanceID, err)}
	}
	previous, err := s.snapshots.ListActiveIncidents(ctx, ObjectTypeMonitoringInstance, monitoringInstanceID)
	if err != nil {
		return evaluationAttemptResult{err: fmt.Errorf("list previous monitoring instance incidents for %q: %w", monitoringInstanceID, err)}
	}
	if isInactiveMonitoringInstance(record) {
		if len(previous) == 0 {
			return evaluationAttemptResult{}
		}
		mutation := buildAdministrativeRecoveryMutation(ObjectTypeMonitoringInstance, monitoringInstanceID, rowVersion, previous, now, administrativeRecoverySummaryForMonitoringInstance(record))
		return s.applyEvaluationAttempt(ctx, mutation, nil, false)
	}
	previousByClass := incidentsByClass(previous)
	policySnapshot, resourcePolicy, err := s.hostEvaluationPolicies(ctx, record.Labels, now)
	if err != nil {
		return evaluationAttemptResult{err: err}
	}
	heartbeatPrevious := previousByClass[IncidentMonitoringInstanceHeartbeatMissing]
	heartbeatEvaluation := skip(heartbeatPrevious)
	if !heartbeatTrigger.suppressTransitions {
		heartbeatEvaluation, err = s.evaluateHeartbeat(ctx, &record, now, heartbeatPrevious, policySnapshot.heartbeat)
		if err != nil {
			return evaluationAttemptResult{err: err}
		}
	}
	latest, err := s.snapshots.GetLatestDiskSample(ctx, monitoringInstanceID, now.Add(-30*time.Minute))
	if err != nil {
		return evaluationAttemptResult{err: fmt.Errorf("list recent host samples for %q: %w", monitoringInstanceID, err)}
	}
	thresholds := policySnapshot.metrics
	evaluations := []classEvaluation{{
		class:  IncidentMonitoringInstanceHeartbeatMissing,
		result: heartbeatEvaluation,
	}}
	if latest != nil {
		evaluations = append(evaluations,
			classEvaluation{class: IncidentMonitoringInstanceDiskPressure, result: EvaluateMonitoringInstanceDiskPressure(previousByClass[IncidentMonitoringInstanceDiskPressure], monitoringInstanceID, latest, thresholds)},
			classEvaluation{class: IncidentMonitoringInstanceInodePressure, result: EvaluateMonitoringInstanceInodePressure(previousByClass[IncidentMonitoringInstanceInodePressure], monitoringInstanceID, latest, thresholds)},
		)
	}
	check := nextHostCheck(record, now, thresholds, resourcePolicy.SampleInterval, policySnapshot.triggers.HostTrend)
	pressure := previousByClass[IncidentMonitoringInstanceResourcePressure]
	if prior.canReuse(check) {
		check.trendAt = prior.trendAt
		if pressure == nil && prior.window.matches(latest, now) {
			count, err := s.snapshots.CountHostSamples(ctx, monitoringInstanceID, prior.window.oldest, now)
			if err != nil {
				return evaluationAttemptResult{err: fmt.Errorf("check resource window for %q: %w", monitoringInstanceID, err)}
			}
			if count == prior.window.count {
				check.window = prior.window
			}
		}
	}
	if check.window.count == 0 {
		samples, err := s.snapshots.ListResourceWindowHostSamples(ctx, monitoringInstanceID, now)
		if err != nil {
			return evaluationAttemptResult{err: fmt.Errorf("list resource window host samples for %q: %w", monitoringInstanceID, err)}
		}
		resource := EvaluateMonitoringInstanceResourcePressure(pressure, monitoringInstanceID, monitoringInstanceResourceSamplesFromHostSamples(samples), thresholds, resourcePolicy)
		evaluations = append(evaluations, classEvaluation{class: IncidentMonitoringInstanceResourcePressure, result: resource})
		if pressure == nil && resource.Current == nil && resource.Event == nil {
			check.window = unchangedWindowCandidate(samples, now)
		}
	}
	if check.trendAt.IsZero() {
		hostTrend, err := s.snapshots.GetHostTrendSummary(ctx, monitoringInstanceID, now.Add(-24*time.Hour))
		if err != nil {
			return evaluationAttemptResult{err: fmt.Errorf("list trend host samples for %q: %w", monitoringInstanceID, err)}
		}
		baselineStart, baselineEnd := trendBaselineWindow(now)
		baselines, err := s.snapshots.ListMonitoringInstanceHostDailyAggregates(ctx, monitoringInstanceID, baselineStart, baselineEnd)
		if err != nil {
			return evaluationAttemptResult{err: fmt.Errorf("list monitoring instance trend baselines for %q: %w", monitoringInstanceID, err)}
		}
		trend := evaluateMonitoringInstanceTrendSummary(previousByClass[IncidentMonitoringInstanceTrendDegradation], monitoringInstanceID, hostTrend, baselines, policySnapshot.triggers.HostTrend)
		evaluations = append(evaluations, classEvaluation{class: IncidentMonitoringInstanceTrendDegradation, result: trend})
		check.trendAt = now
	}

	mutation := buildMutation(ObjectTypeMonitoringInstance, monitoringInstanceID, rowVersion, previous, evaluations)
	result := s.applyEvaluationAttempt(ctx, mutation, evaluations, true)
	if syncing.IsIncidentTask(ctx) && result.err == nil && ctx.Err() == nil {
		s.hostChecks.record(monitoringInstanceID, check)
	}
	result.notificationPolicy = &policySnapshot.notification
	result.monitoringInstance = &record
	return result
}

func (s *Service) evaluateTarget(ctx context.Context, targetID string, now time.Time, source diagnostics.EvaluationSource) error {
	return s.evaluateObjectWithRetry(ctx, source, ObjectTypeTarget, targetID, now, func(attemptNow time.Time) evaluationAttemptResult {
		return s.evaluateTargetAttempt(ctx, targetID, attemptNow)
	})
}

func (s *Service) evaluateTargetAttempt(ctx context.Context, targetID string, now time.Time) evaluationAttemptResult {
	rowVersion, err := s.objectRowVersion(ctx, ObjectTypeTarget, targetID)
	if err != nil {
		return evaluationAttemptResult{err: err}
	}
	target, err := s.targets.GetIncidentTargetState(ctx, targetID)
	if err != nil {
		if errors.Is(err, targets.ErrTargetNotFound) {
			return evaluationAttemptResult{err: ErrIncidentProjectionObjectNotFound}
		}
		return evaluationAttemptResult{err: fmt.Errorf("get target %q for incident evaluation: %w", targetID, err)}
	}
	previous, err := s.snapshots.ListActiveIncidents(ctx, ObjectTypeTarget, targetID)
	if err != nil {
		return evaluationAttemptResult{err: fmt.Errorf("list previous target incidents for %q: %w", targetID, err)}
	}
	if shouldRecoverIncidentsForTarget(target) {
		if len(previous) == 0 {
			return evaluationAttemptResult{}
		}
		mutation := buildAdministrativeRecoveryMutation(ObjectTypeTarget, targetID, rowVersion, previous, now, administrativeRecoverySummaryForTarget(target))
		return s.applyEvaluationAttempt(ctx, mutation, nil, false)
	}
	previousByClass := incidentsByClass(previous)
	series, err := s.snapshots.ListProbeSeriesSummaries(ctx, targetID, now.Add(-6*time.Hour))
	if err != nil {
		return evaluationAttemptResult{err: fmt.Errorf("list recent probe observations for %q: %w", targetID, err)}
	}
	trend, err := s.snapshots.GetTargetTrendSummary(ctx, targetID, now.Add(-24*time.Hour))
	if err != nil {
		return evaluationAttemptResult{err: fmt.Errorf("list trend probe observations for %q: %w", targetID, err)}
	}
	baselineStart, baselineEnd := trendBaselineWindow(now)
	targetBaselines, err := s.snapshots.ListTargetProbeDailyAggregates(ctx, targetID, baselineStart, baselineEnd)
	if err != nil {
		return evaluationAttemptResult{err: fmt.Errorf("list target trend baselines for %q: %w", targetID, err)}
	}
	if len(series) == 0 && trend.Head == nil {
		mutation := buildMutation(ObjectTypeTarget, targetID, rowVersion, previous, nil)
		return s.applyEvaluationAttempt(ctx, mutation, nil, false)
	}
	policySnapshot, err := s.resolveIncidentPolicySnapshot(ctx)
	if err != nil {
		return evaluationAttemptResult{err: err}
	}

	heads := make([]runtimefacts.ProbeObservation, 0, len(series))
	for _, item := range series {
		heads = append(heads, item.Head)
	}

	evaluations := []classEvaluation{
		{class: IncidentTargetProbeFailure, result: evaluateTargetProbeFailureSummaries(previousByClass[IncidentTargetProbeFailure], targetID, series, policySnapshot.triggers.ProbeFailure)},
		{class: IncidentTargetTLSExpiry, result: evaluateTargetTLSExpiryAcrossSeries(previousByClass[IncidentTargetTLSExpiry], targetID, heads, policySnapshot.triggers.TLSExpiry)},
	}
	evaluations = append(evaluations, classEvaluation{
		class:  IncidentTargetLatencyTrendDegradation,
		result: evaluateTargetTrendSummary(previousByClass[IncidentTargetLatencyTrendDegradation], targetID, trend, targetBaselines, policySnapshot.triggers.LatencyTrend),
	})
	mutation := buildMutation(ObjectTypeTarget, targetID, rowVersion, previous, evaluations)
	result := s.applyEvaluationAttempt(ctx, mutation, evaluations, true)
	result.notificationPolicy = &policySnapshot.notification
	return result
}

type evaluationAttemptResult struct {
	evaluations        []classEvaluation
	appendNotification bool
	notificationPolicy *notificationPolicy
	monitoringInstance *monitoringinstances.Record
	conflict           bool
	err                error
}

func (s *Service) evaluateObjectWithRetry(ctx context.Context, source diagnostics.EvaluationSource, objectType ObjectType, objectID string, triggerNow time.Time, attempt func(time.Time) evaluationAttemptResult) error {
	attemptNow := triggerNow
	for attemptNumber := 0; attemptNumber < 2; attemptNumber++ {
		result := attempt(attemptNow)
		if result.err == nil {
			if !result.appendNotification {
				return nil
			}
			if result.notificationPolicy != nil {
				return s.appendNotificationRecordsWithPolicy(ctx, objectType, objectID, result.evaluations, *result.notificationPolicy, result.monitoringInstance)
			}
			return s.appendNotificationRecords(ctx, objectType, objectID, result.evaluations)
		}
		if errors.Is(result.err, ErrIncidentProjectionObjectNotFound) {
			return nil
		}
		if !result.conflict {
			s.diagnostics.EvaluationError(ctx)
			s.diagnostics.Interrupted(ctx, ctx.Err())
			return result.err
		}
		s.diagnostics.Conflict(ctx, source, objectType == ObjectTypeTarget, attemptNumber == 0)
		if attemptNumber == 0 {
			freshNow := s.now()
			if freshNow.After(triggerNow) {
				attemptNow = freshNow
			} else {
				attemptNow = triggerNow
			}
			continue
		}
		s.diagnostics.EvaluationError(ctx)
		s.warnProjectionConflictRetryExhausted(source, objectType)
		return nil
	}
	return nil
}

func (s *Service) objectRowVersion(ctx context.Context, objectType ObjectType, objectID string) (string, error) {
	rowVersion, err := s.snapshots.GetObjectRowVersion(ctx, objectType, objectID)
	if err != nil {
		return "", fmt.Errorf("get %s incident projection row version: %w", objectType, err)
	}
	if rowVersion == "" {
		return "", fmt.Errorf("get %s incident projection row version: empty row version", objectType)
	}
	return rowVersion, nil
}

func (s *Service) applyEvaluationAttempt(ctx context.Context, mutation IncidentMutation, evaluations []classEvaluation, appendNotification bool) evaluationAttemptResult {
	err := s.writer.ApplyIncidentMutation(ctx, mutation)
	return evaluationAttemptResult{
		evaluations:        evaluations,
		appendNotification: appendNotification,
		conflict:           err != nil && errors.Is(err, ErrIncidentProjectionConflict),
		err:                err,
	}
}

func buildAdministrativeRecoveryMutation(objectType ObjectType, objectID, expectedObjectRowVersion string, previous []IncidentRecord, now time.Time, summary string) IncidentMutation {
	events := make([]StateChangeEventRecord, 0, len(previous))
	for _, incident := range previous {
		events = append(events, StateChangeEventRecord{
			IncidentID:          incident.IncidentID,
			IncidentClass:       incident.IncidentClass,
			ObjectType:          objectType,
			ObjectID:            objectID,
			EventType:           EventIncidentClosedByManagement,
			ClosureReason:       summary,
			Severity:            incident.Severity,
			Summary:             summary,
			CreatedAt:           canonicalMonitoringEventTime(now),
			IsBackfilled:        false,
			Provenance:          MonitoringEventProvenanceCenter,
			ProducerVersion:     MonitoringEventProducerVersion,
			RuleVersion:         MonitoringEventIncidentRuleVersion,
			PriorState:          monitoringEventIncidentState(incident.Severity),
			ResultingState:      "closed_by_management",
			CorrectionOfEventID: "",
		})
	}
	return IncidentMutation{
		ObjectType:               objectType,
		ObjectID:                 objectID,
		ExpectedObjectRowVersion: expectedObjectRowVersion,
		Active:                   []IncidentRecord{},
		Events:                   events,
	}
}

func (s *Service) warnProjectionConflictRetryExhausted(source diagnostics.EvaluationSource, objectType ObjectType) {
	now := s.now()
	s.projectionConflictWarnMu.Lock()
	last := s.projectionConflictWarnAt[objectType]
	if !last.IsZero() && now.Before(last.Add(time.Minute)) {
		s.projectionConflictWarnMu.Unlock()
		return
	}
	s.projectionConflictWarnAt[objectType] = now
	s.projectionConflictWarnMu.Unlock()
	s.logger.Error(
		"incident projection conflict retry exhausted",
		"error", ErrIncidentProjectionConflict,
		"source", source,
		"object_type", objectType,
		"classification", "concurrent_update",
	)
}

func administrativeRecoverySummaryForMonitoringInstance(record monitoringinstances.Record) string {
	if record.ArchivedAt != nil || record.VPSLifecycleStatus == "archived" {
		return "监控实例已归档，当前异常按行政下线收敛"
	}
	if record.LifecycleStatus == monitoringinstances.LifecycleRetired {
		return "监控实例已退役，当前异常按行政下线收敛"
	}
	if record.MonitoringStatus == monitoringinstances.MonitoringMaintenance {
		return "监控实例处于维护中，当前异常按维护状态收敛"
	}
	if record.MonitoringStatus == monitoringinstances.MonitoringPaused {
		return "监控实例已暂停，当前异常按暂停状态收敛"
	}
	return "监控实例非运行态，当前异常按行政状态收敛"
}

func administrativeRecoverySummaryForTarget(record targets.TargetRecord) string {
	if record.LifecycleStatus == targets.LifecycleRetired {
		return "Target 已归档，当前异常按行政下线收敛"
	}
	if record.RunStatus == targets.RunStatusPaused {
		return "Target 已暂停，当前异常按暂停状态收敛"
	}
	return "Target 非运行态，当前异常按行政状态收敛"
}

type incidentPolicySnapshot struct {
	heartbeat    HeartbeatIncidentPolicy
	metrics      MetricThresholds
	triggers     centersettings.IncidentTriggers
	notification notificationPolicy
}

type notificationPolicy struct {
	notifyOnStarted   bool
	notifyOnEscalated bool
	notifyOnRecovered bool
}

func defaultNotificationPolicy() notificationPolicy {
	return notificationPolicyFromDefaults(centersettings.Default().IncidentDefaults)
}

// MetricThresholdsFromDefaults builds MetricThresholds from settings.IncidentDefaults.
// Zero or negative values fall back to the original hardcoded defaults.
func MetricThresholdsFromDefaults(defaults centersettings.IncidentDefaults) MetricThresholds {
	t := DefaultMetricThresholds()
	t.Resource = defaults.EffectiveTriggers().Resource
	if defaults.CPUWarningPct > 0 {
		t.CPUWarningPct = defaults.CPUWarningPct
	}
	if defaults.CPUAlertPct > 0 {
		t.CPUAlertPct = defaults.CPUAlertPct
	}
	if defaults.CPUCriticalPct > 0 {
		t.CPUCriticalPct = defaults.CPUCriticalPct
	}
	if defaults.MemWarningPct > 0 {
		t.MemWarningPct = defaults.MemWarningPct
	}
	if defaults.MemAlertPct > 0 {
		t.MemAlertPct = defaults.MemAlertPct
	}
	if defaults.MemCriticalPct > 0 {
		t.MemCriticalPct = defaults.MemCriticalPct
	}
	if defaults.DiskWarningPct > 0 {
		t.DiskWarningPct = defaults.DiskWarningPct
	}
	if defaults.DiskAlertPct > 0 {
		t.DiskAlertPct = defaults.DiskAlertPct
	}
	if defaults.DiskCriticalPct > 0 {
		t.DiskCriticalPct = defaults.DiskCriticalPct
	}
	if defaults.InodeWarningPct > 0 {
		t.InodeWarningPct = defaults.InodeWarningPct
	}
	if defaults.InodeAlertPct > 0 {
		t.InodeAlertPct = defaults.InodeAlertPct
	}
	if defaults.InodeCriticalPct > 0 {
		t.InodeCriticalPct = defaults.InodeCriticalPct
	}
	if defaults.IOWaitWarningPct > 0 {
		t.IOWaitWarningPct = defaults.IOWaitWarningPct
	}
	if defaults.IOWaitCriticalPct > 0 {
		t.IOWaitCriticalPct = defaults.IOWaitCriticalPct
	}
	t.IOWaitAlertPct = midpointInt(t.IOWaitWarningPct, t.IOWaitCriticalPct)
	if defaults.Load5Warning > 0 {
		t.Load5Warning = defaults.Load5Warning
	}
	if defaults.Load5Critical > 0 {
		t.Load5Critical = defaults.Load5Critical
	}
	t.Load5Alert = midpointFloat(t.Load5Warning, t.Load5Critical)
	return t
}

func midpointInt(low, high int) int {
	if high <= low {
		return low
	}
	return low + (high-low)/2
}

func midpointFloat(low, high float64) float64 {
	if high <= low {
		return low
	}
	return low + (high-low)/2
}

func notificationPolicyFromDefaults(defaults centersettings.IncidentDefaults) notificationPolicy {
	return notificationPolicy{
		notifyOnStarted:   defaults.NotifyOnStarted,
		notifyOnEscalated: defaults.NotifyOnEscalated,
		notifyOnRecovered: defaults.NotifyOnRecovered,
	}
}

func (p notificationPolicy) enabled(reason NotificationReason) bool {
	switch reason {
	case NotificationReasonStarted:
		return p.notifyOnStarted
	case NotificationReasonEscalated:
		return p.notifyOnEscalated
	case NotificationReasonRecovered:
		return p.notifyOnRecovered
	default:
		return true
	}
}

func (s *Service) sweepIntervalFor(ctx context.Context) time.Duration {
	if s.settingsRepo == nil {
		return s.fallbackSweepInterval
	}
	var defaults centersettings.IncidentDefaults
	if source, ok := s.settingsRepo.(effectiveIncidentDefaultsSource); ok {
		persisted, exists, err := source.GetEffectiveIncidentDefaults(ctx)
		if err != nil || !exists {
			return s.fallbackSweepInterval
		}
		defaults = persisted
	} else {
		settings, err := s.settingsRepo.GetSettings(ctx)
		if err != nil {
			return s.fallbackSweepInterval
		}
		defaults = settings.IncidentDefaults
	}
	validated, err := centersettings.ValidateIncidentDefaults(defaults)
	if err != nil {
		return s.fallbackSweepInterval
	}
	return time.Duration(validated.SweepIntervalSeconds) * time.Second
}

// One effective settings read per full attempt keeps cadence and thresholds
// consistent. A CAS retry enters here again with the new labels and policy.
func (s *Service) hostEvaluationPolicies(ctx context.Context, labels []string, now time.Time) (incidentPolicySnapshot, ResourcePressurePolicy, error) {
	if s.settingsRepo == nil {
		policy, err := s.resolveIncidentPolicySnapshot(ctx)
		if err != nil {
			return incidentPolicySnapshot{}, ResourcePressurePolicy{}, err
		}
		resource, err := resourcePressurePolicy(centersettings.Default(), labels, now)
		return policy, resource, err
	}
	settings, err := s.settingsRepo.GetSettings(ctx)
	if err != nil {
		return incidentPolicySnapshot{}, ResourcePressurePolicy{}, fmt.Errorf("read center settings for resource pressure: %w", err)
	}
	resource, err := resourcePressurePolicy(settings, labels, now)
	if err != nil {
		return incidentPolicySnapshot{}, ResourcePressurePolicy{}, err
	}
	policy, err := incidentPolicyFromDefaults(settings.IncidentDefaults)
	return policy, resource, err
}

func resourcePressurePolicy(settings centersettings.CenterSettings, labels []string, now time.Time) (ResourcePressurePolicy, error) {
	tier := centersettings.ResolveHostSampleFrequencyTier(settings.HostSampleFrequencyTier, labels, settings.OverrideRules)
	var interval time.Duration
	switch tier {
	case targets.FrequencyTier5s:
		interval = 5 * time.Second
	case targets.FrequencyTier1m:
		interval = time.Minute
	case targets.FrequencyTier5m:
		interval = 5 * time.Minute
	case targets.FrequencyTier15m:
		interval = 15 * time.Minute
	case targets.FrequencyTier6h:
		interval = 6 * time.Hour
	default:
		return ResourcePressurePolicy{}, errors.New("invalid resource pressure sample frequency tier")
	}
	return ResourcePressurePolicy{EvaluatedAt: now, SampleInterval: interval}, nil
}

func (s *Service) resolveIncidentPolicySnapshot(ctx context.Context) (incidentPolicySnapshot, error) {
	if s.settingsRepo == nil {
		defaults := centersettings.Default().IncidentDefaults
		return incidentPolicySnapshot{
			heartbeat: HeartbeatIncidentPolicy{
				HeartbeatInterval:      s.fallbackHeartbeatInterval,
				MissingThreshold:       defaults.StaleThresholdIntervals,
				RecoverySuccesses:      heartbeatRecoverySuccesses,
				RecoveryMaxIntervalGap: 2 * s.fallbackHeartbeatInterval,
			},
			metrics:      MetricThresholdsFromDefaults(defaults),
			triggers:     defaults.EffectiveTriggers(),
			notification: notificationPolicyFromDefaults(defaults),
		}, nil
	}

	var defaults centersettings.IncidentDefaults
	if source, ok := s.settingsRepo.(effectiveIncidentDefaultsSource); ok {
		persisted, exists, err := source.GetEffectiveIncidentDefaults(ctx)
		if err != nil {
			return incidentPolicySnapshot{}, fmt.Errorf("read persisted incident defaults: %w", err)
		}
		if exists {
			defaults = persisted
		} else {
			settings, err := s.settingsRepo.GetSettings(ctx)
			if err != nil {
				return incidentPolicySnapshot{}, fmt.Errorf("read center settings for incident policy: %w", err)
			}
			defaults = settings.IncidentDefaults
		}
	} else {
		settings, err := s.settingsRepo.GetSettings(ctx)
		if err != nil {
			return incidentPolicySnapshot{}, fmt.Errorf("read center settings for incident policy: %w", err)
		}
		defaults = settings.IncidentDefaults
	}

	return incidentPolicyFromDefaults(defaults)
}

func incidentPolicyFromDefaults(defaults centersettings.IncidentDefaults) (incidentPolicySnapshot, error) {
	validated, err := centersettings.ValidateIncidentDefaults(defaults)
	if err != nil {
		return incidentPolicySnapshot{}, fmt.Errorf("validate incident policy settings: %w", err)
	}
	heartbeatInterval := time.Duration(validated.HeartbeatIntervalSeconds) * time.Second
	return incidentPolicySnapshot{
		heartbeat: HeartbeatIncidentPolicy{
			HeartbeatInterval:      heartbeatInterval,
			MissingThreshold:       validated.StaleThresholdIntervals,
			RecoverySuccesses:      heartbeatRecoverySuccesses,
			RecoveryMaxIntervalGap: 2 * heartbeatInterval,
		},
		metrics:      MetricThresholdsFromDefaults(validated),
		triggers:     validated.EffectiveTriggers(),
		notification: notificationPolicyFromDefaults(validated),
	}, nil
}

func (s *Service) evaluateHeartbeat(ctx context.Context, record *monitoringinstances.Record, now time.Time, previous *IncidentRecord, policy HeartbeatIncidentPolicy) (EvaluationResult, error) {
	if deadline := record.HeartbeatReconnectUntil; deadline != nil {
		// A deadline only starts the missing clock. It cannot establish recovery,
		// even if the database still has three receipts from before the outage.
		if now.Before(*deadline) {
			return noop(previous), nil
		}
		result := EvaluateMonitoringInstanceHeartbeatMissing(previous, record.MonitoringInstanceID, now, deadline, policy, nil)
		if previous != nil && result.Transition != TransitionEscalated {
			return noop(previous), nil
		}
		if result.Current != nil {
			result = s.describeHeartbeatLoss(result, deadline, now)
		}
		return result, nil
	}

	last := record.LastLiveHeartbeatAt
	if last == nil {
		last = record.LastHeartbeatAt
	}
	var receipts []LiveHeartbeatReceipt
	if previous != nil && last != nil && validHeartbeatIncidentPolicy(policy) && heartbeatMissedIntervals(now, *last, policy.HeartbeatInterval) < policy.MissingThreshold {
		var err error
		receipts, err = s.snapshots.ListRecentLiveHeartbeatReceipts(ctx, record.MonitoringInstanceID, previous.StartedAt)
		if err != nil {
			return EvaluationResult{}, fmt.Errorf("list recent live heartbeat receipts for %q: %w", record.MonitoringInstanceID, err)
		}
	}
	result := EvaluateMonitoringInstanceHeartbeatMissing(previous, record.MonitoringInstanceID, now, last, policy, receipts)
	if result.Current != nil && last != nil && HeartbeatIsStale(now, *last, policy) {
		// LastHeartbeatAt may be a backfilled Agent timestamp. Only the live
		// receipt can establish the start of a Center observation interval.
		result = s.describeHeartbeatLoss(result, record.LastLiveHeartbeatAt, now)
	}
	return result, nil
}

func (s *Service) notificationPolicyFor(ctx context.Context) notificationPolicy {
	policy := defaultNotificationPolicy()
	if s.settingsRepo == nil {
		return policy
	}
	if source, ok := s.settingsRepo.(effectiveIncidentDefaultsSource); ok {
		defaults, exists, err := source.GetEffectiveIncidentDefaults(ctx)
		if err == nil && exists {
			return notificationPolicyFromDefaults(defaults)
		}
	}
	settings, err := s.settingsRepo.GetSettings(ctx)
	if err != nil {
		return policy
	}
	return notificationPolicyFromDefaults(settings.IncidentDefaults)
}

type classEvaluation struct {
	class  IncidentClass
	result EvaluationResult
}

func buildMutation(objectType ObjectType, objectID, expectedObjectRowVersion string, previous []IncidentRecord, evaluations []classEvaluation) IncidentMutation {
	activeByClass := incidentsByClass(previous)
	mutation := IncidentMutation{
		ObjectType:               objectType,
		ObjectID:                 objectID,
		ExpectedObjectRowVersion: expectedObjectRowVersion,
		Active:                   make([]IncidentRecord, 0),
		Events:                   make([]StateChangeEventRecord, 0),
	}

	for _, evaluation := range evaluations {
		switch evaluation.result.Transition {
		case TransitionRecovered:
			delete(activeByClass, evaluation.class)
		case TransitionSkipped:
		default:
			if evaluation.result.Current != nil {
				activeByClass[evaluation.class] = evaluation.result.Current
			}
		}
		if evaluation.result.Event != nil {
			mutation.Events = append(mutation.Events, *evaluation.result.Event)
		}
	}

	for _, incident := range activeByClass {
		mutation.Active = append(mutation.Active, *incident)
	}
	sort.Slice(mutation.Active, func(i, j int) bool {
		return mutation.Active[i].IncidentClass < mutation.Active[j].IncidentClass
	})
	return mutation
}

func (s *Service) appendNotificationRecords(ctx context.Context, objectType ObjectType, objectID string, evaluations []classEvaluation) error {
	for i, evaluation := range evaluations {
		if evaluation.result.Notification != nil {
			return s.appendNotificationRecordsWithPolicy(ctx, objectType, objectID, evaluations[i:], s.notificationPolicyFor(ctx), nil)
		}
	}
	return nil
}

func (s *Service) appendNotificationRecordsWithPolicy(ctx context.Context, objectType ObjectType, objectID string, evaluations []classEvaluation, policy notificationPolicy, monitoringInstance *monitoringinstances.Record) error {
	records := make([]NotificationRecordWrite, 0)
	for i, evaluation := range evaluations {
		if ctx.Err() != nil {
			for _, pending := range evaluations[i:] {
				if pending.result.Notification != nil {
					s.diagnostics.Interrupted(ctx, ctx.Err())
					break
				}
			}
			break
		}
		if evaluation.result.Notification == nil {
			continue
		}
		decision := evaluation.result.Notification
		base := notificationRecordBase(evaluation, objectType, objectID, decision)
		deliverySummary := incidentNotificationDeliverySummary(evaluation, objectType, objectID, decision, monitoringInstance)
		base.Summary = deliverySummary
		shouldSend := decision.ShouldSend && policy.enabled(decision.Reason)
		if shouldSend && s.dispatcher != nil {
			finishSending := diagnostics.EnterSlotStage(ctx, diagnostics.Notifying)
			deliveries := s.dispatcher.Dispatch(ctx, deliverySummary)
			finishSending()
			for _, delivery := range deliveries {
				if delivery.Status == DeliveryStatusFailed || delivery.Status == "" {
					s.diagnostics.NotificationFailure(ctx)
					s.diagnostics.Interrupted(ctx, ctx.Err())
				}
			}
			if len(deliveries) == 0 && ctx.Err() != nil {
				s.diagnostics.Interrupted(ctx, ctx.Err())
				break
			}
			records = append(records, s.notificationRecordsFromDeliveries(base, deliveries)...)
			continue
		}
		records = append(records, s.suppressedNotificationRecords(ctx, base)...)
	}
	if len(records) == 0 {
		return nil
	}
	defer diagnostics.EnterSlotStage(ctx, diagnostics.Recording)()
	writeCtx, cancel := syncing.IncidentRecordContext(ctx)
	defer cancel()
	err := s.writer.AppendNotificationRecords(writeCtx, records)
	if err != nil {
		s.diagnostics.RecordFailure(ctx)
		s.diagnostics.Interrupted(ctx, writeCtx.Err())
	}
	return err
}

func incidentNotificationDeliverySummary(evaluation classEvaluation, objectType ObjectType, objectID string, decision *NotificationDecision, monitoringInstance *monitoringinstances.Record) string {
	if decision == nil || objectType != ObjectTypeMonitoringInstance || evaluation.class != IncidentMonitoringInstanceHeartbeatMissing {
		if decision == nil {
			return ""
		}
		return decision.Summary
	}

	var eventLabel string
	switch decision.Reason {
	case NotificationReasonStarted:
		eventLabel = "心跳缺失"
	case NotificationReasonEscalated:
		eventLabel = "心跳缺失升级"
	case NotificationReasonRecovered:
		eventLabel = "心跳恢复"
	default:
		return decision.Summary
	}

	displayName := "未命名监控实例"
	if monitoringInstance != nil && monitoringInstance.MonitoringInstanceID == objectID {
		if value := sanitizeHeartbeatNotificationDisplayName(monitoringInstance.DisplayName); value != "" {
			displayName = value
		}
	}
	return fmt.Sprintf("VPS/监控实例：%s（%s）\n事件：%s\n详情：%s", displayName, objectID, eventLabel, decision.Summary)
}

func sanitizeHeartbeatNotificationDisplayName(value string) string {
	value = strings.Map(func(r rune) rune {
		if isBidiControl(r) {
			return -1
		}
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxHeartbeatNotificationDisplayNameRunes {
		return value
	}
	prefix := strings.TrimSpace(string(runes[:maxHeartbeatNotificationDisplayNameRunes-1]))
	if prefix == "" {
		return ""
	}
	return prefix + "…"
}

func isBidiControl(r rune) bool {
	return r == '\u061c' ||
		r == '\u200e' ||
		r == '\u200f' ||
		(r >= '\u202a' && r <= '\u202e') ||
		(r >= '\u2066' && r <= '\u2069')
}

func notificationRecordBase(evaluation classEvaluation, objectType ObjectType, objectID string, decision *NotificationDecision) NotificationRecordWrite {
	channel := decision.Channel
	if channel == "" {
		channel = NotificationChannelTelegram
	}
	return NotificationRecordWrite{
		IncidentID:     incidentIdentity(evaluation),
		ObjectType:     objectType,
		ObjectID:       objectID,
		Channel:        channel,
		DeliveryStatus: DeliveryStatusSuppressed,
		Summary:        decision.Summary,
	}
}

func (s *Service) notificationRecordsFromDeliveries(base NotificationRecordWrite, deliveries []NotificationDelivery) []NotificationRecordWrite {
	if len(deliveries) == 0 {
		return []NotificationRecordWrite{base}
	}
	records := make([]NotificationRecordWrite, 0, len(deliveries))
	for _, delivery := range deliveries {
		record := base
		if delivery.Channel != "" {
			record.Channel = delivery.Channel
		}
		record.DeliveryStatus = delivery.Status
		if record.DeliveryStatus == "" {
			record.DeliveryStatus = DeliveryStatusFailed
		}
		if record.DeliveryStatus == DeliveryStatusSent {
			now := s.now()
			record.SentAt = &now
		}
		if record.DeliveryStatus == DeliveryStatusFailed && delivery.Error != nil {
			reason := "delivery_failed"
			if class, ok := notify.ClassifySendFailure(delivery.Error); ok {
				reason = notify.NewSendFailure(class).Error()
			} else if errors.Is(delivery.Error, errNotificationSettingsUnavailable) {
				reason = errNotificationSettingsUnavailable.Error()
			}
			s.logger.Error("send incident notification failed", "object_type", base.ObjectType, "object_id", base.ObjectID, "channel", record.Channel, "error", reason)
		}
		records = append(records, record)
	}
	return records
}

func (s *Service) suppressedNotificationRecords(ctx context.Context, base NotificationRecordWrite) []NotificationRecordWrite {
	channels := []NotificationChannel(nil)
	if resolver, ok := s.dispatcher.(NotificationChannelResolver); ok {
		channels = resolver.NotificationChannels(ctx)
	}
	if len(channels) == 0 && ctx.Err() != nil {
		return nil
	}
	if len(channels) == 0 {
		channels = []NotificationChannel{base.Channel}
	}
	records := make([]NotificationRecordWrite, 0, len(channels))
	for _, channel := range uniqueNotificationChannels(channels) {
		record := base
		record.Channel = channel
		record.DeliveryStatus = DeliveryStatusSuppressed
		records = append(records, record)
	}
	return records
}

func uniqueNotificationChannels(channels []NotificationChannel) []NotificationChannel {
	seen := map[NotificationChannel]struct{}{}
	out := make([]NotificationChannel, 0, len(channels))
	for _, channel := range channels {
		if channel == "" {
			continue
		}
		if _, ok := seen[channel]; ok {
			continue
		}
		seen[channel] = struct{}{}
		out = append(out, channel)
	}
	return out
}

func incidentIdentity(evaluation classEvaluation) string {
	if evaluation.result.Current != nil {
		return evaluation.result.Current.IncidentID
	}
	if evaluation.result.Event != nil {
		return evaluation.result.Event.IncidentID
	}
	return ""
}

func incidentsByClass(records []IncidentRecord) map[IncidentClass]*IncidentRecord {
	out := make(map[IncidentClass]*IncidentRecord, len(records))
	for i := range records {
		out[records[i].IncidentClass] = &records[i]
	}
	return out
}

func monitoringInstanceResourceSamplesFromHostSamples(hostSamples []runtimefacts.HostSample) []MonitoringInstanceResourceSample {
	resourceSamples := make([]MonitoringInstanceResourceSample, 0, len(hostSamples))
	for _, sample := range hostSamples {
		resourceSamples = append(resourceSamples, MonitoringInstanceResourceSample{
			ObservedAt:         sample.ObservedAt,
			ReceivedAt:         sample.ReceivedAt,
			CPUUsagePct:        sample.CPUUsagePct,
			CPURatesValid:      sample.CPURatesValid,
			NormalizedLoad5:    sample.Load5,
			MemUsedPct:         sample.MemUsedPct,
			MemAvailableBytes:  sample.MemAvailableBytes,
			SwapUsedPct:        sample.SwapUsedPct,
			CPUIOWaitPct:       sample.CPUIOWaitPct,
			CPUStealPct:        sample.CPUStealPct,
			MaintenanceContext: sample.MaintenanceContext,
			IsBackfilled:       sample.IsBackfilled,
		})
	}
	return resourceSamples
}

func trendBaselineWindow(now time.Time) (time.Time, time.Time) {
	utc := now.UTC()
	end := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
	return end.AddDate(0, 0, -7), end
}

func uniqueTargetIDs(items []observations.ProbeObservationWrite) []string {
	seen := map[string]struct{}{}
	targetIDs := make([]string, 0)
	for _, item := range items {
		if item.TargetID == "" {
			continue
		}
		if _, ok := seen[item.TargetID]; ok {
			continue
		}
		seen[item.TargetID] = struct{}{}
		targetIDs = append(targetIDs, item.TargetID)
	}
	sort.Strings(targetIDs)
	return targetIDs
}

func evaluateTargetProbeFailureAcrossSeries(previous *IncidentRecord, targetID string, observations []runtimefacts.ProbeObservation, triggers centersettings.ProbeFailureTriggers) EvaluationResult {
	return evaluateTargetProbeFailureSummaries(previous, targetID, summarizeProbeSeries(observations), triggers)
}

func evaluateTargetProbeFailureSummaries(previous *IncidentRecord, targetID string, grouped []ProbeSeriesSummary, triggers centersettings.ProbeFailureTriggers) EvaluationResult {
	activeResults := make([]EvaluationResult, 0)
	recoveryEligibleCount := 0
	recoverySuppressed := false
	recoveryBackfilled := false
	latestObservedAt := time.Time{}
	tcpMonitoringInstances := map[string]struct{}{}
	httpProbeItems := map[string]struct{}{}

	for _, series := range grouped {
		head := series.Head
		severity, active := probeFailureCountSeverity(head.ProbeKind, series.FailureCount, triggers)
		if head.ObservedAt.After(latestObservedAt) {
			latestObservedAt = head.ObservedAt
		}
		if active && !head.MaintenanceContext && !head.IsBackfilled {
			summary := fmt.Sprintf("%s 探针连续失败 %d 次", head.ProbeKind, series.FailureCount)
			if head.ErrorSummary != "" {
				summary = fmt.Sprintf("%s（%s）", summary, head.ErrorSummary)
			}
			result := evaluateTransition(nil, ObjectTypeTarget, targetID, IncidentTargetProbeFailure, severity, head.ObservedAt, summary, MonitoringEventProvenanceAgentSync)
			activeResults = append(activeResults, result)
			if head.ProbeKind == agentapi.ProbeKindTCP && head.MonitoringInstanceID != "" {
				tcpMonitoringInstances[head.MonitoringInstanceID] = struct{}{}
			}
			if head.ProbeKind == agentapi.ProbeKindHTTP && head.ProbeItemID != "" {
				httpProbeItems[head.ProbeItemID] = struct{}{}
			}
		}
		if series.SuccessCount >= 2 {
			recoveryEligibleCount++
			recoveryBackfilled = recoveryBackfilled || head.IsBackfilled
			if head.MaintenanceContext || head.IsBackfilled {
				recoverySuppressed = true
			}
		}
	}

	if len(activeResults) == 0 {
		if previous != nil && recoveryEligibleCount == len(grouped) && len(grouped) > 0 {
			result := recoverIfNeeded(previous, latestObservedAt, "探针已连续成功恢复", MonitoringEventProvenanceAgentSync, recoveryBackfilled)
			if recoverySuppressed {
				return suppressNotification(result)
			}
			return result
		}
		return noop(previous)
	}

	severity := activeResults[0].Current.Severity
	summary := activeResults[0].Current.SourceSummary
	for _, result := range activeResults[1:] {
		if severityRank(result.Current.Severity) > severityRank(severity) {
			severity = result.Current.Severity
			summary = result.Current.SourceSummary
		}
	}
	if len(tcpMonitoringInstances) >= triggers.TCPCriticalExecutorCount {
		severity = SeverityCritical
		summary = "TCP 探针在多个执行监控实例上持续失败"
	}
	if len(httpProbeItems) >= triggers.HTTPCriticalItemCount {
		severity = SeverityCritical
		summary = "HTTP 多个 ProbeItem 同时异常"
	}
	return evaluateTransition(previous, ObjectTypeTarget, targetID, IncidentTargetProbeFailure, severity, latestObservedAt, summary, MonitoringEventProvenanceAgentSync)
}

func evaluateTargetTLSExpiryAcrossSeries(previous *IncidentRecord, targetID string, observations []runtimefacts.ProbeObservation, triggers centersettings.TLSExpiryTriggers) EvaluationResult {
	tlsObservations := make([]runtimefacts.ProbeObservation, 0)
	for _, observation := range observations {
		if observation.ProbeKind == agentapi.ProbeKindTLS {
			tlsObservations = append(tlsObservations, observation)
		}
	}
	if len(tlsObservations) == 0 {
		return noop(previous)
	}
	grouped := groupProbeSeries(tlsObservations)
	activeResults := make([]EvaluationResult, 0)
	recoveryEligibleCount := 0
	recoverySuppressed := false
	recoveryBackfilled := false
	latestObservedAt := time.Time{}

	for _, series := range grouped {
		result := evaluateTargetTLSExpiry(nil, targetID, series, triggers)
		if len(series) > 0 && series[0].ObservedAt.After(latestObservedAt) {
			latestObservedAt = series[0].ObservedAt
		}
		if result.Current != nil {
			activeResults = append(activeResults, result)
		}
		if len(series) > 0 && series[0].TLSExpiryDays != nil && *series[0].TLSExpiryDays > triggers.WarningDays {
			recoveryEligibleCount++
			recoveryBackfilled = recoveryBackfilled || series[0].IsBackfilled
			if observationSeriesSuppressed(series) {
				recoverySuppressed = true
			}
		}
	}

	if len(activeResults) == 0 {
		if previous != nil && recoveryEligibleCount == len(grouped) && len(grouped) > 0 {
			result := recoverIfNeeded(previous, latestObservedAt, "TLS 到期风险解除", MonitoringEventProvenanceAgentSync, recoveryBackfilled)
			if recoverySuppressed {
				return suppressNotification(result)
			}
			return result
		}
		return noop(previous)
	}

	severity := activeResults[0].Current.Severity
	summary := activeResults[0].Current.SourceSummary
	for _, result := range activeResults[1:] {
		if severityRank(result.Current.Severity) > severityRank(severity) {
			severity = result.Current.Severity
			summary = result.Current.SourceSummary
		}
	}
	return evaluateTransition(previous, ObjectTypeTarget, targetID, IncidentTargetTLSExpiry, severity, latestObservedAt, summary, MonitoringEventProvenanceAgentSync)
}

func groupProbeSeries(observations []runtimefacts.ProbeObservation) [][]runtimefacts.ProbeObservation {
	grouped := map[string][]runtimefacts.ProbeObservation{}
	keys := make([]string, 0)
	for _, observation := range normalizeProbeObservations(observations) {
		key := observation.ProbeItemID + "|" + observation.MonitoringInstanceID
		if _, ok := grouped[key]; !ok {
			keys = append(keys, key)
		}
		grouped[key] = append(grouped[key], observation)
	}
	sort.Strings(keys)
	out := make([][]runtimefacts.ProbeObservation, 0, len(keys))
	for _, key := range keys {
		out = append(out, normalizeProbeObservations(grouped[key]))
	}
	return out
}

func observationSeriesSuppressed(series []runtimefacts.ProbeObservation) bool {
	if len(series) == 0 {
		return false
	}
	return series[0].MaintenanceContext || series[0].IsBackfilled
}

type PostgresSnapshotReader struct {
	db incidentSnapshotDB
}

type incidentSnapshotDB interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

const monitoringInstanceRowVersionSQL = `select xmin::text from monitoring_instances where monitoring_instance_id = $1`
const targetRowVersionSQL = `select xmin::text from targets where target_id = $1`

const incidentRecentLiveHeartbeatReceiptsSQL = `
	with recent_live as materialized (
		select sync_batch_id, received_at, id
		from monitoring_instance_heartbeats
		where monitoring_instance_id = $1
			and received_at > $2
			and is_backfilled = false
		order by received_at desc, id desc
		limit $3
	), ranked as (
		select
			sync_batch_id,
			received_at,
			id,
			row_number() over (
				partition by sync_batch_id
				order by received_at desc, id desc
			) as batch_rank
		from recent_live
	)
	select sync_batch_id, received_at
	from ranked
	where batch_rank = 1
	order by received_at desc, id desc
	limit 3`

const incidentResourceWindowHostSamplesSQL = `
	with anchor as (
		select observed_at as anchor_at
		from host_samples
		where monitoring_instance_id = $1 and observed_at <= $2
		order by observed_at desc, is_backfilled asc, received_at desc, id desc
		limit 1
	), bounds as (
		select anchor_at, anchor_at - interval '30 minutes' as boundary_at
		from anchor
	), window_rows as (
		select hs.observed_at, hs.received_at, hs.cpu_usage_pct, hs.cpu_rates_valid,
			hs.load_5, hs.mem_used_pct, hs.mem_available_bytes, hs.swap_used_pct,
			hs.cpu_iowait_pct, hs.cpu_steal_pct, hs.maintenance_context, hs.is_backfilled, hs.id
		from host_samples hs
		join bounds b on hs.monitoring_instance_id = $1
			and hs.observed_at >= b.boundary_at
			and hs.observed_at <= b.anchor_at
	), predecessor_at as (
		-- Limit the index seek, not the evidence rows sharing that time.
		select (
			select hs.observed_at
			from host_samples hs
			where hs.monitoring_instance_id = $1 and hs.observed_at < b.boundary_at
			order by hs.observed_at desc
			limit 1
		) as observed_at
		from bounds b
		where not exists (
			select 1 from host_samples boundary_sample
			where boundary_sample.monitoring_instance_id = $1
				and boundary_sample.observed_at = b.boundary_at
		)
	), predecessor_rows as (
		select hs.observed_at, hs.received_at, hs.cpu_usage_pct, hs.cpu_rates_valid,
			hs.load_5, hs.mem_used_pct, hs.mem_available_bytes, hs.swap_used_pct,
			hs.cpu_iowait_pct, hs.cpu_steal_pct, hs.maintenance_context, hs.is_backfilled, hs.id
		from host_samples hs
		join bounds b on hs.monitoring_instance_id = $1
		join predecessor_at p on p.observed_at = hs.observed_at
		where hs.observed_at < b.boundary_at
	), all_rows as (
		select * from window_rows
		union all
		select * from predecessor_rows
	)
	select
		observed_at, received_at, cpu_usage_pct, cpu_rates_valid, load_5, mem_used_pct,
		mem_available_bytes, swap_used_pct, cpu_iowait_pct, cpu_steal_pct,
		maintenance_context, is_backfilled
	from all_rows
	order by observed_at desc, is_backfilled asc, received_at desc, id desc`

func NewPostgresSnapshotReader(db *pgxpool.Pool) *PostgresSnapshotReader {
	return &PostgresSnapshotReader{db: db}
}

func (r *PostgresSnapshotReader) GetObjectRowVersion(ctx context.Context, objectType ObjectType, objectID string) (string, error) {
	if strings.TrimSpace(objectID) == "" {
		return "", errors.New("incident object id is required for row-version read")
	}
	var query string
	switch objectType {
	case ObjectTypeMonitoringInstance:
		query = monitoringInstanceRowVersionSQL
	case ObjectTypeTarget:
		query = targetRowVersionSQL
	default:
		return "", fmt.Errorf("incident object type %q does not support row-version reads", objectType)
	}

	var rowVersion string
	if err := r.db.QueryRow(ctx, query, objectID).Scan(&rowVersion); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("incident object row version not found: %w: %w", ErrIncidentProjectionObjectNotFound, err)
		}
		return "", fmt.Errorf("read incident object row version: %w", err)
	}
	if rowVersion == "" {
		return "", errors.New("incident object row version is empty")
	}
	return rowVersion, nil
}

func (r *PostgresSnapshotReader) ListActiveIncidents(ctx context.Context, objectType ObjectType, objectID string) ([]IncidentRecord, error) {
	rows, err := r.db.Query(ctx, `
		select incident_id, object_type, object_id, incident_class, severity, started_at, last_evaluated_at, status, source_summary
		from active_incidents
		where object_type = $1 and object_id = $2
		order by incident_class`, string(objectType), objectID)
	if err != nil {
		return nil, fmt.Errorf("query active incidents for %s %q: %w", objectType, objectID, err)
	}
	defer rows.Close()

	records := make([]IncidentRecord, 0)
	for rows.Next() {
		var record IncidentRecord
		var objectTypeValue, incidentClass, severity string
		if err := rows.Scan(&record.IncidentID, &objectTypeValue, &record.ObjectID, &incidentClass, &severity, &record.StartedAt, &record.LastEvaluatedAt, &record.Status, &record.SourceSummary); err != nil {
			return nil, fmt.Errorf("scan active incident: %w", err)
		}
		record.ObjectType = ObjectType(objectTypeValue)
		record.IncidentClass = IncidentClass(incidentClass)
		record.Severity = Severity(severity)
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active incidents: %w", err)
	}
	return records, nil
}

func (r *PostgresSnapshotReader) ListRecentLiveHeartbeatReceipts(ctx context.Context, monitoringInstanceID string, startedAt time.Time) ([]LiveHeartbeatReceipt, error) {
	rows, err := r.db.Query(ctx, incidentRecentLiveHeartbeatReceiptsSQL, monitoringInstanceID, startedAt, HeartbeatRecoveryCandidateLimit)
	if err != nil {
		return nil, fmt.Errorf("query recent live heartbeat receipts for %q: %w", monitoringInstanceID, err)
	}
	defer rows.Close()

	receipts := make([]LiveHeartbeatReceipt, 0, heartbeatRecoverySuccesses)
	for rows.Next() {
		var receipt LiveHeartbeatReceipt
		if err := rows.Scan(&receipt.SyncBatchID, &receipt.ReceivedAt); err != nil {
			return nil, fmt.Errorf("scan recent live heartbeat receipt for %q: %w", monitoringInstanceID, err)
		}
		receipts = append(receipts, receipt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recent live heartbeat receipts for %q: %w", monitoringInstanceID, err)
	}
	return receipts, nil
}

func (r *PostgresSnapshotReader) CountHostSamples(ctx context.Context, id string, from, through time.Time) (int64, error) {
	var count int64
	err := r.db.QueryRow(ctx, `select count(*) from host_samples
		where monitoring_instance_id = $1 and observed_at between $2 and $3`, id, from, through).Scan(&count)
	return count, err
}

func (r *PostgresSnapshotReader) ListResourceWindowHostSamples(ctx context.Context, monitoringInstanceID string, now time.Time) ([]runtimefacts.HostSample, error) {
	rows, err := r.db.Query(ctx, incidentResourceWindowHostSamplesSQL, monitoringInstanceID, now)
	if err != nil {
		return nil, fmt.Errorf("query resource window host samples for %q: %w", monitoringInstanceID, err)
	}
	defer rows.Close()
	out := make([]runtimefacts.HostSample, 0)
	for rows.Next() {
		var sample runtimefacts.HostSample
		var cpuRatesValid sql.NullBool
		if err := rows.Scan(
			&sample.ObservedAt, &sample.ReceivedAt, &sample.CPUUsagePct, &cpuRatesValid,
			&sample.Load5, &sample.MemUsedPct, &sample.MemAvailableBytes, &sample.SwapUsedPct,
			&sample.CPUIOWaitPct, &sample.CPUStealPct, &sample.MaintenanceContext, &sample.IsBackfilled,
		); err != nil {
			return nil, fmt.Errorf("scan resource window host sample: %w", err)
		}
		if cpuRatesValid.Valid {
			value := cpuRatesValid.Bool
			sample.CPURatesValid = &value
		}
		out = append(out, sample)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate resource window host samples: %w", err)
	}
	return out, nil
}

func (r *PostgresSnapshotReader) ListMonitoringInstanceHostDailyAggregates(ctx context.Context, monitoringInstanceID string, since, before time.Time) ([]MonitoringInstanceHostDailyAggregate, error) {
	rows, err := r.db.Query(ctx, `
		select
			bucket_date,
			sample_count,
			avg_load_5,
			avg_cpu_iowait_pct,
			avg_cpu_steal_pct,
			backfilled_sample_count,
			maintenance_sample_count,
			cpu_valid_sample_count,
			cpu_valid_backfilled_sample_count,
			cpu_valid_maintenance_sample_count
		from monitoring_instance_host_sample_daily_aggregates
		where monitoring_instance_id = $1
			and bucket_date >= $2::date
			and bucket_date < $3::date
		order by bucket_date desc`, monitoringInstanceID, since, before)
	if err != nil {
		return nil, fmt.Errorf("query monitoring instance host daily aggregates for %q: %w", monitoringInstanceID, err)
	}
	defer rows.Close()
	out := make([]MonitoringInstanceHostDailyAggregate, 0)
	for rows.Next() {
		var (
			aggregate                       MonitoringInstanceHostDailyAggregate
			avgCPUIOWaitPct, avgCPUStealPct sql.NullFloat64
			cpuValidSampleCount             sql.NullInt64
			cpuValidBackfilledSampleCount   sql.NullInt64
			cpuValidMaintenanceSampleCount  sql.NullInt64
		)
		if err := rows.Scan(
			&aggregate.BucketDate,
			&aggregate.SampleCount,
			&aggregate.AvgLoad5,
			&avgCPUIOWaitPct,
			&avgCPUStealPct,
			&aggregate.BackfilledSampleCount,
			&aggregate.MaintenanceSampleCount,
			&cpuValidSampleCount,
			&cpuValidBackfilledSampleCount,
			&cpuValidMaintenanceSampleCount,
		); err != nil {
			return nil, fmt.Errorf("scan monitoring instance host daily aggregate: %w", err)
		}
		if avgCPUIOWaitPct.Valid {
			value := avgCPUIOWaitPct.Float64
			aggregate.AvgCPUIOWaitPct = &value
		}
		if avgCPUStealPct.Valid {
			value := avgCPUStealPct.Float64
			aggregate.AvgCPUStealPct = &value
		}
		if cpuValidSampleCount.Valid {
			value := int(cpuValidSampleCount.Int64)
			aggregate.CPUValidSampleCount = &value
		}
		if cpuValidBackfilledSampleCount.Valid {
			value := int(cpuValidBackfilledSampleCount.Int64)
			aggregate.CPUValidBackfilledSampleCount = &value
		}
		if cpuValidMaintenanceSampleCount.Valid {
			value := int(cpuValidMaintenanceSampleCount.Int64)
			aggregate.CPUValidMaintenanceSampleCount = &value
		}
		out = append(out, aggregate)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate monitoring instance host daily aggregates: %w", err)
	}
	return out, nil
}

func (r *PostgresSnapshotReader) ListTargetProbeDailyAggregates(ctx context.Context, targetID string, since, before time.Time) ([]TargetProbeDailyAggregate, error) {
	rows, err := r.db.Query(ctx, `
		select
			target_id,
			probe_item_id,
			bucket_date,
			observation_count,
			success_count,
			avg_latency_ms,
			p95_latency_ms,
			backfilled_observation_count,
			maintenance_observation_count
		from target_probe_daily_aggregates
		where target_id = $1
			and bucket_date >= $2::date
			and bucket_date < $3::date
		order by bucket_date desc, probe_item_id`, targetID, since, before)
	if err != nil {
		return nil, fmt.Errorf("query target probe daily aggregates for %q: %w", targetID, err)
	}
	defer rows.Close()
	out := make([]TargetProbeDailyAggregate, 0)
	for rows.Next() {
		var aggregate TargetProbeDailyAggregate
		if err := rows.Scan(
			&aggregate.TargetID,
			&aggregate.ProbeItemID,
			&aggregate.BucketDate,
			&aggregate.ObservationCount,
			&aggregate.SuccessCount,
			&aggregate.AvgLatencyMS,
			&aggregate.P95LatencyMS,
			&aggregate.BackfilledObservationCount,
			&aggregate.MaintenanceObservationCount,
		); err != nil {
			return nil, fmt.Errorf("scan target probe daily aggregate: %w", err)
		}
		out = append(out, aggregate)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate target probe daily aggregates: %w", err)
	}
	return out, nil
}

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/agentplan"
	"houfeng/internal/center/monitoringinstances"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/targets"
	"houfeng/internal/contracts/agentapi"
)

const selectAgentPlanMonitoringInstanceLabelsSQL = `
	select labels,
		lifecycle_status,
		monitoring_status,
		coalesce(nullif(cs.host_sample_frequency_tier, ''), '5s') as host_sample_frequency_tier,
		coalesce(
			cs.override_rules,
			'{"monitoring_instance_labels":[],"target_types":[],"target_labels":[]}'::jsonb
		) as override_rules,
		cs.settings_id is not null as settings_row_present,
		n.archived_at is not null as archived,
		coalesce(
			cs.ip_quality_settings,
			'{"enabled":true,"frequency_seconds":86400,"timeout_seconds":15,"services":["netflix","chatgpt","youtube-premium","amazon-prime-video","disney-plus","tiktok","reddit"]}'::jsonb
		) as ip_quality_settings,
		coalesce(cs.probe_frequency_defaults, '{}'::jsonb) as probe_frequency_defaults,
		coalesce(cs.incident_defaults, '{}'::jsonb) as incident_defaults
	from monitoring_instances n
	left join center_settings cs on cs.settings_id = $2
	where n.monitoring_instance_id = $1`

const selectAgentPlanAssignmentsSQL = `
	select
		t.target_id,
		t.host,
		t.base_port,
		t.run_status,
		p.probe_item_id,
		p.probe_kind,
		p.frequency_tier,
		p.timeout_seconds,
		p.config,
		t.target_type,
		t.labels
	from targets t
	join probe_items p on p.target_id = t.target_id
	where p.enabled = true
		and t.lifecycle_status = 'active'
		and t.run_status = any($1)
		and t.execution_monitoring_instance_labels && $2
		and not exists (select 1 from public.source_retirement_barriers b
			where b.project_id='default' and b.source_kind='target' and b.source_id=t.target_id)
		and not exists (select 1 from public.source_retirement_coverage_unknown u
			where u.project_id='default' and u.source_kind='target' and u.source_id=t.target_id)
	order by t.target_id, p.probe_item_id`

type agentPlanQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type PostgresAgentPlanRepository struct {
	beginTx func(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type agentPlanSettingsSnapshot struct {
	HostSampleFrequencyTier string
	ProbeFrequencyDefaults  centersettings.ProbeFrequencyDefaults
	IncidentDefaults        centersettings.IncidentDefaults
	OverrideRules           centersettings.OverrideRules
	IPQuality               centersettings.IPQualitySettings
}

func NewPostgresAgentPlanRepository(db *pgxpool.Pool) *PostgresAgentPlanRepository {
	return &PostgresAgentPlanRepository{beginTx: db.BeginTx}
}

var _ agentplan.Repository = (*PostgresAgentPlanRepository)(nil)

func (r *PostgresAgentPlanRepository) BuildSyncPlan(ctx context.Context, monitoringInstanceID string) (agentplan.SyncPlan, error) {
	if r.beginTx == nil {
		return agentplan.SyncPlan{}, errors.New("agent plan repository requires transaction support")
	}
	tx, err := r.beginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return agentplan.SyncPlan{}, fmt.Errorf("begin sync plan transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockAssetGraphForSync(ctx, tx); err != nil {
		return agentplan.SyncPlan{}, err
	}
	if err := assertMonitoringSourceWritable(ctx, tx, monitoringInstanceID); err != nil {
		return agentplan.SyncPlan{}, err
	}
	plan, err := buildSyncPlan(ctx, tx, monitoringInstanceID)
	if err != nil {
		return agentplan.SyncPlan{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return agentplan.SyncPlan{}, fmt.Errorf("commit sync plan transaction: %w", err)
	}
	return plan, nil
}

// Both callers validate the instance and its parent under the same transaction's
// shared graph lock. Sync checks the entire batch before accepting any evidence.
func buildSyncPlan(ctx context.Context, queryer agentPlanQueryer, monitoringInstanceID string) (agentplan.SyncPlan, error) {
	var (
		labels                     []string
		lifecycleStatus            string
		monitoringStatus           string
		hostSampleTier             string
		overrideRulesJSON          []byte
		settingsRowPresent         bool
		archived                   bool
		ipQualityJSON              []byte
		probeFrequencyDefaultsJSON []byte
		incidentDefaultsJSON       []byte
	)
	if err := queryer.QueryRow(ctx, selectAgentPlanMonitoringInstanceLabelsSQL, monitoringInstanceID, centersettings.SingletonID).Scan(
		&labels,
		&lifecycleStatus,
		&monitoringStatus,
		&hostSampleTier,
		&overrideRulesJSON,
		&settingsRowPresent,
		&archived,
		&ipQualityJSON,
		&probeFrequencyDefaultsJSON,
		&incidentDefaultsJSON,
	); errors.Is(err, pgx.ErrNoRows) {
		return agentplan.SyncPlan{}, monitoringinstances.ErrMonitoringInstanceNotFound
	} else if err != nil {
		return agentplan.SyncPlan{}, fmt.Errorf("query labels for monitoring instance %q: %w", monitoringInstanceID, err)
	}

	settings, err := resolveAgentPlanSettings(
		settingsRowPresent,
		labels,
		hostSampleTier,
		overrideRulesJSON,
		ipQualityJSON,
		probeFrequencyDefaultsJSON,
		incidentDefaultsJSON,
	)

	if err != nil {
		return agentplan.SyncPlan{}, fmt.Errorf("resolve sync-plan settings for monitoring instance %q: %w", monitoringInstanceID, err)
	}

	plan := agentplan.SyncPlan{
		HostSampleFrequencyTier:      centersettings.ResolveHostSampleFrequencyTier(settings.HostSampleFrequencyTier, labels, settings.OverrideRules),
		HostSampleMaintenanceContext: monitoringStatus == monitoringinstances.MonitoringMaintenance,
		ProbeAssignments:             make([]agentplan.ProbeAssignment, 0),
		IPQualityPlan:                ipQualityPlanFromSettings(settings.IPQuality),
	}
	if archived || lifecycleStatus == monitoringinstances.LifecycleRetired || monitoringStatus == monitoringinstances.MonitoringPaused {
		plan.HostSampleFrequencyTier = ""
		plan.HostSampleMaintenanceContext = false
		plan.IPQualityPlan = nil
		return plan, nil
	}
	if len(labels) == 0 {
		return plan, nil
	}

	rows, err := queryer.Query(ctx, selectAgentPlanAssignmentsSQL, []string{targets.RunStatusEnabled, targets.RunStatusMaintenance}, labels)
	if err != nil {
		return agentplan.SyncPlan{}, fmt.Errorf("query sync-plan assignments for monitoring instance %q: %w", monitoringInstanceID, err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			assignment   agentplan.ProbeAssignment
			runStatus    string
			config       []byte
			targetType   string
			targetLabels []string
		)
		if err := rows.Scan(
			&assignment.TargetID,
			&assignment.TargetHost,
			&assignment.TargetBasePort,
			&runStatus,
			&assignment.ProbeItemID,
			&assignment.ProbeKind,
			&assignment.FrequencyTier,
			&assignment.TimeoutSeconds,
			&config,
			&targetType,
			&targetLabels,
		); err != nil {
			return agentplan.SyncPlan{}, fmt.Errorf("scan sync-plan assignment for monitoring instance %q: %w", monitoringInstanceID, err)
		}
		assignment.MaintenanceContext = monitoringStatus == monitoringinstances.MonitoringMaintenance || runStatus == targets.RunStatusMaintenance
		assignment.Config = json.RawMessage(append([]byte(nil), config...))
		assignment.FrequencyTier = resolveProbeAssignmentFrequencyTier(
			assignment.FrequencyTier,
			assignment.ProbeKind,
			targetType,
			targetLabels,
			settings.OverrideRules,
		)
		plan.ProbeAssignments = append(plan.ProbeAssignments, assignment)
	}
	if err := rows.Err(); err != nil {
		return agentplan.SyncPlan{}, fmt.Errorf("iterate sync-plan assignments for monitoring instance %q: %w", monitoringInstanceID, err)
	}

	return plan, nil
}

func resolveAgentPlanSettings(
	settingsRowPresent bool,
	monitoringInstanceLabels []string,
	hostSampleTier string,
	overrideRulesJSON []byte,
	ipQualityJSON []byte,
	probeFrequencyDefaultsJSON []byte,
	incidentDefaultsJSON []byte,
) (agentPlanSettingsSnapshot, error) {
	defaults := centersettings.Default()
	settings := agentPlanSettingsSnapshot{
		HostSampleFrequencyTier: defaults.HostSampleFrequencyTier,
		ProbeFrequencyDefaults:  defaults.ProbeFrequencyDefaults,
		IncidentDefaults:        defaults.IncidentDefaults,
		OverrideRules:           defaults.OverrideRules,
		IPQuality:               defaults.IPQuality,
	}
	if !settingsRowPresent {
		settings.HostSampleFrequencyTier = legacyHostSampleFrequencyTier(monitoringInstanceLabels)
		return settings, nil
	}
	if hostSampleTier != "" {
		settings.HostSampleFrequencyTier = hostSampleTier
	}
	if len(probeFrequencyDefaultsJSON) > 0 {
		var probeDefaults centersettings.ProbeFrequencyDefaults
		if err := decodeSettingsJSON(probeFrequencyDefaultsJSON, &probeDefaults); err != nil {
			return agentPlanSettingsSnapshot{}, fmt.Errorf("decode probe frequency defaults: %w", err)
		}
		settings.ProbeFrequencyDefaults = probeDefaults
	}
	if len(incidentDefaultsJSON) > 0 {
		var incidentDefaults centersettings.IncidentDefaults
		if err := decodeSettingsJSON(incidentDefaultsJSON, &incidentDefaults); err != nil {
			return agentPlanSettingsSnapshot{}, fmt.Errorf("decode incident defaults: %w", err)
		}
		settings.IncidentDefaults = incidentDefaults
	}
	if len(overrideRulesJSON) > 0 {
		var overrideRules centersettings.OverrideRules
		if err := decodeSettingsJSON(overrideRulesJSON, &overrideRules); err != nil {
			return agentPlanSettingsSnapshot{}, fmt.Errorf("decode override rules: %w", err)
		}
		settings.OverrideRules = overrideRules
	}
	if len(ipQualityJSON) > 0 {
		if err := decodeSettingsJSON(ipQualityJSON, &settings.IPQuality); err != nil {
			return agentPlanSettingsSnapshot{}, fmt.Errorf("decode ip quality settings: %w", err)
		}
	}
	validated, err := centersettings.Validate(centersettings.CenterSettings{
		HostSampleFrequencyTier: settings.HostSampleFrequencyTier,
		ProbeFrequencyDefaults:  settings.ProbeFrequencyDefaults,
		IncidentDefaults:        settings.IncidentDefaults,
		OverrideRules:           settings.OverrideRules,
		RetentionPolicy:         defaults.RetentionPolicy,
		SubscriptionCost:        defaults.SubscriptionCost,
		IPQuality:               settings.IPQuality,
	})
	if err != nil {
		return agentPlanSettingsSnapshot{}, err
	}
	settings.HostSampleFrequencyTier = validated.HostSampleFrequencyTier
	settings.ProbeFrequencyDefaults = validated.ProbeFrequencyDefaults
	settings.IncidentDefaults = validated.IncidentDefaults
	settings.OverrideRules = validated.OverrideRules
	settings.IPQuality = validated.IPQuality
	return settings, nil
}

func ipQualityPlanFromSettings(settings centersettings.IPQualitySettings) *agentplan.IPQualityPlan {
	mailEnabled := settings.MailEnabled
	return &agentplan.IPQualityPlan{
		Enabled:          settings.Enabled,
		FrequencySeconds: settings.FrequencySeconds,
		TimeoutSeconds:   settings.TimeoutSeconds,
		Services:         append([]string(nil), settings.Services...),
		ProductRevision:  agentapi.IPQualityProductRevision,
		MailEnabled:      &mailEnabled,
	}
}

func resolveProbeAssignmentFrequencyTier(base, probeKind, targetType string, targetLabels []string, overrideRules centersettings.OverrideRules) string {
	tier := base

	for _, rule := range overrideRules.TargetTypes {
		if rule.TargetType != targetType {
			continue
		}
		if overrideTier, ok := probeFrequencyTierOverride(probeKind, rule.Overrides.ProbeFrequencyDefaults); ok {
			tier = overrideTier
		}
		break
	}

	labelMatches := labelSet(targetLabels)
	for _, rule := range overrideRules.TargetLabels {
		if _, ok := labelMatches[rule.Label]; !ok {
			continue
		}
		if overrideTier, ok := probeFrequencyTierOverride(probeKind, rule.Overrides.ProbeFrequencyDefaults); ok {
			return overrideTier
		}
	}

	return tier
}

func probeFrequencyTierOverride(probeKind string, override *centersettings.ProbeFrequencyOverride) (string, bool) {
	if override == nil {
		return "", false
	}

	switch probeKind {
	case agentapi.ProbeKindTCP:
		if override.TCP != nil {
			return *override.TCP, true
		}
	case agentapi.ProbeKindHTTP:
		if override.HTTP != nil {
			return *override.HTTP, true
		}
	case agentapi.ProbeKindTLS:
		if override.TLS != nil {
			return *override.TLS, true
		}
	}

	return "", false
}

func labelSet(labels []string) map[string]struct{} {
	set := make(map[string]struct{}, len(labels))
	for _, label := range labels {
		set[label] = struct{}{}
	}
	return set
}

func legacyHostSampleFrequencyTier([]string) string {
	return agentapi.FrequencyTier5s
}

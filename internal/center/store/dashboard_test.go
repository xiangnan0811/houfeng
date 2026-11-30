package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/incidents"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/targets"
)

func TestPostgresDashboardRepositoryReturnsOverviewAndRecentEvents(t *testing.T) {
	now := time.Date(2026, time.April, 25, 12, 0, 0, 0, time.UTC)
	lastHeartbeat := now.Add(-5 * time.Minute)
	lastSuccess := now.Add(-10 * time.Minute)
	lastFailure := now.Add(-2 * time.Minute)
	repo := newFakeDashboardRepository(fakeDashboardQueryer{
		queryRow: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "select override_rules") {
				return fakeRow{scan: func(dest ...any) error {
					*(dest[0].(*[]byte)) = []byte(`{"monitoring_instance_labels":[],"target_types":[],"target_labels":[]}`)
					*(dest[1].(*[]byte)) = []byte(`{"heartbeat_interval_seconds":5,"stale_threshold_intervals":12,"sweep_interval_seconds":5,"notify_on_started":true,"notify_on_escalated":true,"notify_on_recovered":true}`)
					return nil
				}}
			}
			if strings.Contains(sql, "from center_settings") {
				return fakeRow{scan: func(dest ...any) error {
					*(dest[0].(*string)) = "stored-token"
					*(dest[1].(*string)) = "stored-chat"
					*(dest[2].(*bool)) = true
					*(dest[3].(*bool)) = false
					*(dest[4].(*string)) = ""
					return nil
				}}
			}
			if strings.Contains(sql, "active_vps") {
				return fakeRow{scan: func(dest ...any) error {
					*(dest[0].(*int)) = 3
					*(dest[1].(*int)) = 2
					*(dest[2].(*int)) = 4
					*(dest[3].(*int)) = 1
					*(dest[4].(*int)) = 2
					*(dest[5].(*int)) = 3
					*(dest[6].(*int)) = 4
					*(dest[7].(*int)) = 5
					*(dest[8].(*int)) = 1
					return nil
				}}
			}
			return fakeRow{scan: func(dest ...any) error {
				*(dest[0].(*int)) = 5
				*(dest[1].(*int)) = 4
				*(dest[2].(*int)) = 2
				*(dest[3].(*int)) = 1
				*(dest[4].(*int)) = 2
				*(dest[5].(*int)) = 1
				*(dest[6].(*int)) = 0
				*(dest[7].(*int)) = 1
				*(dest[8].(*int)) = 1
				*(dest[9].(*int)) = 2
				*(dest[10].(*int)) = 1
				*(dest[11].(*int)) = 1
				*(dest[12].(*int)) = 1
				*(dest[13].(*int)) = 1
				*(dest[14].(*int)) = 3
				*(dest[15].(*int)) = 2
				return nil
			}}
		},
		query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			switch {
			case strings.Contains(sql, "last_live_observed_at"):
				targetID := "tg_001"
				targetType := "service"
				targetGroup := "production"
				probeID := "pb_001"
				probeKind := "http"
				frequencyTier := "1m"
				timeoutSeconds := 5
				targetReset := now.Add(-time.Hour)
				probeReset := now.Add(-time.Hour)
				lastLive := lastFailure
				return &fakeDashboardRows{rows: []fakeDashboardScan{{scan: func(dest ...any) error {
					*(dest[0].(*string)) = targetID
					*(dest[1].(*string)) = "active"
					*(dest[2].(*string)) = "启用"
					*(dest[3].(*string)) = targetType
					*(dest[4].(*[]string)) = []string{"edge"}
					*(dest[5].(*string)) = targetGroup
					*(dest[6].(*bool)) = true
					*(dest[7].(*time.Time)) = targetReset
					*(dest[8].(**string)) = &probeID
					*(dest[9].(**string)) = &probeKind
					*(dest[10].(**string)) = &frequencyTier
					*(dest[11].(**int)) = &timeoutSeconds
					*(dest[12].(**time.Time)) = &probeReset
					*(dest[13].(**time.Time)) = &lastLive
					return nil
				}}}}, nil
			case strings.Contains(sql, "monitoring_instance_groups"):
				return &fakeDashboardRows{rows: []fakeDashboardScan{{scan: func(dest ...any) error {
					*(dest[0].(*string)) = "production"
					*(dest[1].(*int)) = 3
					*(dest[2].(*int)) = 2
					*(dest[3].(*int)) = 1
					*(dest[4].(*int)) = 1
					*(dest[5].(*int)) = 1
					*(dest[6].(*int)) = 0
					*(dest[7].(*int)) = 1
					*(dest[8].(*int)) = 0
					*(dest[9].(*int)) = 0
					return nil
				}}}}, nil
			case strings.Contains(sql, "hour_buckets"):
				// 24-bucket trend query for the dashboard sparkline.
				// Each bucket returns (started, recovered) ints.
				rows := make([]fakeDashboardScan, 0, 24)
				for i := 0; i < 24; i++ {
					started, recovered := i%5, i%3
					rows = append(rows, fakeDashboardScan{scan: func(s, r int) func(dest ...any) error {
						return func(dest ...any) error {
							*(dest[0].(*int)) = s
							*(dest[1].(*int)) = r
							return nil
						}
					}(started, recovered)})
				}
				return &fakeDashboardRows{rows: rows}, nil
			case strings.Contains(sql, "from subscriptions") && strings.Contains(sql, "group by currency"):
				return &fakeDashboardRows{rows: []fakeDashboardScan{{scan: func(dest ...any) error {
					*(dest[0].(*string)) = "USD"
					*(dest[1].(*float64)) = 42.5
					*(dest[2].(*float64)) = 510
					return nil
				}}}}, nil
			case strings.Contains(sql, "from state_change_events"):
				return &fakeDashboardRows{rows: []fakeDashboardScan{{scan: func(dest ...any) error {
					*(dest[0].(*string)) = "evt_001"
					*(dest[1].(*incidents.ObjectType)) = incidents.ObjectTypeMonitoringInstance
					*(dest[2].(*string)) = "mi_001"
					*(dest[3].(*incidents.EventType)) = incidents.EventIncidentStarted
					*(dest[4].(*string)) = string(incidents.SeverityAlert)
					*(dest[5].(*string)) = "磁盘使用率 92.0%"
					*(dest[6].(*[]byte)) = []byte(`{"incident_id":"inc_001","incident_class":"monitoring_instance_disk_pressure","attempts":3,"maintenance":false}`)
					*(dest[7].(*time.Time)) = now
					return nil
				}}}}, nil
			case strings.Contains(sql, "from monitoring_instances"):
				return &fakeDashboardRows{rows: []fakeDashboardScan{{scan: func(dest ...any) error {
					*(dest[0].(*string)) = "mi_001"
					*(dest[1].(*string)) = "Tokyo Edge"
					*(dest[2].(*string)) = "production"
					*(dest[3].(*string)) = "ap-northeast-1"
					*(dest[4].(*string)) = "Tokyo"
					*(dest[5].(*string)) = "aws"
					*(dest[6].(*string)) = "在用"
					*(dest[7].(*string)) = "启用"
					*(dest[8].(*string)) = string(incidents.SeverityAlert)
					*(dest[9].(**time.Time)) = &lastHeartbeat
					*(dest[10].(*int)) = 2
					*(dest[11].(*string)) = "磁盘使用率 92.0%"
					return nil
				}}}}, nil
			case strings.Contains(sql, "from targets"):
				return &fakeDashboardRows{rows: []fakeDashboardScan{{scan: func(dest ...any) error {
					basePort := 443
					*(dest[0].(*string)) = "tg_001"
					*(dest[1].(*string)) = "Blog"
					*(dest[2].(*string)) = "service"
					*(dest[3].(*string)) = "blog.example.com"
					*(dest[4].(**int)) = &basePort
					*(dest[5].(*string)) = "启用"
					*(dest[6].(*string)) = "production"
					*(dest[7].(*string)) = string(incidents.SeverityCritical)
					*(dest[8].(**time.Time)) = &lastSuccess
					*(dest[9].(**time.Time)) = &lastFailure
					*(dest[10].(*int)) = 1
					*(dest[11].(*string)) = "HTTPS 探测连续失败"
					return nil
				}}}}, nil
			default:
				return &fakeDashboardRows{}, nil
			}
		},
	})

	overview, err := repo.GetDashboardOverview(context.Background(), 10)
	if err != nil {
		t.Fatalf("GetDashboardOverview() error = %v", err)
	}
	if overview.TotalMonitoringInstanceCount != 5 || overview.TotalTargetCount != 4 {
		t.Fatalf("total counts = (%d,%d), want (5,4)", overview.TotalMonitoringInstanceCount, overview.TotalTargetCount)
	}
	if overview.AbnormalMonitoringInstanceCount != 2 || overview.UnobservedTargetCount != 2 || overview.SevereMonitoringInstanceCount != 1 || overview.RecentRecoveryCount != 2 {
		t.Fatalf("overview = %#v, want abnormal=2, unobserved targets=2, severe=1 and populated recovery count", overview)
	}
	if overview.StaleTargetCount != 1 {
		t.Fatalf("stale target count = %d, want one target with stale probe evidence", overview.StaleTargetCount)
	}
	if overview.SevereMonitoringInstanceCount > overview.AbnormalMonitoringInstanceCount {
		t.Fatalf("monitoring instance counts = abnormal %d / severe %d, severe must remain a subset of abnormal", overview.AbnormalMonitoringInstanceCount, overview.SevereMonitoringInstanceCount)
	}
	if overview.SnapshotGeneratedAt.IsZero() {
		t.Fatal("SnapshotGeneratedAt is zero, want dashboard generation time")
	}
	if overview.PendingOnboardingMonitoringInstanceCount != 2 || overview.PausedMonitoringInstanceCount != 1 || overview.RetiredMonitoringInstanceCount != 1 {
		t.Fatalf("monitoringInstance completeness counts = (%d,%d,%d), want (2,1,1)", overview.PendingOnboardingMonitoringInstanceCount, overview.PausedMonitoringInstanceCount, overview.RetiredMonitoringInstanceCount)
	}
	if overview.PausedTargetCount != 1 || overview.ArchivedTargetCount != 1 {
		t.Fatalf("target completeness counts = (%d,%d), want (1,1)", overview.PausedTargetCount, overview.ArchivedTargetCount)
	}
	if len(overview.GroupSummaries) != 1 || overview.GroupSummaries[0].Group != "production" {
		t.Fatalf("GroupSummaries = %#v, want production group summary", overview.GroupSummaries)
	}
	if overview.GroupSummaries[0].MonitoringInstanceCount != 3 || overview.GroupSummaries[0].TargetCount != 2 || overview.GroupSummaries[0].UnobservedTargetCount != 1 {
		t.Fatalf("GroupSummaries[0] = %#v, want full monitoringInstance/target/unobserved counts", overview.GroupSummaries[0])
	}
	if overview.GroupSummaries[0].StaleTargetCount != 1 {
		t.Fatalf("GroupSummaries[0].StaleTargetCount = %d, want one stale production target", overview.GroupSummaries[0].StaleTargetCount)
	}
	if !overview.NotificationStatus.TelegramConfigured {
		t.Fatalf("NotificationStatus = %#v, want configured Telegram", overview.NotificationStatus)
	}
	if overview.NotificationStatus.FeishuConfigured {
		t.Fatalf("NotificationStatus = %#v, want feishu unconfigured", overview.NotificationStatus)
	}
	if overview.AssetSummary.RenewalDue30dSubscriptionCount != 3 || overview.AssetSummary.RenewalDue30dVPSCount != 2 {
		t.Fatalf("AssetSummary renewal = %#v, want 3 subscriptions / 2 VPS", overview.AssetSummary)
	}
	if overview.AssetSummary.UnreviewedVPSCount != 4 || overview.AssetSummary.UnlinkedVPSCount != 5 || overview.AssetSummary.AbnormalLinkedVPSCount != 1 {
		t.Fatalf("AssetSummary counts = %#v, want decision/link counts", overview.AssetSummary)
	}
	if overview.AssetSummary.ArchivedVPSCount != 2 || overview.AssetSummary.AutoRenewCheckVPSCount != 3 || overview.AssetSummary.PendingFollowupCount != 4 {
		t.Fatalf("AssetSummary cancellation counts = %#v, want cancelled/attention/runtime counts", overview.AssetSummary)
	}
	if len(overview.AssetSummary.CostByCurrency) != 1 || overview.AssetSummary.CostByCurrency[0].Currency != "USD" {
		t.Fatalf("AssetSummary costs = %#v, want USD cost row", overview.AssetSummary.CostByCurrency)
	}
	if overview.AssetSummary.CostByCurrency[0].MonthlyTotal != 42.5 || overview.AssetSummary.CostByCurrency[0].YearlyTotal != 510 {
		t.Fatalf("AssetSummary costs = %#v, want monthly/yearly totals", overview.AssetSummary.CostByCurrency)
	}
	if len(overview.RecentEvents) != 1 || overview.RecentEvents[0].IncidentID != "inc_001" {
		t.Fatalf("RecentEvents = %#v, want decoded event payload", overview.RecentEvents)
	}
	if len(overview.AbnormalMonitoringInstances) != 1 || overview.AbnormalMonitoringInstances[0].MonitoringInstanceID != "mi_001" {
		t.Fatalf("AbnormalMonitoringInstances = %#v, want monitoringInstance summary", overview.AbnormalMonitoringInstances)
	}
	if overview.AbnormalMonitoringInstances[0].CurrentPrimaryIssueSummary != "磁盘使用率 92.0%" || overview.AbnormalMonitoringInstances[0].LastHeartbeatAt == nil {
		t.Fatalf("AbnormalMonitoringInstances[0] = %#v, want issue summary and heartbeat", overview.AbnormalMonitoringInstances[0])
	}
	if len(overview.AbnormalTargets) != 1 || overview.AbnormalTargets[0].TargetID != "tg_001" {
		t.Fatalf("AbnormalTargets = %#v, want target summary", overview.AbnormalTargets)
	}
	if overview.AbnormalTargets[0].BasePort == nil || *overview.AbnormalTargets[0].BasePort != 443 || overview.AbnormalTargets[0].LastFailureAt == nil {
		t.Fatalf("AbnormalTargets[0] = %#v, want base port and failure timestamp", overview.AbnormalTargets[0])
	}
	if overview.AbnormalTargets[0].ObservationFreshness.State != "stale" ||
		overview.AbnormalTargets[0].ObservationFreshness.StaleProbeCount != 1 {
		t.Fatalf("AbnormalTargets[0].ObservationFreshness = %#v, want attached stale projection", overview.AbnormalTargets[0].ObservationFreshness)
	}
	if len(overview.NewIncidentTrend24h) != 24 || len(overview.RecoveryTrend24h) != 24 {
		t.Fatalf("trend lens = (%d,%d), want (24,24)", len(overview.NewIncidentTrend24h), len(overview.RecoveryTrend24h))
	}
	// Spot-check the synthetic per-bucket pattern from the fake (i%5, i%3).
	if overview.NewIncidentTrend24h[5] != 0 || overview.RecoveryTrend24h[5] != 2 {
		t.Fatalf("trend[5] = (%d,%d), want (0,2)", overview.NewIncidentTrend24h[5], overview.RecoveryTrend24h[5])
	}
}

func TestPostgresDashboardRepositoryPropagatesFreshnessLoadErrors(t *testing.T) {
	repo := newFakeDashboardRepository(fakeDashboardQueryer{
		queryRow: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "select override_rules") {
				return fakeRow{scan: func(dest ...any) error {
					return errors.New("invalid override rules")
				}}
			}
			t.Fatalf("unexpected QueryRow SQL: %s", sql)
			return fakeRow{scan: func(dest ...any) error { return nil }}
		},
		query: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			t.Fatal("Query() should not be called after freshness load failure")
			return nil, nil
		},
	})

	_, err := repo.GetDashboardOverview(context.Background(), 10)
	if err == nil || !strings.Contains(err.Error(), "load dashboard target observation freshness") {
		t.Fatalf("GetDashboardOverview() error = %v, want freshness load context", err)
	}
}

func TestApplyStaleDashboardGroupCountsMatchesPostgresBtrim(t *testing.T) {
	t.Parallel()
	groups := []incidents.DashboardGroupSummary{
		{Group: "\tproduction\t"},
		{Group: "\u00a0production\u00a0"},
		{Group: "production"},
		{Group: "未分组"},
	}
	projections := map[string]targetFreshnessProjection{
		"tab": {
			Group: "\tproduction\t",
			Freshness: targets.TargetObservationFreshness{
				State:           "stale",
				StaleProbeCount: 1,
			},
		},
		"nbsp": {
			Group: "\u00a0production\u00a0",
			Freshness: targets.TargetObservationFreshness{
				State:           "partial",
				StaleProbeCount: 1,
			},
		},
		"spaces": {
			Group: "  production  ",
			Freshness: targets.TargetObservationFreshness{
				State:           "stale",
				StaleProbeCount: 1,
			},
		},
		"blank": {
			Group: " \t ",
			Freshness: targets.TargetObservationFreshness{
				State:           "stale",
				StaleProbeCount: 1,
			},
		},
	}

	applyStaleDashboardGroupCounts(groups, projections)
	if groups[0].StaleTargetCount != 1 {
		t.Fatalf("tab-padded group stale count = %d, want 1", groups[0].StaleTargetCount)
	}
	if groups[1].StaleTargetCount != 1 {
		t.Fatalf("NBSP-padded group stale count = %d, want 1", groups[1].StaleTargetCount)
	}
	if groups[2].StaleTargetCount != 1 {
		t.Fatalf("ASCII-space-normalized group stale count = %d, want 1", groups[2].StaleTargetCount)
	}
	if groups[3].StaleTargetCount != 0 {
		t.Fatalf("tab-containing blank group stale count = %d, want 0 because PostgreSQL btrim preserves tabs", groups[3].StaleTargetCount)
	}
}

func TestLoadDashboardTrends24hDefaultsToCurrentAssetVisibility(t *testing.T) {
	capturedSQL := ""
	_, _, err := loadDashboardTrends24h(context.Background(), fakeDashboardQueryer{
		queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
			t.Fatal("QueryRow() should not be called")
			return fakeRow{scan: func(dest ...any) error { return nil }}
		},
		query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			capturedSQL = sql
			return &fakeDashboardRows{}, nil
		},
	})
	if err != nil {
		t.Fatalf("loadDashboardTrends24h() error = %v", err)
	}
	for _, want := range []string{
		"visible_events as",
		"from state_change_events e",
		"from visible_events e",
		"e.object_type = 'monitoring_instance'",
		"from monitoring_instances mi",
		"from vps_assets v",
		"e.object_type = 'target'",
		"from targets t",
		"from asset_service_associations",
		"from asset_domain_associations",
		"v.lifecycle_status = 'active'",
		"date_trunc('hour', case when jsonb_typeof(e.payload -> 'event_at') = 'string' then (e.payload ->> 'event_at')::timestamptz else e.created_at end)",
	} {
		if !strings.Contains(capturedSQL, want) {
			t.Fatalf("capturedSQL = %q, want %q", capturedSQL, want)
		}
	}
}

func TestLoadDashboardAssetSummaryBuildsDecisionQueries(t *testing.T) {
	capturedQueryRows := []string{}
	capturedQueries := []string{}
	summary, err := loadDashboardAssetSummary(context.Background(), fakeDashboardQueryer{
		queryRow: func(_ context.Context, sql string, _ ...any) pgx.Row {
			capturedQueryRows = append(capturedQueryRows, sql)
			return fakeRow{scan: func(dest ...any) error {
				*(dest[0].(*int)) = 6
				*(dest[1].(*int)) = 4
				*(dest[2].(*int)) = 5
				*(dest[3].(*int)) = 2
				*(dest[4].(*int)) = 1
				*(dest[5].(*int)) = 3
				*(dest[6].(*int)) = 2
				*(dest[7].(*int)) = 8
				*(dest[8].(*int)) = 9
				return nil
			}}
		},
		query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			capturedQueries = append(capturedQueries, sql)
			return &fakeDashboardRows{rows: []fakeDashboardScan{
				{scan: func(dest ...any) error {
					*(dest[0].(*string)) = "EUR"
					*(dest[1].(*float64)) = 18.25
					*(dest[2].(*float64)) = 219
					return nil
				}},
				{scan: func(dest ...any) error {
					*(dest[0].(*string)) = "USD"
					*(dest[1].(*float64)) = 42.5
					*(dest[2].(*float64)) = 510
					return nil
				}},
			}}, nil
		},
	})
	if err != nil {
		t.Fatalf("loadDashboardAssetSummary() error = %v", err)
	}
	if summary.RenewalDue30dSubscriptionCount != 6 || summary.RenewalDue30dVPSCount != 4 {
		t.Fatalf("summary renewal = %#v, want 6 subscriptions / 4 VPS", summary)
	}
	if summary.NoRenewalVPSCount != 2 || summary.ArchivedVPSCount != 1 || summary.AutoRenewCheckVPSCount != 3 || summary.PendingFollowupCount != 2 || summary.AbnormalLinkedVPSCount != 9 {
		t.Fatalf("summary decisions = %#v, want cancel/migrate/abnormal counts", summary)
	}
	if len(summary.CostByCurrency) != 2 || summary.CostByCurrency[0].Currency != "EUR" || summary.CostByCurrency[1].Currency != "USD" {
		t.Fatalf("summary costs = %#v, want EUR and USD", summary.CostByCurrency)
	}

	countSQL := firstSQLContaining(capturedQueryRows, "active_vps")
	if countSQL == "" {
		t.Fatalf("capturedQueryRows = %#v, want asset summary count SQL", capturedQueryRows)
	}
	for _, want := range []string{
		"from vps_assets",
		"lifecycle_status = 'active'",
		"auto_renew_check",
		"vps_followups",
		"from monitoring_instances n",
		"lifecycle_status <> '已退役'",
		"from subscriptions",
		"status = 'active'",
		"current_date + 30",
		"renewal_decision = 'unreviewed'",
		"renewal_decision = 'cancel'",
		"status = 'pending'",
		"projected_health_status <> '正常'",
	} {
		if !strings.Contains(countSQL, want) {
			t.Fatalf("countSQL = %q, want %q", countSQL, want)
		}
	}

	costSQL := firstSQLContaining(capturedQueries, "group by currency")
	if costSQL == "" {
		t.Fatalf("capturedQueries = %#v, want asset cost SQL", capturedQueries)
	}
	for _, want := range []string{
		"sum(monthly_price)",
		"join vps_assets v on v.vps_id = subscriptions.vps_id",
		"where subscriptions.status = 'active'",
		"v.lifecycle_status = 'active'",
		"group by currency",
		"order by currency asc",
	} {
		if !strings.Contains(costSQL, want) {
			t.Fatalf("costSQL = %q, want %q", costSQL, want)
		}
	}
}

func TestLoadDashboardNotificationStatus(t *testing.T) {
	t.Run("missing settings row returns false status", func(t *testing.T) {
		status, err := loadDashboardNotificationStatus(context.Background(), fakeDashboardQueryer{
			queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
				return fakeRow{scan: func(dest ...any) error { return pgx.ErrNoRows }}
			},
			query: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
				t.Fatal("Query() should not be called")
				return nil, nil
			},
		}, centersettings.DeploymentDefaults{})
		if err != nil {
			t.Fatalf("loadDashboardNotificationStatus() error = %v", err)
		}
		if status != (incidents.DashboardNotificationStatus{}) {
			t.Fatalf("status = %#v, want zero false status", status)
		}
	})

	t.Run("inherited deployment settings are configured", func(t *testing.T) {
		status, err := loadDashboardNotificationStatus(context.Background(), fakeDashboardQueryer{
			queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
				return fakeRow{scan: func(dest ...any) error {
					*(dest[0].(*string)) = ""
					*(dest[1].(*string)) = ""
					*(dest[2].(*bool)) = false
					*(dest[3].(*bool)) = false
					*(dest[4].(*string)) = ""
					return nil
				}}
			},
			query: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
				t.Fatal("Query() should not be called")
				return nil, nil
			},
		}, centersettings.DeploymentDefaults{
			Telegram: centersettings.TelegramSettings{BotToken: "deployment-token", ChatID: "deployment-chat"},
		})
		if err != nil {
			t.Fatalf("loadDashboardNotificationStatus() error = %v", err)
		}
		if !status.TelegramConfigured {
			t.Fatalf("status = %#v, want inherited configured Telegram", status)
		}
	})
	t.Run("managed disable ignores deployment settings", func(t *testing.T) {
		status, err := loadDashboardNotificationStatus(context.Background(), fakeDashboardQueryer{
			queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
				return fakeRow{scan: func(dest ...any) error {
					*(dest[0].(*string)) = ""
					*(dest[1].(*string)) = ""
					*(dest[2].(*bool)) = true
					*(dest[3].(*bool)) = false
					*(dest[4].(*string)) = ""
					return nil
				}}
			},
			query: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
				t.Fatal("Query() should not be called")
				return nil, nil
			},
		}, centersettings.DeploymentDefaults{
			Telegram: centersettings.TelegramSettings{BotToken: "deployment-token", ChatID: "deployment-chat"},
		})
		if err != nil {
			t.Fatalf("loadDashboardNotificationStatus() error = %v", err)
		}
		if status.TelegramConfigured {
			t.Fatalf("status = %#v, want disabled Telegram", status)
		}
	})

	t.Run("configured settings row computes booleans only", func(t *testing.T) {
		status, err := loadDashboardNotificationStatus(context.Background(), fakeDashboardQueryer{
			queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
				return fakeRow{scan: func(dest ...any) error {
					*(dest[0].(*string)) = "stored-token"
					*(dest[1].(*string)) = "stored-chat"
					*(dest[2].(*bool)) = true
					*(dest[3].(*bool)) = true
					*(dest[4].(*string)) = "https://feishu.example.test/hook"
					return nil
				}}
			},
			query: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
				t.Fatal("Query() should not be called")
				return nil, nil
			},
		}, centersettings.DeploymentDefaults{})
		if err != nil {
			t.Fatalf("loadDashboardNotificationStatus() error = %v", err)
		}
		if !status.TelegramConfigured || !status.FeishuConfigured {
			t.Fatalf("status = %#v, want all configured booleans", status)
		}
	})
	t.Run("settings query errors surface", func(t *testing.T) {
		wantErr := errors.New("database unavailable")
		_, err := loadDashboardNotificationStatus(context.Background(), fakeDashboardQueryer{
			queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
				return fakeRow{scan: func(dest ...any) error { return wantErr }}
			},
			query: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
				t.Fatal("Query() should not be called")
				return nil, nil
			},
		}, centersettings.DeploymentDefaults{})
		if !errors.Is(err, wantErr) {
			t.Fatalf("loadDashboardNotificationStatus() error = %v, want %v", err, wantErr)
		}
	})
}

func TestPostgresDashboardRepositoryListEventsBuildsFilters(t *testing.T) {
	capturedSQL := ""
	repo := &PostgresDashboardRepository{db: fakeDashboardQueryer{
		queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return fakeRow{scan: func(dest ...any) error { return nil }}
		},
		query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			capturedSQL = sql
			return &fakeDashboardRows{}, nil
		},
	}}

	_, err := repo.ListEvents(context.Background(), EventsFilter{
		ObjectType: incidents.ObjectTypeTarget,
		ObjectID:   "tg_001",
		Severity:   incidents.SeverityAlert,
		EventType:  incidents.EventIncidentEscalated,
		Limit:      20,
	})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	for _, want := range []string{"object_type = $1", "object_id = $2", "severity = $3", "event_type = $4"} {
		if !containsSQL([]string{capturedSQL}, want) {
			t.Fatalf("capturedSQL = %q, want %q", capturedSQL, want)
		}
	}
}

func TestPostgresDashboardRepositoryListEventsDefaultsToCurrentAssetVisibility(t *testing.T) {
	capturedSQL := ""
	repo := &PostgresDashboardRepository{db: fakeDashboardQueryer{
		queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return fakeRow{scan: func(dest ...any) error { return nil }}
		},
		query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			capturedSQL = sql
			return &fakeDashboardRows{}, nil
		},
	}}

	_, err := repo.ListEvents(context.Background(), EventsFilter{Limit: 20})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	for _, want := range []string{
		"visible_events as",
		"from state_change_events e",
		"e.object_type = 'monitoring_instance'",
		"from monitoring_instances mi",
		"from vps_assets v",
		"lifecycle_status <> '已退役'",
		"e.object_type = 'target'",
		"from targets t",
		"from asset_service_associations",
		"from asset_domain_associations",
		"v.lifecycle_status = 'active'",
	} {
		if !strings.Contains(capturedSQL, want) {
			t.Fatalf("capturedSQL = %q, want %q", capturedSQL, want)
		}
	}
}

func TestPostgresDashboardRepositoryListEventsBuildsAdvancedContextFilters(t *testing.T) {
	from := time.Date(2026, time.April, 25, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.April, 26, 0, 0, 0, 0, time.UTC)
	capturedSQL := ""
	repo := &PostgresDashboardRepository{db: fakeDashboardQueryer{
		queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return fakeRow{scan: func(dest ...any) error { return nil }}
		},
		query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			capturedSQL = sql
			return &fakeDashboardRows{}, nil
		},
	}}

	_, err := repo.ListEvents(context.Background(), EventsFilter{
		CreatedFrom:      &from,
		CreatedTo:        &to,
		Label:            "edge",
		NotificationOnly: true,
		Limit:            20,
	})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	for _, want := range []string{
		"case when jsonb_typeof(e.payload -> 'event_at') = 'string' then (e.payload ->> 'event_at')::timestamptz else e.created_at end >= $1",
		"case when jsonb_typeof(e.payload -> 'event_at') = 'string' then (e.payload ->> 'event_at')::timestamptz else e.created_at end <= $2",
		"e.payload, case when jsonb_typeof(e.payload -> 'event_at') = 'string' then (e.payload ->> 'event_at')::timestamptz else e.created_at end",
		"order by case when jsonb_typeof(e.payload -> 'event_at') = 'string' then (e.payload ->> 'event_at')::timestamptz else e.created_at end desc, e.event_id desc limit $4",
		"n.labels @> array[$3]::text[]",
		"t.labels @> array[$3]::text[]",
		"from notification_records nr",
		"nr.incident_id = e.payload ->> 'incident_id'",
	} {
		if !containsSQL([]string{capturedSQL}, want) {
			t.Fatalf("capturedSQL = %q, want %q", capturedSQL, want)
		}
	}
}

func TestPostgresDashboardRepositoryListEventsBuildsShortcutFilters(t *testing.T) {
	tests := []struct {
		name   string
		filter EventsFilter
		want   string
	}{
		{
			name:   "recovery only",
			filter: EventsFilter{RecoveryOnly: true},
			want:   "e.event_type = 'incident_recovered'",
		},
		{
			name:   "maintenance only",
			filter: EventsFilter{MaintenanceOnly: true},
			want:   "e.event_type in ('monitoring_instance_monitoring_maintenance_entered'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			capturedSQL := ""
			repo := &PostgresDashboardRepository{db: fakeDashboardQueryer{
				queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
					return fakeRow{scan: func(dest ...any) error { return nil }}
				},
				query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
					capturedSQL = sql
					return &fakeDashboardRows{}, nil
				},
			}}

			_, err := repo.ListEvents(context.Background(), tt.filter)
			if err != nil {
				t.Fatalf("ListEvents() error = %v", err)
			}
			if !containsSQL([]string{capturedSQL}, tt.want) {
				t.Fatalf("capturedSQL = %q, want %q", capturedSQL, tt.want)
			}
		})
	}
}

func TestPostgresDashboardRepositoryListEventsExcludesBackfilledEventsByDefault(t *testing.T) {
	capturedSQL := ""
	repo := &PostgresDashboardRepository{db: fakeDashboardQueryer{
		queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return fakeRow{scan: func(dest ...any) error { return nil }}
		},
		query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			capturedSQL = sql
			return &fakeDashboardRows{}, nil
		},
	}}

	_, err := repo.ListEvents(context.Background(), EventsFilter{Limit: 20})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	for _, want := range []string{
		"not (",
		"jsonb_typeof(e.payload -> 'is_backfilled') = 'boolean'",
		"(e.payload ->> 'is_backfilled')::boolean",
		"from monitoring_instance_heartbeats nh",
		"nh.is_backfilled",
		"from host_samples hs",
		"hs.is_backfilled",
		"from probe_observations po",
		"po.is_backfilled",
		"observed_at = case when jsonb_typeof(e.payload -> 'event_at') = 'string' then (e.payload ->> 'event_at')::timestamptz else e.created_at end",
	} {
		if !containsSQL([]string{capturedSQL}, want) {
			t.Fatalf("capturedSQL = %q, want %q", capturedSQL, want)
		}
	}
}

func TestPostgresDashboardRepositoryListEventsIncludesBackfilledEventsWhenRequested(t *testing.T) {
	capturedSQL := ""
	repo := &PostgresDashboardRepository{db: fakeDashboardQueryer{
		queryRow: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return fakeRow{scan: func(dest ...any) error { return nil }}
		},
		query: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			capturedSQL = sql
			return &fakeDashboardRows{}, nil
		},
	}}

	_, err := repo.ListEvents(context.Background(), EventsFilter{IncludeBackfilled: true})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	for _, notWant := range []string{
		"from monitoring_instance_heartbeats nh",
		"from host_samples hs",
		"from probe_observations po",
	} {
		if containsSQL([]string{capturedSQL}, notWant) {
			t.Fatalf("capturedSQL = %q, did not want backfill exclusion %q", capturedSQL, notWant)
		}
	}
}

type fakeDashboardQueryer struct {
	queryRow func(context.Context, string, ...any) pgx.Row
	query    func(context.Context, string, ...any) (pgx.Rows, error)
}

func (f fakeDashboardQueryer) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return f.queryRow(ctx, sql, args...)
}

func (f fakeDashboardQueryer) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return f.query(ctx, sql, args...)
}

func newFakeDashboardRepository(queryer fakeDashboardQueryer) *PostgresDashboardRepository {
	return &PostgresDashboardRepository{
		db: queryer,
		beginTx: func(context.Context, pgx.TxOptions) (dashboardReadTx, error) {
			return &fakeDashboardReadTx{fakeDashboardQueryer: queryer}, nil
		},
	}
}

type fakeDashboardReadTx struct {
	fakeDashboardQueryer
}

func (*fakeDashboardReadTx) Commit(context.Context) error   { return nil }
func (*fakeDashboardReadTx) Rollback(context.Context) error { return nil }

type fakeDashboardScan struct{ scan func(dest ...any) error }

type fakeDashboardRows struct {
	rows []fakeDashboardScan
	idx  int
}

func (f *fakeDashboardRows) Close()                                       {}
func (f *fakeDashboardRows) Err() error                                   { return nil }
func (f *fakeDashboardRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (f *fakeDashboardRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (f *fakeDashboardRows) RawValues() [][]byte                          { return nil }
func (f *fakeDashboardRows) Values() ([]any, error)                       { return nil, nil }
func (f *fakeDashboardRows) Conn() *pgx.Conn                              { return nil }
func (f *fakeDashboardRows) Next() bool {
	if f.idx >= len(f.rows) {
		return false
	}
	f.idx++
	return true
}
func (f *fakeDashboardRows) Scan(dest ...any) error { return f.rows[f.idx-1].scan(dest...) }

func firstSQLContaining(sqls []string, want string) string {
	for _, sql := range sqls {
		if strings.Contains(sql, want) {
			return sql
		}
	}
	return ""
}

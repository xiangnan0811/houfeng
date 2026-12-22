package store

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"houfeng/internal/center/incidents"
	"houfeng/internal/center/notify"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/subscriptioncosts"
	"houfeng/internal/center/subscriptions"
)

type reminderDispatchCounter struct{ calls atomic.Int32 }

func (d *reminderDispatchCounter) Dispatch(context.Context, string) []incidents.NotificationDelivery {
	d.calls.Add(1)
	return []incidents.NotificationDelivery{
		{Channel: incidents.NotificationChannelTelegram, Status: incidents.DeliveryStatusSent},
		{Channel: incidents.NotificationChannelFeishu, Status: incidents.DeliveryStatusFailed},
	}
}

func TestPostgresIntegrationConcurrentReminderScans(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "concurrent-reminder", 4)
	execSubscriptionCostSQL(t, ctx, fixture.db, `insert into vps_assets (vps_id,display_name,lifecycle_status,usage_status) values ('vps_due','Due','active','in_use')`)
	execSubscriptionCostSQL(t, ctx, fixture.db, `insert into subscriptions (subscription_id,vps_id,price,currency,billing_cycle,billing_months,monthly_price,status,renew_at) values ('sub_due','vps_due',10,'CNY','monthly',1,10,'active',current_date+7)`)
	dispatcher := &reminderDispatchCounter{}
	settings := NewPostgresSettingsRepository(pool, centersettings.DeploymentDefaults{IncidentSweepIntervalSeconds: 5, IncidentSweepSource: centersettings.ConfigSourceDefault})
	scan := func() error {
		return subscriptioncosts.NewReminderService(NewPostgresSubscriptionCostRepository(pool), settings, dispatcher, nil).Scan(ctx)
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- scan() }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err := scan(); err != nil {
		t.Fatal(err)
	}
	var matches int
	err := pool.QueryRow(ctx, `select count(*) from subscription_reminder_deliveries d
		join notification_records t on t.notification_id=d.notification_id and t.object_id=d.subscription_id
		join notification_records f on f.notification_id=d.notification_id||':feishu' and f.object_id=d.subscription_id
		where d.subscription_id='sub_due' and d.delivery_status='sent' and d.sent_at=t.sent_at
		and t.channel='telegram' and t.delivery_status='sent' and t.summary=d.summary
		and f.channel='feishu' and f.delivery_status='failed' and f.sent_at is null`).Scan(&matches)
	if err != nil || matches != 1 || dispatcher.calls.Load() != 1 {
		t.Fatalf("dispatches=%d linked outcomes=%d error=%v", dispatcher.calls.Load(), matches, err)
	}
}

func TestPostgresIntegrationSubscriptionReminderAtomicAudit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "subscription-reminder-audit", 2)
	execSubscriptionCostSQL(t, ctx, fixture.db, `insert into vps_assets (vps_id, display_name, lifecycle_status, usage_status) values ('vps_reminder_audit', 'VPS', 'active', 'in_use')`)
	execSubscriptionCostSQL(t, ctx, fixture.db, `insert into subscriptions (subscription_id, vps_id, price, currency, billing_cycle, billing_months, monthly_price, status) values ('sub_reminder_audit', 'vps_reminder_audit', 10, 'CNY', 'monthly', 1, 10, 'active')`)
	repo := NewPostgresSubscriptionCostRepository(pool)
	input := subscriptioncosts.ReminderDeliveryInput{SubscriptionID: "sub_reminder_audit", VPSID: "vps_reminder_audit", RenewAt: subscriptions.NewDate(time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)), OffsetDays: 7, Kind: subscriptioncosts.ReminderKindRenewal}
	id, inserted, err := repo.TryCreateReminderDelivery(ctx, input)
	if err != nil || !inserted {
		t.Fatalf("reserve = %q, %v, %v", id, inserted, err)
	}
	if _, inserted, err := repo.TryCreateReminderDelivery(ctx, input); err != nil || inserted {
		t.Fatalf("duplicate reservation = %v, %v", inserted, err)
	}
	var primary, summary string
	if err := pool.QueryRow(ctx, `select notification_id, summary from subscription_reminder_deliveries where delivery_id=$1`, id).Scan(&primary, &summary); err != nil {
		t.Fatal(err)
	}
	if primary == "" || summary != subscriptioncosts.ReminderPendingSummary {
		t.Fatalf("reservation = %q, %q", primary, summary)
	}
	// A conflicting second channel forces the first insert to roll back.
	execSubscriptionCostSQL(t, ctx, fixture.db, `insert into notification_records (notification_id, object_type, object_id, channel, delivery_status, summary) values ($1, 'subscription', 'sub_reminder_audit', 'feishu', 'failed', 'collision')`, primary+":feishu")
	now := time.Now().UTC()
	update := subscriptioncosts.ReminderDeliveryUpdate{Status: "sent", Summary: subscriptioncosts.ReminderAmbiguousSummary + " reminder", SentAt: &now, Deliveries: []incidents.NotificationDelivery{{Channel: incidents.NotificationChannelTelegram, Status: incidents.DeliveryStatusSent}, {Channel: incidents.NotificationChannelFeishu, Status: incidents.DeliveryStatusFailed, Error: notify.NewSendFailure(notify.SendFailureUnknown)}}}
	if err := repo.FinalizeReminderDelivery(ctx, id, update); err == nil {
		t.Fatal("expected second insert conflict")
	}
	var primaryCount int
	if err := pool.QueryRow(ctx, `select count(*) from notification_records where notification_id=$1`, primary).Scan(&primaryCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select summary from subscription_reminder_deliveries where delivery_id=$1`, id).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if primaryCount != 0 || summary != subscriptioncosts.ReminderPendingSummary {
		t.Fatalf("rollback primary count=%d summary=%q", primaryCount, summary)
	}
	execSubscriptionCostSQL(t, ctx, fixture.db, `delete from notification_records where notification_id=$1`, primary+":feishu")
	if err := repo.FinalizeReminderDelivery(ctx, id, update); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if err := repo.FinalizeReminderDelivery(ctx, id, update); err == nil {
		t.Fatal("duplicate finalize accepted")
	}
	var objectType, objectID, channelSummary string
	var incidentID *string
	if err := pool.QueryRow(ctx, `select object_type, object_id, incident_id, summary from notification_records where notification_id=$1`, primary+":feishu").Scan(&objectType, &objectID, &incidentID, &channelSummary); err != nil {
		t.Fatal(err)
	}
	if objectType != "subscription" || objectID != input.SubscriptionID || incidentID != nil || !strings.HasPrefix(channelSummary, subscriptioncosts.ReminderChannelUnknownSummary) {
		t.Fatalf("channel audit = %s/%s %v %q", objectType, objectID, incidentID, channelSummary)
	}
	if err := pool.QueryRow(ctx, `select summary from subscription_reminder_deliveries where delivery_id=$1`, id).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(summary, subscriptioncosts.ReminderAmbiguousSummary) {
		t.Fatalf("aggregate summary = %q", summary)
	}

	input.OffsetDays = 14
	suppressedID, inserted, err := repo.TryCreateReminderDelivery(ctx, input)
	if err != nil || !inserted {
		t.Fatalf("suppressed reserve = %v, %v", inserted, err)
	}
	suppressed := subscriptioncosts.ReminderDeliveryUpdate{Status: "suppressed", Summary: "reminder", Deliveries: []incidents.NotificationDelivery{{Channel: incidents.NotificationChannelTelegram, Status: incidents.DeliveryStatusSuppressed}}}
	if err := repo.FinalizeReminderDelivery(ctx, suppressedID, suppressed); err != nil {
		t.Fatalf("suppressed finalize: %v", err)
	}
	var state string
	if err := pool.QueryRow(ctx, `select n.delivery_status from subscription_reminder_deliveries d join notification_records n on n.notification_id=d.notification_id where d.delivery_id=$1`, suppressedID).Scan(&state); err != nil || state != "suppressed" {
		t.Fatalf("suppressed channel = %q, %v", state, err)
	}

	execSubscriptionCostSQL(t, ctx, fixture.db, `insert into subscription_reminder_deliveries (delivery_id, subscription_id, vps_id, renew_at, offset_days, reminder_kind, channel, delivery_status, summary) values ('legacy_reminder', 'sub_reminder_audit', 'vps_reminder_audit', '2026-07-01', 21, 'renewal', 'dispatch', 'suppressed', 'legacy')`)
	if err := repo.FinalizeReminderDelivery(ctx, "legacy_reminder", suppressed); err == nil {
		t.Fatal("legacy row finalized")
	}
	var legacyID *string
	if err := pool.QueryRow(ctx, `select notification_id from subscription_reminder_deliveries where delivery_id='legacy_reminder'`).Scan(&legacyID); err != nil || legacyID != nil {
		t.Fatalf("legacy notification = %v, %v", legacyID, err)
	}

	input.OffsetDays = 1
	id, inserted, err = repo.TryCreateReminderDelivery(ctx, input)
	if err != nil || !inserted {
		t.Fatalf("second reserve = %v, %v", inserted, err)
	}
	execSubscriptionCostSQL(t, ctx, fixture.db, `update subscriptions set status='cancelled' where subscription_id='sub_reminder_audit'`)
	if err := repo.FinalizeReminderDelivery(ctx, id, update); err == nil {
		t.Fatal("finalized cancelled subscription")
	}
}

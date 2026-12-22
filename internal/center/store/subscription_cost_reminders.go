package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/incidents"
	"houfeng/internal/center/notify"
	"houfeng/internal/center/subscriptioncosts"
)

// FinalizeReminderDelivery commits the aggregate and all channel records together.
// A reserved primary ID without its record remains evidence of an interrupted send.
func (r *PostgresSubscriptionCostRepository) FinalizeReminderDelivery(ctx context.Context, deliveryID string, input subscriptioncosts.ReminderDeliveryUpdate) error {
	tx, err := r.beginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin reminder finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockAssetGraphForSync(ctx, tx); err != nil {
		return err
	}
	if len(input.Deliveries) == 0 {
		return errors.New("missing reminder channel outcomes")
	}
	var subscriptionID, primaryID string
	err = tx.QueryRow(ctx, `
		update subscription_reminder_deliveries d
		set delivery_status = $2, summary = $3, sent_at = $4, updated_at = now()
		from subscriptions s join vps_assets v on v.vps_id = s.vps_id
		where d.delivery_id = $1 and d.notification_id is not null and d.summary = $5
		  and s.subscription_id = d.subscription_id and s.vps_id = d.vps_id
		  and s.status = 'active' and v.lifecycle_status = 'active'
		returning d.subscription_id, d.notification_id`, deliveryID, input.Status, input.Summary, input.SentAt, subscriptioncosts.ReminderPendingSummary).Scan(&subscriptionID, &primaryID)
	if err != nil {
		return fmt.Errorf("finalize pending reminder reservation: %w", err)
	}
	message := strings.TrimPrefix(input.Summary, subscriptioncosts.ReminderAmbiguousSummary+" ")
	for i, delivery := range input.Deliveries {
		id := primaryID
		if i > 0 {
			id += ":" + string(delivery.Channel)
		}
		channelSummary := message
		if class, ok := notify.ClassifySendFailure(delivery.Error); ok && class == notify.SendFailureUnknown {
			channelSummary = subscriptioncosts.ReminderChannelUnknownSummary + " " + channelSummary
		}
		var sentAt any
		if delivery.Status == incidents.DeliveryStatusSent {
			sentAt = input.SentAt
		}
		if _, err := tx.Exec(ctx, `
			insert into notification_records
			(notification_id, incident_id, object_type, object_id, channel, delivery_status, summary, sent_at)
			values ($1, null, 'subscription', $2, $3, $4, $5, $6)`,
			id, subscriptionID, string(delivery.Channel), string(delivery.Status), channelSummary, sentAt); err != nil {
			return fmt.Errorf("insert reminder channel notification: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit reminder finalization: %w", err)
	}
	return nil
}

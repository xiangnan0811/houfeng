package subscriptioncosts

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"houfeng/internal/center/incidents"
	"houfeng/internal/center/notify"
)

func TestReminderServiceDoesNotRedispatchAfterFinalizeFailure(t *testing.T) {
	repo := &fakeSubscriptionCostRepo{candidates: []ReminderCandidate{{SubscriptionID: "sub_1", VPSID: "vps_1", RenewAt: *datePtr(t, "2026-06-16"), Kind: ReminderKindRenewal}}, finalizeError: errors.New("database unavailable")}
	dispatcher := &fakeDispatcher{deliveries: []incidents.NotificationDelivery{{Channel: incidents.NotificationChannelTelegram, Status: incidents.DeliveryStatusSent}}}
	service := NewReminderService(repo, &fakeSettingsRepo{settings: defaultCenterSettings()}, dispatcher, slog.Default())
	for range 2 {
		if err := service.Scan(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if dispatcher.calls != 1 || len(repo.finalizations) != 1 {
		t.Fatalf("dispatches=%d finalizations=%d", dispatcher.calls, len(repo.finalizations))
	}
}

func TestReminderServiceOutcomeSemantics(t *testing.T) {
	tests := []struct {
		name       string
		deliveries []incidents.NotificationDelivery
		status     string
		ambiguous  bool
	}{
		{"partial delivery", []incidents.NotificationDelivery{{Channel: incidents.NotificationChannelTelegram, Status: incidents.DeliveryStatusSent}, {Channel: incidents.NotificationChannelFeishu, Status: incidents.DeliveryStatusFailed, Error: notify.NewSendFailure(notify.SendFailurePermanent)}}, "sent", false},
		{"unknown despite success", []incidents.NotificationDelivery{{Channel: incidents.NotificationChannelTelegram, Status: incidents.DeliveryStatusSent}, {Channel: incidents.NotificationChannelFeishu, Status: incidents.DeliveryStatusFailed, Error: notify.NewSendFailure(notify.SendFailureUnknown)}}, "sent", true},
		{"settings failure", []incidents.NotificationDelivery{{Channel: incidents.NotificationChannelTelegram, Status: incidents.DeliveryStatusFailed, Error: errors.New("secret should not be recorded")}}, "failed", false},
		{"suppressed", nil, "suppressed", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeSubscriptionCostRepo{candidates: []ReminderCandidate{{SubscriptionID: "sub_1", VPSID: "vps_1", RenewAt: *datePtr(t, "2026-06-16"), Kind: ReminderKindRenewal}}}
			dispatcher := &fakeDispatcher{deliveries: tt.deliveries}
			service := NewReminderService(repo, &fakeSettingsRepo{settings: defaultCenterSettings()}, dispatcher, slog.Default())
			if err := service.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(repo.finalizations) != 1 {
				t.Fatalf("finalizations = %d", len(repo.finalizations))
			}
			got := repo.finalizations[0]
			if got.Status != tt.status || strings.HasPrefix(got.Summary, ReminderAmbiguousSummary) != tt.ambiguous || strings.Contains(got.Summary, "secret") {
				t.Fatalf("finalization = %#v", got)
			}
			if len(got.Deliveries) == 0 {
				t.Fatal("missing channel record")
			}
			if err := service.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			if dispatcher.calls != 1 {
				t.Fatalf("dispatch calls = %d, want one", dispatcher.calls)
			}
		})
	}
}

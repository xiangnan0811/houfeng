package incidents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/notify"
	"houfeng/internal/center/runtimefacts"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/syncing"
	"houfeng/internal/center/targets"
)

func TestQueuedSyncUsesFactsArrivingAfterAcceptance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		accepted := time.Now().UTC()
		work, cancel := syncing.NewIncidentTask(t.Context())
		defer cancel()
		time.Sleep(10 * time.Second)
		now := time.Now().UTC()
		const id = "mi_queue"
		record := monitoringinstances.Record{MonitoringInstanceID: id, LastLiveHeartbeatAt: &now}
		previous := activeIncident(ObjectTypeMonitoringInstance, id, IncidentMonitoringInstanceHeartbeatMissing, accepted.Add(-time.Minute))
		snapshots := &fakeSnapshotReader{
			activeByObject: map[string][]IncidentRecord{"monitoring_instance:" + id: {previous}},
			liveHeartbeatReceipts: map[string][]LiveHeartbeatReceipt{id: {
				{SyncBatchID: "third", ReceivedAt: now},
				{SyncBatchID: "second", ReceivedAt: accepted.Add(5 * time.Second)},
				{SyncBatchID: "first", ReceivedAt: accepted},
			}},
			hostSamples: map[string][]runtimefacts.HostSample{id: {
				{ObservedAt: now, Load5: 6.2},
				{ObservedAt: now.Add(-8 * time.Minute), Load5: 6.3},
				{ObservedAt: now.Add(-15 * time.Minute), Load5: 6.1},
			}},
		}
		settings := centersettings.Default()
		settings.HostSampleFrequencyTier = targets.FrequencyTier5m
		writer := &fakeMutationWriter{}
		svc := NewSettingsBackedService(&fakeMonitoringInstanceRepo{getMonitoringInstanceResult: record}, &fakeTargetRepo{}, snapshots, writer, nil, &fakeSettingsRepository{getSettingsResult: settings}, nil, 5*time.Second, time.Minute)
		batch := syncing.Batch{MonitoringInstanceID: id, Heartbeats: []syncing.HeartbeatPayload{{SyncBatchID: "first"}}}
		if err := svc.AfterSuccessfulSync(work, batch, syncing.Result{AcceptedAt: accepted}); err != nil {
			t.Fatal(err)
		}
		if len(writer.mutations) != 1 {
			t.Fatalf("mutations=%d", len(writer.mutations))
		}
		var recovered, pressure bool
		for _, event := range writer.mutations[0].Events {
			switch event.IncidentClass {
			case IncidentMonitoringInstanceHeartbeatMissing:
				recovered = event.EventType == EventIncidentRecovered && event.CreatedAt.Equal(now) && event.Provenance == MonitoringEventProvenanceCenter
			case IncidentMonitoringInstanceResourcePressure:
				pressure = event.CreatedAt.Equal(now) && !event.IsBackfilled
			}
		}
		if !recovered || !pressure {
			t.Fatalf("late receipt or resource sample missing: %+v", writer.mutations[0].Events)
		}
	})
}

type timedChannel func(context.Context) error

func (send timedChannel) Send(ctx context.Context, _ string) error { return send(ctx) }

type timedRecordWriter struct {
	fakeMutationWriter
	remaining time.Duration
}

func (w *timedRecordWriter) AppendNotificationRecords(ctx context.Context, records []NotificationRecordWrite) error {
	deadline, _ := ctx.Deadline()
	w.remaining = time.Until(deadline)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
		return w.fakeMutationWriter.AppendNotificationRecords(ctx, records)
	}
}

func TestQueuedSyncRecordsMixedChannelsAfterSendDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().UTC()
		work, cancel := syncing.NewIncidentTask(t.Context())
		defer cancel()
		settings := centersettings.Default()
		settings.Telegram = centersettings.TelegramSettings{BotToken: "test", ChatID: "test", RuntimeManaged: true}
		settings.FeishuEnabled, settings.FeishuWebhookURL = true, "https://example.test/hook"
		writer := &timedRecordWriter{}
		var logs bytes.Buffer
		repo := &fakeMonitoringInstanceRepo{getMonitoringInstanceResult: monitoringinstances.Record{MonitoringInstanceID: "mi_queue", LastHeartbeatAt: &start}}
		snapshots := &fakeSnapshotReader{hostSamples: map[string][]runtimefacts.HostSample{"mi_queue": {{ObservedAt: start, DiskUsedPct: 92}}}}
		svc := NewService(repo, &fakeTargetRepo{}, snapshots, writer, nil, slog.New(slog.NewTextHandler(&logs, nil)), 5*time.Second, time.Minute)
		var telegram, feishu int
		svc.dispatcher = NewSettingsAwareNotificationDispatcher(&fakeSettingsRepository{getSettingsResult: settings}, func(string, string) Notifier {
			return timedChannel(func(context.Context) error {
				telegram++
				time.Sleep(9 * time.Second)
				return nil
			})
		}, func(string) Notifier {
			return timedChannel(func(ctx context.Context) error {
				feishu++
				select {
				case <-ctx.Done():
					return fmt.Errorf("private response: %w", notify.NewSendFailure(notify.SendFailureUnknown))
				case <-time.After(10 * time.Second):
					t.Fatal("second channel exceeded the task budget")
					return nil
				}
			})
		})
		time.Sleep(time.Second)
		if err := svc.AfterSuccessfulSync(work, syncing.Batch{MonitoringInstanceID: "mi_queue"}, syncing.Result{AcceptedAt: start}); err != nil {
			t.Fatal(err)
		}
		if time.Since(start) != 14*time.Second || writer.remaining != 2*time.Second || telegram != 1 || feishu != 1 || len(writer.notifications) != 1 || len(writer.notifications[0]) != 2 {
			t.Fatalf("elapsed=%v tail=%v sends=%d/%d records=%v", time.Since(start), writer.remaining, telegram, feishu, writer.notifications)
		}
		first, last := writer.notifications[0][0], writer.notifications[0][1]
		if first.Channel != NotificationChannelTelegram || first.DeliveryStatus != DeliveryStatusSent || first.SentAt == nil || last.Channel != NotificationChannelFeishu || last.DeliveryStatus != DeliveryStatusFailed || last.SentAt != nil {
			t.Fatalf("mixed records=%v", writer.notifications)
		}
		if !strings.Contains(logs.String(), `error="notification provider outcome unknown"`) || strings.Contains(logs.String(), "private response") {
			t.Fatalf("unexpected diagnostic: %s", logs.String())
		}
	})
}

type feishuSettingsLookup struct {
	reads    int
	expireAt int
}

func (s *feishuSettingsLookup) GetNotificationSettings(ctx context.Context) (centersettings.NotificationSettings, error) {
	s.reads++
	if s.reads == s.expireAt {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return centersettings.NotificationSettings{}, err
	}
	return centersettings.NotificationSettings{FeishuEnabled: true, FeishuWebhookURL: "https://example.test/hook"}, nil
}

func TestQueuedSyncFeishuOnlyDeadlineAcrossDecisions(t *testing.T) {
	for _, tc := range []struct {
		name           string
		expireAtLookup int
		suppressSecond bool
		wantReads      int
		wantStatus     DeliveryStatus
	}{
		{"first send consumes budget", 0, false, 1, DeliveryStatusFailed},
		{"second send lookup expires", 2, false, 2, DeliveryStatusSent},
		{"second suppression lookup expires", 2, true, 2, DeliveryStatusSent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				work, cancel := syncing.NewIncidentTask(t.Context())
				defer cancel()
				time.Sleep(5 * time.Second) // remaining budget is below one channel's timeout
				lookup := &feishuSettingsLookup{expireAt: tc.expireAtLookup}
				writer := &timedRecordWriter{}
				svc := NewService(nil, nil, nil, writer, nil, nil, 5*time.Second, time.Minute)
				sends := 0
				svc.dispatcher = NewSettingsAwareNotificationDispatcher(lookup, nil, func(string) Notifier {
					return timedChannel(func(ctx context.Context) error {
						sends++
						if tc.expireAtLookup == 0 {
							<-ctx.Done()
							return notify.NewSendFailure(notify.SendFailureUnknown)
						}
						return nil
					})
				})
				decision := func(class IncidentClass, summary string, send bool) classEvaluation {
					return classEvaluation{class: class, result: EvaluationResult{Notification: &NotificationDecision{
						ShouldSend: send, Reason: NotificationReasonStarted, Summary: summary,
					}}}
				}
				evaluations := []classEvaluation{
					decision(IncidentMonitoringInstanceDiskPressure, "disk", true),
					decision(IncidentMonitoringInstanceInodePressure, "inode", !tc.suppressSecond),
					decision(IncidentMonitoringInstanceResourcePressure, "resource", true),
				}
				if err := svc.appendNotificationRecordsWithPolicy(work, ObjectTypeMonitoringInstance, "mi_queue", evaluations, defaultNotificationPolicy(), nil); err != nil {
					t.Fatal(err)
				}
				if !errors.Is(work.Err(), context.DeadlineExceeded) || sends != 1 || lookup.reads != tc.wantReads || len(writer.notifications) != 1 || len(writer.notifications[0]) != 1 {
					t.Fatalf("deadline=%v sends=%d reads=%d records=%+v", work.Err(), sends, lookup.reads, writer.notifications)
				}
				got := writer.notifications[0][0]
				if got.Channel != NotificationChannelFeishu || got.Summary != "disk" || got.DeliveryStatus != tc.wantStatus {
					t.Fatalf("wrong channel or decision persisted: %+v", got)
				}
			})
		})
	}
}

func TestNotificationRecordContextRespectsStopAndOrdinaryFence(t *testing.T) {
	for _, queued := range []bool{false, true} {
		ctx, stop := context.WithCancel(t.Context())
		if queued {
			work, cancel := syncing.NewIncidentTask(ctx)
			defer cancel()
			ctx = work
		}
		write, cancel := syncing.IncidentRecordContext(ctx)
		stop()
		if !errors.Is(write.Err(), context.Canceled) {
			t.Errorf("queued=%v write outlived its parent", queued)
		}
		cancel()
	}
}

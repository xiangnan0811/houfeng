package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/incidents"
)

type backupHealthReader struct {
	status handlers.BackupStatus
	err    error
}

func (r *backupHealthReader) Status(context.Context) (handlers.BackupStatus, error) {
	return r.status, r.err
}

type backupHealthDispatcher struct{ messages []string }

func (d *backupHealthDispatcher) Dispatch(_ context.Context, message string) []incidents.NotificationDelivery {
	d.messages = append(d.messages, message)
	return []incidents.NotificationDelivery{{Status: incidents.DeliveryStatusSent}}
}

func TestBackupHealthDetectsControllerMissingAtBoot(t *testing.T) {
	now := time.Now()
	marker := filepath.Join(t.TempDir(), "automatic.enabled")
	dispatcher := &backupHealthDispatcher{}
	worker := &backupHealthWorker{enabledMarker: marker, client: &backupHealthReader{err: errors.New("offline")}, dispatcher: dispatcher}
	worker.check(t.Context(), now)
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	worker.check(t.Context(), now.Add(time.Hour))
	if len(dispatcher.messages) != 0 {
		t.Fatal("alert during startup grace")
	}
	worker.check(t.Context(), now.Add(time.Hour+5*time.Minute))
	if len(dispatcher.messages) != 1 {
		t.Fatal("manager outage after reboot was silent")
	}
}

func TestBackupHealthAlertsWhenFirstBackupNeverArrives(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	reader := &backupHealthReader{}
	reader.status.Policy.Enabled = true
	dispatcher := &backupHealthDispatcher{}
	worker := &backupHealthWorker{client: reader, dispatcher: dispatcher}
	worker.check(context.Background(), now)
	worker.check(context.Background(), now.Add(47*time.Hour))
	if len(dispatcher.messages) != 0 {
		t.Fatalf("premature notification: %v", dispatcher.messages)
	}
	worker.check(context.Background(), now.Add(48*time.Hour))
	if len(dispatcher.messages) != 1 {
		t.Fatalf("missing overdue notification: %v", dispatcher.messages)
	}
}

func TestBackupHealthAlertsAndRecovery(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	reader := &backupHealthReader{}
	reader.status.Policy.Enabled = true
	reader.status.Archives = append(reader.status.Archives, struct {
		CreatedAt string `json:"created_at"`
	}{CreatedAt: now.Add(-49 * time.Hour).Format(time.RFC3339)})
	dispatcher := &backupHealthDispatcher{}
	worker := &backupHealthWorker{client: reader, dispatcher: dispatcher}
	worker.check(context.Background(), now)
	worker.check(context.Background(), now.Add(time.Hour))
	if len(dispatcher.messages) != 1 {
		t.Fatalf("overdue notifications: %v", dispatcher.messages)
	}
	reader.status.Archives[0].CreatedAt = now.Format(time.RFC3339)
	worker.check(context.Background(), now.Add(2*time.Hour))
	reader.status.Error = "failed"
	worker.check(context.Background(), now.Add(3*time.Hour))
	if len(dispatcher.messages) != 2 {
		t.Fatalf("failure notifications: %v", dispatcher.messages)
	}
	reader.err = errors.New("socket unavailable")
	worker.check(context.Background(), now.Add(4*time.Hour))
	if len(dispatcher.messages) != 3 {
		t.Fatalf("unavailable notifications: %v", dispatcher.messages)
	}
}

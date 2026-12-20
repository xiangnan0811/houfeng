package main

import (
	"context"
	"os"
	"time"

	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/incidents"
)

type backupStatusReader interface {
	Status(context.Context) (handlers.BackupStatus, error)
}

type backupHealthWorker struct {
	client           backupStatusReader
	dispatcher       incidents.NotificationDispatcher
	lastAlert        time.Time
	alertKind        string
	observedEnabled  bool
	enabledMarker    string
	unavailableSince time.Time
	noArchiveSince   time.Time
}

func (w *backupHealthWorker) check(ctx context.Context, now time.Time) {
	statusCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	status, err := w.client.Status(statusCtx)
	cancel()
	kind := ""
	if err != nil {
		_, markerErr := os.Stat(w.enabledMarker)
		if w.observedEnabled || markerErr == nil {
			if w.unavailableSince.IsZero() {
				w.unavailableSince = now
			}
			// The Center can start before its host unit during normal boot.
			if w.observedEnabled || now.Sub(w.unavailableSince) >= 5*time.Minute {
				kind = "unavailable"
			}
		} else {
			w.unavailableSince = time.Time{}
		}
	} else {
		w.unavailableSince = time.Time{}
		w.observedEnabled = status.Policy.Enabled
		var latest time.Time
		for _, archive := range status.Archives {
			if created, err := time.Parse(time.RFC3339, archive.CreatedAt); err == nil && created.After(latest) {
				latest = created
			}
		}
		if !status.Policy.Enabled || !latest.IsZero() {
			w.noArchiveSince = time.Time{}
		} else if w.noArchiveSince.IsZero() {
			w.noArchiveSince = now
		}
		if status.Error != "" {
			kind = "failed"
		} else if status.Policy.Enabled && ((!latest.IsZero() && now.Sub(latest) >= 48*time.Hour) || (!w.noArchiveSince.IsZero() && now.Sub(w.noArchiveSince) >= 48*time.Hour)) {
			kind = "overdue"
		}
	}
	if kind == "" {
		w.alertKind = ""
		w.lastAlert = time.Time{}
		return
	}
	if kind == w.alertKind && now.Sub(w.lastAlert) < 24*time.Hour {
		return
	}
	message := "候风备份失败，请检查备份设置中的状态。"
	if kind == "overdue" {
		message = "候风备份已超过 48 小时未成功，请检查备份服务。"
	}
	if kind == "unavailable" {
		message = "候风备份服务不可用，请检查备份服务。"
	}
	for _, delivery := range w.dispatcher.Dispatch(ctx, message) {
		if delivery.Status == incidents.DeliveryStatusSent {
			w.alertKind, w.lastAlert = kind, now
			break
		}
	}
}

func (w *backupHealthWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return nil
		}
		w.check(ctx, time.Now())
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

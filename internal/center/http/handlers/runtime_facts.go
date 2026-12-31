package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"houfeng/internal/center/auth"
	"houfeng/internal/center/http/sessionctx"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/targets"
)

type hostSampleSubscriber interface {
	SubscribeHostSamples(string) runtimefacts.HostSampleSubscription
}

type monitoringInstanceGetter interface {
	GetMonitoringInstance(context.Context, string) (monitoringinstances.Record, error)
	GetMonitoringInstanceOnlineEvidence(context.Context, string) (runtimefacts.OnlineEvidenceStreamMessage, error)
}

type sessionValidator interface {
	ValidateSession(context.Context, string) error
}

const (
	runtimeStreamSessionCheckInterval   = 5 * time.Second
	runtimeStreamOnlineEvidenceInterval = 5 * time.Second
	runtimeStreamAuthorityTimeout       = 2 * time.Second
	runtimeStreamWriteTimeout           = 5 * time.Second
)

func MonitoringInstanceRuntimeFacts(repo runtimefacts.Repository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		monitoringInstanceID, ok := monitoringInstanceRuntimeFactsPath(r.URL.Path)
		if !ok {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}

		query := r.URL.Query()
		window, err := parseMonitoringRuntimeWindow(query.Get("window"), time.Now().UTC())
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid window: "+err.Error())
			return
		}

		projection := query.Get("projection")
		switch {
		case projection == "":
		case projection == "detail" && window.Key != "realtime":
		case projection == "baseline" && window.Key == "30d":
			window.HostPointsOnly = true
		default:
			writeError(w, http.StatusBadRequest, "invalid projection for runtime window")
			return
		}

		record, err := repo.GetMonitoringInstanceRuntimeFacts(r.Context(), monitoringInstanceID, window)
		if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		if projection == "detail" {
			writeJSON(w, http.StatusOK, projectRuntimeDetail(record))
			return
		}
		if window.HostPointsOnly {
			writeJSON(w, http.StatusOK, struct {
				MonitoringInstanceID string                         `json:"monitoring_instance_id"`
				ReadAt               time.Time                      `json:"read_at"`
				HostMetricPoints     []runtimefacts.HostMetricPoint `json:"host_metric_points"`
			}{record.MonitoringInstanceID, record.ReadAt, record.HostMetricPoints})
			return
		}
		writeJSON(w, http.StatusOK, record)
	})
}

func TargetRuntimeFacts(repo runtimefacts.Repository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		targetID, ok := targetRuntimeFactsPath(r.URL.Path)
		if !ok {
			writeError(w, http.StatusNotFound, "target not found")
			return
		}

		window, limit, err := parseWindow(r.URL.Query().Get("window"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid window: "+err.Error())
			return
		}
		since := time.Now().Add(-window)

		record, err := repo.GetTargetRuntimeFacts(r.Context(), targetID, since, limit)
		if errors.Is(err, targets.ErrTargetNotFound) {
			writeError(w, http.StatusNotFound, "target not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		writeJSON(w, http.StatusOK, record)
	})
}

func MonitoringInstanceRuntimeStream(repo monitoringInstanceGetter, hub hostSampleSubscriber, validator sessionValidator) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		monitoringInstanceID, ok := monitoringInstanceRuntimeStreamPath(r.URL.Path)
		if !ok {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}
		includeSamples := true
		if values, present := r.URL.Query()["include_samples"]; present {
			if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
				writeError(w, http.StatusBadRequest, "invalid include_samples: must be true or false")
				return
			}
			includeSamples = values[0] == "true"
		}
		if repo == nil || hub == nil || validator == nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		sessionID, ok := sessionctx.SessionIDFromContext(r.Context())
		if !ok || strings.TrimSpace(sessionID) == "" {
			writeError(w, http.StatusUnauthorized, "unauthenticated")
			return
		}
		authorityCtx, authorityCancel := context.WithTimeout(r.Context(), runtimeStreamAuthorityTimeout)
		err := validator.ValidateSession(authorityCtx, sessionID)
		authorityCancel()
		if err != nil {
			if errors.Is(err, auth.ErrSessionNotFound) || errors.Is(err, auth.ErrSessionExpired) {
				writeError(w, http.StatusUnauthorized, "unauthenticated")
			} else {
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
			return
		}

		instanceCtx, instanceCancel := context.WithTimeout(r.Context(), runtimeStreamAuthorityTimeout)
		evidence, err := repo.GetMonitoringInstanceOnlineEvidence(instanceCtx, monitoringInstanceID)
		instanceCancel()
		if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
		if err != nil {
			return
		}

		streamCtx, cancelStream := context.WithCancel(r.Context())
		ctx := conn.CloseRead(streamCtx)
		var subscription runtimefacts.HostSampleSubscription
		if includeSamples {
			subscription = hub.SubscribeHostSamples(monitoringInstanceID)
		}
		watcherDone := make(chan struct{})
		go func() {
			defer close(watcherDone)
			ticker := time.NewTicker(runtimeStreamSessionCheckInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					checkCtx, checkCancel := context.WithTimeout(ctx, runtimeStreamAuthorityTimeout)
					err := validator.ValidateSession(checkCtx, sessionID)
					checkCancel()
					if err != nil {
						cancelStream()
						conn.CloseNow()
						return
					}
				}
			}
		}()
		defer func() {
			cancelStream()
			conn.CloseNow()
			<-watcherDone
			subscription.Close()
		}()
		writeMessage := func(message any) error {
			checkCtx, checkCancel := context.WithTimeout(ctx, runtimeStreamAuthorityTimeout)
			err := validator.ValidateSession(checkCtx, sessionID)
			checkCancel()
			if err != nil {
				return err
			}
			writeCtx, writeCancel := context.WithTimeout(ctx, runtimeStreamWriteTimeout)
			defer writeCancel()
			return wsjson.Write(writeCtx, conn, message)
		}
		if err := writeMessage(evidence); err != nil {
			return
		}
		evidenceTicker := time.NewTicker(runtimeStreamOnlineEvidenceInterval)
		defer evidenceTicker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-evidenceTicker.C:
				readCtx, readCancel := context.WithTimeout(ctx, runtimeStreamAuthorityTimeout)
				evidence, err := repo.GetMonitoringInstanceOnlineEvidence(readCtx, monitoringInstanceID)
				readCancel()
				if err != nil || writeMessage(evidence) != nil {
					return
				}
			case message, ok := <-subscription.Messages:
				if !ok {
					return
				}
				readCtx, readCancel := context.WithTimeout(ctx, runtimeStreamAuthorityTimeout)
				current, err := repo.GetMonitoringInstance(readCtx, monitoringInstanceID)
				readCancel()
				if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
					return
				}
				if err != nil {
					return
				}
				if !eligibleRuntimeStreamMessage(message, monitoringInstanceID, current, time.Now().UTC()) {
					continue
				}
				if err := writeMessage(message); err != nil {
					return
				}
			}
		}
	})
}

func eligibleRuntimeStreamMessage(message runtimefacts.HostSampleStreamMessage, monitoringInstanceID string, record monitoringinstances.Record, readAt time.Time) bool {
	if message.Type != "host_sample" ||
		message.MonitoringInstanceID != monitoringInstanceID ||
		!message.ReceivedAt.Equal(message.Sample.ReceivedAt) {
		return false
	}
	sample := message.Sample
	if sample.MonitoringInstanceID != monitoringInstanceID ||
		sample.ObservedAt.IsZero() ||
		sample.ReceivedAt.IsZero() ||
		sample.AgentVersion == "" ||
		sample.Fingerprint == "" ||
		sample.SyncBatchID == "" ||
		record.BindingStatus != monitoringinstances.BindingBound ||
		record.BindingFingerprint == "" ||
		record.BindingEpochStartedAt == nil ||
		sample.Fingerprint != record.BindingFingerprint {
		return false
	}
	if sample.ObservedAt.After(readAt) || sample.ReceivedAt.After(readAt) {
		return false
	}
	return !sample.ReceivedAt.Before(*record.BindingEpochStartedAt)
}

func monitoringInstanceRuntimeFactsPath(path string) (monitoringInstanceID string, ok bool) {
	segments := strings.Split(strings.Trim(strings.TrimPrefix(path, "/api/monitoring-instances/"), "/"), "/")
	if len(segments) != 2 || segments[0] == "" || segments[1] != "runtime-facts" {
		return "", false
	}
	return segments[0], true
}

func monitoringInstanceRuntimeStreamPath(path string) (monitoringInstanceID string, ok bool) {
	segments := strings.Split(strings.Trim(strings.TrimPrefix(path, "/api/monitoring-instances/"), "/"), "/")
	if len(segments) != 2 || segments[0] == "" || segments[1] != "runtime-stream" {
		return "", false
	}
	return segments[0], true
}

func parseMonitoringRuntimeWindow(raw string, now time.Time) (runtimefacts.WindowRequest, error) {
	key := strings.TrimSpace(raw)
	var duration time.Duration
	var bucketCount int
	switch key {
	case "realtime":
		duration = time.Hour
		bucketCount = 720
	case "", "24h":
		key = "24h"
		duration = 24 * time.Hour
		bucketCount = 288
	case "7d":
		duration = 7 * 24 * time.Hour
		bucketCount = 336
	case "30d":
		duration = 30 * 24 * time.Hour
		bucketCount = 720
	case "90d":
		duration = 90 * 24 * time.Hour
		bucketCount = 720
	case "1y":
		duration = 365 * 24 * time.Hour
		bucketCount = 730
	case "all":
		bucketCount = 720
	default:
		return runtimefacts.WindowRequest{}, errMetric("must be realtime, 24h, 7d, 30d, 90d, 1y, or all")
	}

	now = now.UTC()
	startedAt := now.Add(-duration)
	if key == "all" {
		startedAt = time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return runtimefacts.WindowRequest{
		Key:         key,
		StartedAt:   startedAt,
		EndedAt:     now,
		BucketCount: bucketCount,
	}, nil
}

func targetRuntimeFactsPath(path string) (targetID string, ok bool) {
	segments := strings.Split(strings.Trim(strings.TrimPrefix(path, "/api/targets/"), "/"), "/")
	if len(segments) != 2 || segments[0] == "" || segments[1] != "runtime-facts" {
		return "", false
	}
	return segments[0], true
}

package incidents

import "time"

// HeartbeatReceiverSnapshot is process-wide evidence, never proof that a
// particular instance's heartbeat reached or failed to reach the Center.
type HeartbeatReceiverSnapshot struct {
	Status       string
	CheckedAt    *time.Time
	HealthySince *time.Time
	LastFault    string
	LastFaultAt  *time.Time
}

// SetHeartbeatReceiver installs the in-memory observer before workers start.
func (s *Service) SetHeartbeatReceiver(snapshot func() HeartbeatReceiverSnapshot) {
	s.heartbeatReceiver = snapshot
}

const receiverUnknown = "Center 接收证据不足，原因待确认。"

func (s *Service) heartbeatReceiverNote(start *time.Time, now time.Time) string {
	if s.heartbeatReceiver == nil || start == nil || start.IsZero() || !start.Before(now) {
		return receiverUnknown
	}
	r := s.heartbeatReceiver()
	if r.Status != "healthy" && r.Status != "unhealthy" {
		return receiverUnknown
	}
	if r.CheckedAt == nil || r.CheckedAt.After(now) || now.Sub(*r.CheckedAt) > 15*time.Second {
		return receiverUnknown
	}
	// LastFault survives a successful check. A pending failure, in contrast,
	// can already be visible before the next committed check.
	if r.LastFault != "" && (r.LastFaultAt == nil || r.LastFaultAt.IsZero()) {
		return receiverUnknown
	}
	continuous := r.Status == "healthy" && r.HealthySince != nil && !r.HealthySince.IsZero() && !r.HealthySince.After(*r.CheckedAt)
	if r.LastFaultAt != nil && r.LastFaultAt.After(*start) {
		if r.LastFaultAt.After(now) {
			return receiverUnknown
		}
		switch r.LastFault {
		case "sync_rate_limited", "sync_capacity_exhausted", "sync_internal_error", "sync_persistence_failure":
			if continuous && r.HealthySince.After(*r.LastFaultAt) {
				return "同期 Center 曾出现接收异常，接收检查已恢复。"
			}
			return "同期 Center 曾出现接收异常，原因待确认。"
		default:
			return receiverUnknown
		}
	}
	if continuous && !r.HealthySince.After(*start) {
		return "同期 Center 接收检查正常，请检查该 Agent 及网络。"
	}
	return receiverUnknown
}

// Annotate only freshly evaluated missing intervals. A retained incident may
// still be waiting for recovery receipts and must keep its previous summary.
func (s *Service) describeHeartbeatLoss(result EvaluationResult, start *time.Time, now time.Time) EvaluationResult {
	summary := result.Current.SourceSummary + "。" + s.heartbeatReceiverNote(start, now)
	result.Current.SourceSummary = summary
	if result.Event != nil {
		result.Event.Summary = summary
	}
	if result.Notification != nil {
		result.Notification.Summary = summary
	}
	return result
}

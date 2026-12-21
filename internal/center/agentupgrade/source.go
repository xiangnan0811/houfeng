package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"houfeng/internal/center/releasecache"
	au "houfeng/internal/contracts/agentupgrade"
)

// PolicyView describes a scope's saved policy and its currently effective value.
type PolicyView struct {
	Revision       int64              `json:"revision"`
	Policy         *au.ReleaseSource  `json:"policy"`
	Effective      au.ReleaseSource   `json:"effective"`
	Capability     string             `json:"capability"`
	ObservedSource string             `json:"observed_source"`
	ObservedAt     *time.Time         `json:"observed_at"`
	Cache          releasecache.Stats `json:"cache"`
	History        []PolicyChange     `json:"history"`
}

type PolicyChange struct {
	Revision int64             `json:"revision"`
	Actor    string            `json:"actor"`
	At       time.Time         `json:"at"`
	Policy   *au.ReleaseSource `json:"policy"`
}

type sourceEvent struct {
	revision int64
	policy   *au.ReleaseSource
}

func validSourceInstance(instance string) bool {
	return len(instance) <= 256 && strings.TrimSpace(instance) == instance
}

// sourceEvents reads all selected scopes in one statement, including the global scope.
func sourceEvents(ctx context.Context, q queryer, instances []string) (map[string]sourceEvent, error) {
	rows, err := q.Query(ctx, `select distinct on (instance_id) instance_id,id,details->'policy' from agent_upgrade_audit where action='source_policy' and (instance_id='' or instance_id=any($1)) order by instance_id,id desc`, instances)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make(map[string]sourceEvent)
	for rows.Next() {
		var id string
		var event sourceEvent
		var raw []byte
		if err = rows.Scan(&id, &event.revision, &raw); err != nil {
			return nil, err
		}
		if string(raw) != "null" && len(raw) != 0 {
			var policy au.ReleaseSource
			if err = json.Unmarshal(raw, &policy); err != nil {
				return nil, err
			}
			event.policy = &policy
		}
		events[id] = event
	}
	return events, rows.Err()
}

func effectiveSource(events map[string]sourceEvent, instance string) *au.ReleaseSource {
	if instance != "" && events[instance].policy != nil {
		return events[instance].policy
	}
	if events[""].policy != nil {
		return events[""].policy
	}
	if instance != "" && events[instance].revision != 0 {
		return &au.ReleaseSource{Mode: "direct"}
	}
	return nil
}

func sourceRevision(events map[string]sourceEvent, instance string) int64 {
	revision := events[instance].revision
	if events[""].revision > revision {
		revision = events[""].revision
	}
	return revision
}

func (s *Service) SourcePolicy(ctx context.Context, instance string) (PolicyView, error) {
	if !s.enabled() {
		return PolicyView{}, ErrUnavailable
	}
	if !validSourceInstance(instance) {
		return PolicyView{}, ErrInvalid
	}
	view, err := s.sourcePolicy(ctx, s.db, instance)
	if err == nil && s.cache != nil {
		view.Cache = s.cache.Stats()
	}
	return view, err
}

func (s *Service) sourcePolicy(ctx context.Context, q queryer, instance string) (PolicyView, error) {
	view := PolicyView{Effective: au.ReleaseSource{Mode: "direct"}, Capability: "unknown", History: []PolicyChange{}}
	if instance != "" {
		var exists bool
		if err := q.QueryRow(ctx, `select exists(select 1 from monitoring_instances where monitoring_instance_id=$1)`, instance).Scan(&exists); err != nil {
			return PolicyView{}, err
		}
		if !exists {
			return PolicyView{}, ErrNotFound
		}
	}
	events, err := sourceEvents(ctx, q, []string{instance})
	if err != nil {
		return PolicyView{}, err
	}
	view.Revision, view.Policy = sourceRevision(events, instance), events[instance].policy
	if policy := effectiveSource(events, instance); policy != nil {
		view.Effective = *policy
	}
	rows, err := q.Query(ctx, `select id,actor,created_at,details->'policy' from agent_upgrade_audit where action='source_policy' and instance_id=$1 order by id desc limit 10`, instance)
	if err != nil {
		return PolicyView{}, err
	}
	for rows.Next() {
		var change PolicyChange
		var raw []byte
		if err = rows.Scan(&change.Revision, &change.Actor, &change.At, &raw); err != nil {
			rows.Close()
			return PolicyView{}, err
		}
		if len(raw) != 0 && string(raw) != "null" {
			var policy au.ReleaseSource
			if err = json.Unmarshal(raw, &policy); err != nil {
				rows.Close()
				return PolicyView{}, err
			}
			change.Policy = &policy
		}
		view.History = append(view.History, change)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return PolicyView{}, err
	}
	if instance == "" {
		return view, nil
	}

	var key, session, reportSession, producer string
	var seq int64
	var liveAt, reportAt *time.Time
	var raw []byte
	err = q.QueryRow(ctx, `select coalesce(h.public_key,''),coalesce(s.session_id,''),coalesce(h.last_session_id,''),coalesce(h.last_producer_id,''),coalesce(h.last_live_sequence,0),mi.last_trusted_online_at,h.last_report_at,h.last_report from monitoring_instances mi left join agent_upgrade_hosts h on h.instance_id=mi.monitoring_instance_id left join monitoring_agent_sessions s on s.monitoring_instance_id=mi.monitoring_instance_id and s.capability='full' and s.ended_at is null where mi.monitoring_instance_id=$1`, instance).Scan(&key, &session, &reportSession, &producer, &seq, &liveAt, &reportAt, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return PolicyView{}, ErrNotFound
	}
	if err != nil {
		return PolicyView{}, err
	}
	pub, decodeErr := base64.RawURLEncoding.DecodeString(key)
	var report au.SignedHostReport
	if session == "" || session != reportSession || producer == "" || seq <= 0 || decodeErr != nil || len(pub) != ed25519.PublicKeySize || json.Unmarshal(raw, &report) != nil || report.Body.PublicKey != key || report.Body.Challenge != au.LiveChallenge(session, producer, seq) || !au.VerifyHostReport(ed25519.PublicKey(pub), report) {
		return view, nil
	}
	if liveAt != nil && reportAt != nil && s.now().Sub(*liveAt) <= 5*time.Minute && s.now().Sub(*reportAt) <= 5*time.Minute {
		view.Capability = "direct_only"
		if report.Body.UpdaterRevision >= au.SourceUpdaterRevision {
			view.Capability = "supported"
		}
	}
	var observedRaw []byte
	var observedAt time.Time
	err = q.QueryRow(ctx, `select details,created_at from agent_upgrade_audit where instance_id=$1 and action='source_observed' order by id desc limit 1`, instance).Scan(&observedRaw, &observedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return PolicyView{}, err
	}
	var observed struct {
		Report   au.SignedHostReport `json:"report"`
		Session  string              `json:"session"`
		Producer string              `json:"producer"`
		Sequence int64               `json:"sequence"`
	}
	if json.Unmarshal(observedRaw, &observed) != nil || observed.Session != session || observed.Producer != producer || observed.Sequence <= 0 || observed.Sequence > seq || observed.Report.Body.PublicKey != key || observed.Report.Body.Challenge != au.LiveChallenge(session, producer, observed.Sequence) || observed.Report.Body.State != "ready" || !au.VerifyHostReport(ed25519.PublicKey(pub), observed.Report) {
		return view, nil
	}
	switch observed.Report.Body.Reason {
	case "source:center", "source:direct", "source:proxy", "source:local":
		view.ObservedSource = strings.TrimPrefix(observed.Report.Body.Reason, "source:")
		view.ObservedAt = &observedAt
	}
	return view, nil
}

func (s *Service) SaveSourcePolicy(ctx context.Context, instance, actor string, revision int64, policy *au.ReleaseSource) (PolicyView, error) {
	if !s.enabled() {
		return PolicyView{}, ErrUnavailable
	}
	if !validSourceInstance(instance) || strings.TrimSpace(actor) == "" || len(actor) > 256 || revision < 0 || (instance == "" && policy == nil) {
		return PolicyView{}, ErrInvalid
	}
	if policy != nil {
		if policy.Mode == "" {
			return PolicyView{}, ErrInvalid
		}
		normalized, err := policy.Normalize()
		if err != nil {
			return PolicyView{}, ErrInvalid
		}
		policy = &normalized
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return PolicyView{}, err
	}
	defer tx.Rollback(ctx)
	if err = graphLock(ctx, tx); err != nil {
		return PolicyView{}, err
	}
	if err = sourcePolicyLock(ctx, tx); err != nil {
		return PolicyView{}, err
	}
	if instance != "" {
		var id string
		if err = tx.QueryRow(ctx, `select monitoring_instance_id from monitoring_instances where monitoring_instance_id=$1 for no key update`, instance).Scan(&id); errors.Is(err, pgx.ErrNoRows) {
			return PolicyView{}, ErrNotFound
		} else if err != nil {
			return PolicyView{}, err
		}
	}
	events, err := sourceEvents(ctx, tx, []string{instance})
	if err != nil {
		return PolicyView{}, err
	}
	if sourceRevision(events, instance) != revision {
		return PolicyView{}, ErrConflict
	}
	details, err := json.Marshal(struct {
		Policy *au.ReleaseSource `json:"policy"`
	}{policy})
	if err != nil {
		return PolicyView{}, err
	}
	if _, err = tx.Exec(ctx, `insert into agent_upgrade_audit(batch_id,instance_id,actor,action,details,created_at) values('',$1,$2,'source_policy',$3,$4)`, instance, actor, details, s.now()); err != nil {
		return PolicyView{}, err
	}
	view, err := s.sourcePolicy(ctx, tx, instance)
	if err != nil {
		return PolicyView{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PolicyView{}, err
	}
	if s.cache != nil {
		view.Cache = s.cache.Stats()
	}
	return view, nil
}

func sourcePolicyLock(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('agent-upgrade-source-policy',0))`)
	return err
}

// AttemptSource authenticates a host against a frozen, authorized attempt.
func (s *Service) AttemptSource(ctx context.Context, request au.SourceRequest) (au.SourceResponse, error) {
	if !s.enabled() {
		return au.SourceResponse{}, ErrUnavailable
	}
	b, proof := request.Binding, request.Proof
	key, err := base64.RawURLEncoding.DecodeString(proof.Body.PublicKey)
	if b.InstanceID == "" || !validSourceInstance(b.InstanceID) || b.SessionID == "" || b.ProducerID == "" || proof.Body.AttemptID == "" || proof.Body.UpdaterRevision < au.SourceUpdaterRevision || proof.Body.Challenge != au.SourceChallenge(b, proof.Body.AttemptID) || err != nil || len(key) != ed25519.PublicKeySize || !au.VerifyHostReport(ed25519.PublicKey(key), proof) {
		return au.SourceResponse{}, ErrGrant
	}
	var snapshotRaw []byte
	err = s.db.QueryRow(ctx, `select t.snapshot from agent_upgrade_targets t join agent_upgrade_batches batch on batch.batch_id=t.batch_id join agent_upgrade_attempts a on a.attempt_id=t.attempt_id and a.target_id=t.target_id join monitoring_instances mi on mi.monitoring_instance_id=t.instance_id join vps_assets v on v.vps_id=mi.vps_id join monitoring_agent_sessions session on session.monitoring_instance_id=mi.monitoring_instance_id and session.capability='full' and session.ended_at is null join agent_upgrade_hosts h on h.instance_id=mi.monitoring_instance_id where t.instance_id=$1 and t.attempt_id=$2 and ((t.state='authorized' and batch.state='running' and a.state='offered') or (t.state='issued' and a.state='issued' and a.permit is not null and a.permit_expires_at>$6)) and a.instance_id=$1 and a.session_id=$3 and a.producer_id=$4 and session.session_id=$3 and h.last_session_id=$3 and h.last_producer_id=$4 and h.public_key=$5 and t.host_public_key=$5 and mi.lifecycle_status='已接入' and mi.binding_status='已绑定' and mi.monitoring_status<>'暂停' and v.lifecycle_status='active'`, b.InstanceID, proof.Body.AttemptID, b.SessionID, b.ProducerID, proof.Body.PublicKey, s.now()).Scan(&snapshotRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return au.SourceResponse{}, ErrConflict
	}
	if err != nil {
		return au.SourceResponse{}, err
	}
	var snapshot targetSnapshot
	if err = json.Unmarshal(snapshotRaw, &snapshot); err != nil {
		return au.SourceResponse{}, err
	}
	if snapshot.HostPublicKey != proof.Body.PublicKey || snapshot.SessionID != b.SessionID {
		return au.SourceResponse{}, ErrConflict
	}
	return au.SourceResponse{Source: snapshot.ReleaseSource}, nil
}

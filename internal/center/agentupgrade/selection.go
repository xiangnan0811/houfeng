package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"houfeng/internal/center/ids"
	au "houfeng/internal/contracts/agentupgrade"
)

type queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

type targetSnapshot struct {
	Target        Target            `json:"target"`
	IsRollback    bool              `json:"is_rollback,omitempty"`
	VPSID         string            `json:"vps_id"`
	HostPublicKey string            `json:"host_public_key"`
	SessionID     string            `json:"session_id"`
	SourceDigest  string            `json:"source_digest"`
	ReleaseSource *au.ReleaseSource `json:"release_source,omitempty"`
}

func normalizeSelection(in Selection) (Selection, error) {
	in.Version = strings.TrimSpace(in.Version)
	if in.Version == "" || len(in.InstanceIDs) == 0 || len(in.InstanceIDs) > 500 || len(in.CanaryIDs) > 500 || in.WaveSize < 0 || in.WaveSize > 500 {
		return Selection{}, ErrInvalid
	}
	in.InstanceIDs = append([]string(nil), in.InstanceIDs...)
	in.CanaryIDs = append([]string(nil), in.CanaryIDs...)
	sort.Strings(in.InstanceIDs)
	sort.Strings(in.CanaryIDs)
	for i, id := range in.InstanceIDs {
		if strings.TrimSpace(id) != id || id == "" || len(id) > 256 || (i > 0 && id == in.InstanceIDs[i-1]) {
			return Selection{}, ErrInvalid
		}
	}
	if len(in.CanaryIDs) == 0 {
		in.CanaryIDs = []string{in.InstanceIDs[0]}
	}
	for i, id := range in.CanaryIDs {
		j := sort.SearchStrings(in.InstanceIDs, id)
		if j == len(in.InstanceIDs) || in.InstanceIDs[j] != id || (i > 0 && id == in.CanaryIDs[i-1]) {
			return Selection{}, ErrInvalid
		}
	}
	if in.WaveSize == 0 {
		in.WaveSize = 1
	}
	return in, nil
}

func hashJSON(value any) (string, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Service) Preview(ctx context.Context, input Selection) (Preview, error) {
	selection, err := normalizeSelection(input)
	if err != nil {
		return Preview{}, err
	}
	release, err := s.Release(ctx, selection.Version)
	if err != nil {
		return Preview{}, err
	}
	preview, _, err := s.preview(ctx, s.db, selection, release)
	return preview, err
}

func (s *Service) preview(ctx context.Context, q queryer, input Selection, release au.Release) (Preview, []targetSnapshot, error) {
	p := Preview{Version: release.Version, CanaryIDs: input.CanaryIDs, WaveSize: input.WaveSize, Targets: make([]Target, 0, len(input.InstanceIDs))}
	events, err := sourceEvents(ctx, q, input.InstanceIDs)
	if err != nil {
		return Preview{}, nil, err
	}
	snapshots := make([]targetSnapshot, 0, len(input.InstanceIDs))
	others := 0
	for _, id := range input.InstanceIDs {
		t := Target{InstanceID: id}
		var lifecycle, monitoring, binding, vpsState string
		var publicKey string
		var fullSession, reportSession, reportProducer string
		var reportSequence int64
		var reportBytes []byte
		var reportAt, liveAt *time.Time
		err := q.QueryRow(ctx, `select mi.display_name,mi.vps_id,mi.lifecycle_status,mi.monitoring_status,mi.binding_status,v.lifecycle_status,mi.last_trusted_online_at,coalesce(h.public_key,''),h.last_report,h.last_report_at,coalesce(s.session_id,''),coalesce(h.last_session_id,''),coalesce(h.last_producer_id,''),coalesce(h.last_live_sequence,0) from monitoring_instances mi join vps_assets v on v.vps_id=mi.vps_id left join agent_upgrade_hosts h on h.instance_id=mi.monitoring_instance_id left join monitoring_agent_sessions s on s.monitoring_instance_id=mi.monitoring_instance_id and s.capability='full' and s.ended_at is null where mi.monitoring_instance_id=$1`, id).Scan(&t.Name, &t.VPSID, &lifecycle, &monitoring, &binding, &vpsState, &liveAt, &publicKey, &reportBytes, &reportAt, &fullSession, &reportSession, &reportProducer, &reportSequence)
		if errors.Is(err, pgx.ErrNoRows) {
			t.Reason = "instance_not_found"
		} else if err != nil {
			return Preview{}, nil, err
		} else {
			t.HostPublicKey = publicKey
			var signed au.SignedHostReport
			if len(reportBytes) != 0 {
				if err := json.Unmarshal(reportBytes, &signed); err != nil {
					return Preview{}, nil, fmt.Errorf("decode host report: %w", err)
				}
			}
			r := signed.Body
			t.CurrentVersion, t.Arch, t.RollbackVersion, t.SourceDigest = r.Version, r.Arch, r.Version, r.Digest
			key, _ := base64.RawURLEncoding.DecodeString(publicKey)
			asset, ok := release.Assets[r.Arch]
			if ok {
				t.TargetDigest = asset.SHA256
			}
			switch {
			case lifecycle != "已接入" || monitoring == "暂停" || binding != "已绑定" || vpsState != "active":
				t.Reason = "instance_ineligible"
			case publicKey == "":
				t.Reason = "host_key_missing"
			case liveAt == nil || reportAt == nil || s.now().Sub(*liveAt) > 5*time.Minute || s.now().Sub(*reportAt) > 5*time.Minute:
				t.Reason = "host_offline"
			case fullSession == "" || fullSession != reportSession || reportProducer == "" || reportSequence <= 0 || r.Challenge != au.LiveChallenge(reportSession, reportProducer, reportSequence) || r.PublicKey != publicKey || len(key) != ed25519.PublicKeySize || !au.VerifyHostReport(ed25519.PublicKey(key), signed):
				t.Reason = "host_report_invalid"
			case !au.ValidVersion(r.Version) || !au.ValidDigest(r.Digest):
				t.Reason = "invalid_host_identity"
			case release.Revision != au.SyncRevision || release.QueueFormat != au.QueueFormat || release.Compatibility != au.Compatibility:
				t.Reason = "release_incompatible"
			case r.State != "idle" && r.State != "committed" && r.State != "rolled_back" && r.State != "rejected" && r.State != "not_started":
				t.Reason = "host_busy"
			case !ok || asset.SHA256 == "" || asset.Size <= 0:
				t.Reason = "unsupported_architecture"
			case r.UpdaterRevision < release.MinUpdater:
				t.Reason = "updater_incompatible"
			case effectiveSource(events, id) != nil && effectiveSource(events, id).Mode != "direct" && r.UpdaterRevision < au.SourceUpdaterRevision:
				t.Reason = "release_source_unsupported"
			case au.CompareVersions(release.Version, r.Version) < 0:
				t.Reason = "release_incompatible"
			case release.Version == r.Version && r.Digest == asset.SHA256:
				t.Reason = "already_installed"
			case release.Version == r.Version:
				t.Reason = "release_incompatible"
			default:
				t.Eligible = true
			}
			var busy bool
			if err := q.QueryRow(ctx, `select exists(select 1 from agent_upgrade_targets where vps_id=$1 and state in ('pending','authorized','issued','installed','uncertain'))`, t.VPSID).Scan(&busy); err != nil {
				return Preview{}, nil, err
			}
			if busy {
				t.Eligible = false
				t.Reason = "upgrade_in_progress"
			}
		}
		j := sort.SearchStrings(input.CanaryIDs, id)
		if j < len(input.CanaryIDs) && input.CanaryIDs[j] == id {
			t.Wave = 1
		} else {
			t.Wave = 2 + others/input.WaveSize
			others++
		}
		p.Targets = append(p.Targets, t)
		snapshots = append(snapshots, targetSnapshot{Target: t, VPSID: t.VPSID, HostPublicKey: t.HostPublicKey, SourceDigest: t.SourceDigest, SessionID: fullSession, ReleaseSource: effectiveSource(events, id)})
	}
	digest, err := hashJSON(struct {
		Selection Selection        `json:"selection"`
		Release   au.Release       `json:"release"`
		Targets   []targetSnapshot `json:"targets"`
	}{input, release, snapshots})
	if err != nil {
		return Preview{}, nil, err
	}
	p.Digest = digest
	return p, snapshots, nil
}

func graphLock(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `select public.source_application_admit()`); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `select pg_advisory_xact_lock_shared(1213154899,1)`)
	return err
}

func (s *Service) Create(ctx context.Context, input CreateInput, key, actor string) (Batch, error) {
	if !s.enabled() {
		return Batch{}, ErrUnavailable
	}
	selection, err := normalizeSelection(input.Selection)
	if err != nil {
		return Batch{}, err
	}
	if strings.TrimSpace(key) != key || key == "" || len(key) > 200 || input.PreviewDigest == "" || actor == "" {
		return Batch{}, ErrInvalid
	}
	requestDigest, err := hashJSON(struct {
		Selection     Selection
		PreviewDigest string
	}{selection, input.PreviewDigest})
	if err != nil {
		return Batch{}, err
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1,0))`, "agent-upgrade-create:"+key); err != nil {
		return Batch{}, err
	}
	var existing, oldDigest string
	err = tx.QueryRow(ctx, `select batch_id,request_digest from agent_upgrade_batches where idempotency_key=$1`, key).Scan(&existing, &oldDigest)
	if err == nil {
		if oldDigest != requestDigest {
			return Batch{}, ErrConflict
		}
		result, err := s.readHydrated(ctx, tx, existing)
		if err != nil {
			return Batch{}, err
		}
		if err = tx.Commit(ctx); err != nil {
			return Batch{}, err
		}
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, err
	}
	// Fetch and authenticate before taking graph and instance locks.
	release, err := s.Release(ctx, selection.Version)
	if err != nil {
		return Batch{}, err
	}
	if err = graphLock(ctx, tx); err != nil {
		return Batch{}, err
	}
	if err = sourcePolicyLock(ctx, tx); err != nil {
		return Batch{}, err
	}
	for _, id := range selection.InstanceIDs {
		var locked string
		if err = tx.QueryRow(ctx, `select monitoring_instance_id from monitoring_instances where monitoring_instance_id=$1 for no key update`, id).Scan(&locked); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Batch{}, ErrConflict
			}
			return Batch{}, err
		}
	}
	for _, id := range selection.InstanceIDs {
		var sessionID string
		if err = tx.QueryRow(ctx, `select session_id from monitoring_agent_sessions where monitoring_instance_id=$1 and capability='full' and ended_at is null for no key update`, id).Scan(&sessionID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Batch{}, ErrConflict
			}
			return Batch{}, err
		}
	}
	preview, snapshots, err := s.preview(ctx, tx, selection, release)
	if err != nil {
		return Batch{}, err
	}
	if preview.Digest != input.PreviewDigest {
		return Batch{}, ErrConflict
	}
	for _, t := range preview.Targets {
		if !t.Eligible {
			return Batch{}, ErrConflict
		}
	}
	id, err := ids.New("upb")
	if err != nil {
		return Batch{}, err
	}
	now := s.now()
	releaseJSON, err := json.Marshal(release)
	if err != nil {
		return Batch{}, err
	}
	_, err = tx.Exec(ctx, `insert into agent_upgrade_batches(batch_id,idempotency_key,request_digest,preview_digest,release,state,created_by,created_at,updated_at,canary_count,wave_size,revision,wave) values($1,$2,$3,$4,$5,'running',$6,$7,$7,$8,$9,1,1)`, id, key, requestDigest, preview.Digest, releaseJSON, actor, now, len(selection.CanaryIDs), selection.WaveSize)
	if err != nil {
		return Batch{}, err
	}
	for _, snapshot := range snapshots {
		targetID, e := ids.New("upt")
		if e != nil {
			return Batch{}, e
		}
		body, e := json.Marshal(snapshot)
		if e != nil {
			return Batch{}, e
		}
		state := "pending"
		if snapshot.Target.Wave == 1 {
			state = "authorized"
		}
		_, e = tx.Exec(ctx, `insert into agent_upgrade_targets(target_id,batch_id,instance_id,vps_id,host_public_key,wave,state,created_at,updated_at,snapshot) values($1,$2,$3,$4,$5,$6,$7,$8,$8,$9)`, targetID, id, snapshot.Target.InstanceID, snapshot.VPSID, snapshot.HostPublicKey, snapshot.Target.Wave, state, now, body)
		if e != nil {
			var pe *pgconn.PgError
			if errors.As(e, &pe) && pe.Code == "23505" {
				return Batch{}, ErrConflict
			}
			return Batch{}, e
		}
	}
	if err = addAudit(ctx, tx, id, "", actor, "create", "", now); err != nil {
		return Batch{}, err
	}
	result, err := s.readHydrated(ctx, tx, id)
	if err != nil {
		return Batch{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Batch{}, err
	}
	return result, nil
}

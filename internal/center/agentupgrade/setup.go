package agentupgrade

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	au "houfeng/internal/contracts/agentupgrade"
)

var ErrGrant = errors.New("invalid upgrade setup grant")

const setupTTL = 30 * time.Minute

type setupGrant struct {
	Instance   string    `json:"i"`
	Actor      string    `json:"a"`
	Expires    time.Time `json:"e"`
	Issued     time.Time `json:"n,omitempty"`
	Issuance   string    `json:"t,omitempty"`
	Session    string    `json:"s,omitempty"`
	Producer   string    `json:"p,omitempty"`
	Previous   string    `json:"k,omitempty"`
	Generation int64     `json:"g,omitempty"`
}

func (s *Service) grantCipher() (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, s.key.Seed(), nil, "houfeng/agent-upgrade/setup-grant/v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (s *Service) signGrant(g setupGrant) (string, error) {
	aead, err := s.grantCipher()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	body, err := json.Marshal(g)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, body, nil)), nil
}

func (s *Service) parseGrant(raw string) (setupGrant, error) {
	var g setupGrant
	if len(raw) > 4096 || len(s.key) != ed25519.PrivateKeySize {
		return g, ErrGrant
	}
	aead, err := s.grantCipher()
	if err != nil {
		return g, ErrGrant
	}
	encoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(encoded) < aead.NonceSize() {
		return g, ErrGrant
	}
	body, err := aead.Open(nil, encoded[:aead.NonceSize()], encoded[aead.NonceSize():], nil)
	if err != nil || json.Unmarshal(body, &g) != nil || g.Instance == "" || g.Actor == "" || !s.now().Before(g.Expires) {
		return setupGrant{}, ErrGrant
	}
	return g, nil
}

// EnrollmentGrant binds the exact issuance and the current host pin.
func (s *Service) EnrollmentGrant(ctx context.Context, instance, actor string, issued time.Time, issuance string) (string, time.Time, error) {
	if !s.enabled() {
		return "", time.Time{}, ErrUnavailable
	}
	if actor == "" || issuance == "" {
		return "", time.Time{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback(ctx)
	if err = graphLock(ctx, tx); err != nil {
		return "", time.Time{}, err
	}
	var actual time.Time
	var old, actualIssuance string
	var generation int64
	err = tx.QueryRow(ctx, `select enrollment_token_issued_at,coalesce(enrollment_token_hash,''),coalesce((select public_key from agent_upgrade_hosts where instance_id=mi.monitoring_instance_id),''),coalesce((select max(id) from agent_upgrade_audit where instance_id=mi.monitoring_instance_id and action in ('register_host','restore_cancel_grants')),0) from monitoring_instances mi where monitoring_instance_id=$1 for no key update`, instance).Scan(&actual, &actualIssuance, &old, &generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if !actual.Equal(issued) || actualIssuance != issuance {
		return "", time.Time{}, ErrConflict
	}
	expires := s.now().Add(setupTTL)
	grant, err := s.signGrant(setupGrant{Instance: instance, Actor: actor, Issued: issued, Issuance: issuance, Previous: old, Generation: generation, Expires: expires})
	if err != nil {
		return "", time.Time{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", time.Time{}, err
	}
	return grant, expires, nil
}

// RetrofitGrant captures the current full session, producer, pin and a recent accepted version.
func (s *Service) RetrofitGrant(ctx context.Context, instance, actor string) (string, time.Time, string, au.LocalAuthority, error) {
	if !s.enabled() {
		return "", time.Time{}, "", au.LocalAuthority{}, ErrUnavailable
	}
	if actor == "" {
		return "", time.Time{}, "", au.LocalAuthority{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	defer tx.Rollback(ctx)
	if err = graphLock(ctx, tx); err != nil {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	var life, binding, monitoring, vps, fingerprint string
	var live *time.Time
	err = tx.QueryRow(ctx, `select mi.lifecycle_status,mi.binding_status,mi.monitoring_status,v.lifecycle_status,coalesce(mi.binding_fingerprint,''),mi.last_trusted_online_at from monitoring_instances mi join vps_assets v on v.vps_id=mi.vps_id where mi.monitoring_instance_id=$1 for no key update of mi`, instance).Scan(&life, &binding, &monitoring, &vps, &fingerprint, &live)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, "", au.LocalAuthority{}, ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	if life != "已接入" || binding != "已绑定" || monitoring == "暂停" || vps != "active" || live == nil || s.now().Sub(*live) > 5*time.Minute {
		return "", time.Time{}, "", au.LocalAuthority{}, ErrConflict
	}
	var session, producer, version, old string
	var started time.Time
	err = tx.QueryRow(ctx, `select s.session_id,s.started_at,r.producer_id::text from monitoring_agent_sessions s join agent_replay_states r on r.session_id=s.session_id where s.monitoring_instance_id=$1 and s.capability='full' and s.ended_at is null and r.live_sequence_high>0 for no key update of s,r`, instance).Scan(&session, &started, &producer)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, "", au.LocalAuthority{}, ErrConflict
	}
	if err != nil {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	err = tx.QueryRow(ctx, `select agent_version from monitoring_instance_heartbeats where monitoring_instance_id=$1 and fingerprint=$2 and not is_backfilled and received_at >= $3 and received_at >= $4 order by received_at desc,id desc limit 1`, instance, fingerprint, started, s.now().Add(-5*time.Minute)).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, "", au.LocalAuthority{}, ErrConflict
	}
	if err != nil {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	if !au.ValidVersion(version) {
		return "", time.Time{}, "", au.LocalAuthority{}, ErrConflict
	}
	err = tx.QueryRow(ctx, `select public_key from agent_upgrade_hosts where instance_id=$1 for update`, instance).Scan(&old)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	var generation int64
	if err = tx.QueryRow(ctx, `select coalesce(max(id),0) from agent_upgrade_audit where instance_id=$1 and action in ('register_host','restore_cancel_grants')`, instance).Scan(&generation); err != nil {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	expires := s.now().Add(setupTTL)
	grant, err := s.signGrant(setupGrant{Instance: instance, Actor: actor, Session: session, Producer: producer, Previous: old, Generation: generation, Expires: expires})
	if err != nil {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", time.Time{}, "", au.LocalAuthority{}, err
	}
	return grant, expires, version, au.LocalAuthority{InstanceID: instance, SessionID: session, ProducerID: producer}, nil
}

// ClaimSetup authenticates the grant and proof before taking the graph and host locks.
func (s *Service) ClaimSetup(ctx context.Context, raw string, binding au.LocalAuthority, token string, proof au.SignedHostReport) error {
	if !s.enabled() {
		return ErrUnavailable
	}
	g, err := s.parseGrant(raw)
	if err != nil {
		return err
	}
	key, err := base64.RawURLEncoding.DecodeString(proof.Body.PublicKey)
	digest := sha256.Sum256([]byte(raw + "\n" + binding.InstanceID + "\n" + binding.SessionID + "\n" + binding.ProducerID))
	if binding.InstanceID != g.Instance || binding.SessionID == "" || binding.ProducerID == "" || token == "" || err != nil || len(key) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(key) != proof.Body.PublicKey || proof.Body.Challenge != "houfeng-upgrade-setup:"+hex.EncodeToString(digest[:]) || !au.VerifyHostReport(ed25519.PublicKey(key), proof) {
		return ErrGrant
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = graphLock(ctx, tx); err != nil {
		return err
	}
	var life, bindingStatus, monitoring, vps, vpsID, issuance string
	var issued, consumed *time.Time
	err = tx.QueryRow(ctx, `select mi.lifecycle_status,mi.binding_status,mi.monitoring_status,v.lifecycle_status,mi.vps_id,mi.enrollment_token_issued_at,mi.enrollment_token_consumed_at,coalesce(mi.enrollment_token_hash,'') from monitoring_instances mi join vps_assets v on v.vps_id=mi.vps_id where mi.monitoring_instance_id=$1 for no key update of mi`, g.Instance).Scan(&life, &bindingStatus, &monitoring, &vps, &vpsID, &issued, &consumed, &issuance)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if life != "已接入" || bindingStatus != "已绑定" || monitoring == "暂停" || vps != "active" {
		return ErrConflict
	}
	var session, tokenHash string
	var started time.Time
	err = tx.QueryRow(ctx, `select session_id,started_at,token_hash from monitoring_agent_sessions where monitoring_instance_id=$1 and capability='full' and ended_at is null for no key update`, g.Instance).Scan(&session, &started, &tokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if session != binding.SessionID || s.verifySyncToken == nil || !s.verifySyncToken(tokenHash, token) {
		return ErrGrant
	}
	var producer string
	err = tx.QueryRow(ctx, `select producer_id::text from agent_replay_states where session_id=$1 and live_sequence_high>0 for no key update`, session).Scan(&producer)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if producer != binding.ProducerID {
		return ErrConflict
	}
	if !g.Issued.IsZero() {
		if issued == nil || !issued.Equal(g.Issued) || g.Issuance == "" || issuance != g.Issuance || consumed == nil || !started.Equal(*consumed) {
			return ErrConflict
		}
	} else if session != g.Session || producer != g.Producer {
		return ErrConflict
	}
	var old string
	err = tx.QueryRow(ctx, `select public_key from agent_upgrade_hosts where instance_id=$1 for update`, g.Instance).Scan(&old)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if old == proof.Body.PublicKey {
		var cancelled bool
		if err = tx.QueryRow(ctx, `select exists(select 1 from agent_upgrade_audit where instance_id=$1 and action='restore_cancel_grants' and id>$2)`, g.Instance, g.Generation).Scan(&cancelled); err != nil {
			return err
		}
		if cancelled {
			return ErrConflict
		}
		return tx.Commit(ctx)
	}
	var generation int64
	if err = tx.QueryRow(ctx, `select coalesce(max(id),0) from agent_upgrade_audit where instance_id=$1 and action in ('register_host','restore_cancel_grants')`, g.Instance).Scan(&generation); err != nil {
		return err
	}
	if old != g.Previous || generation != g.Generation {
		return ErrConflict
	}
	var busy bool
	if err = tx.QueryRow(ctx, `select exists(select 1 from agent_upgrade_targets where instance_id=$1 and state in ('pending','authorized','issued','installed','uncertain'))`, g.Instance).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrConflict
	}
	now := s.now()
	// The graph lock serializes lifecycle and upgrade writers. Lock the old host
	// and instance before deciding whether its identity can move to this instance.
	var predecessor, predecessorVPS, predecessorLife string
	err = tx.QueryRow(ctx, `select h.instance_id,mi.vps_id,mi.lifecycle_status from agent_upgrade_hosts h join monitoring_instances mi on mi.monitoring_instance_id=h.instance_id where h.public_key=$1 for update of h,mi`, proof.Body.PublicKey).Scan(&predecessor, &predecessorVPS, &predecessorLife)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if g.Issued.IsZero() || old != "" || g.Previous != "" || g.Generation != 0 || predecessorVPS != vpsID || predecessorLife != "已退役" {
			return ErrConflict
		}
		if err = tx.QueryRow(ctx, `select exists(select 1 from agent_upgrade_targets where vps_id=$1 and state in ('pending','authorized','issued','installed','uncertain'))`, vpsID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrConflict
		}
		_, err = tx.Exec(ctx, `update agent_upgrade_hosts set instance_id=$2,updated_at=$3,last_report=null,last_report_at=null,last_session_id='',last_producer_id='',last_live_sequence=0 where instance_id=$1`, predecessor, g.Instance, now)
		if err != nil {
			return mapConflict(err)
		}
		if err = addAudit(ctx, tx, "", predecessor, g.Actor, "transfer_host", g.Instance, now); err != nil {
			return err
		}
		if err = addAudit(ctx, tx, "", g.Instance, g.Actor, "register_host", "", now); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	_, err = tx.Exec(ctx, `insert into agent_upgrade_hosts(instance_id,public_key,created_at,updated_at) values($1,$2,$3,$3) on conflict(instance_id) do update set public_key=excluded.public_key,updated_at=excluded.updated_at,last_report=null,last_report_at=null,last_session_id='',last_producer_id='',last_live_sequence=0`, g.Instance, proof.Body.PublicKey, now)
	if err != nil {
		return mapConflict(err)
	}
	if err = addAudit(ctx, tx, "", g.Instance, g.Actor, "register_host", "", now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

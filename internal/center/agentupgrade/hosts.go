package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	au "houfeng/internal/contracts/agentupgrade"
)

type Releases struct {
	CenterPublicKey string       `json:"center_public_key"`
	Releases        []au.Release `json:"releases"`
}

func (s *Service) Releases(ctx context.Context, version string) (Releases, error) {
	if !s.enabled() {
		return Releases{}, ErrUnavailable
	}
	if version == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+s.repo+"/releases/latest", nil)
		if err != nil {
			return Releases{}, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, err := s.client.Do(req)
		if err != nil {
			return Releases{}, fmt.Errorf("%w: %v", ErrReleaseLookup, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return Releases{}, fmt.Errorf("%w: HTTP %d", ErrReleaseLookup, resp.StatusCode)
		}
		var listing struct {
			Tag        string `json:"tag_name"`
			Draft      bool   `json:"draft"`
			Prerelease bool   `json:"prerelease"`
		}
		if err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&listing); err != nil {
			return Releases{}, fmt.Errorf("%w: invalid catalog", ErrReleaseLookup)
		}
		if listing.Draft || listing.Prerelease || listing.Tag == "" {
			return Releases{}, ErrReleaseLookup
		}
		version = listing.Tag
	}
	r, err := s.Release(ctx, version)
	if err != nil {
		return Releases{}, err
	}
	return Releases{CenterPublicKey: s.PublicKey(), Releases: []au.Release{r}}, nil
}

func (s *Service) RegisterHost(ctx context.Context, instanceID, publicKey, actor string) (string, error) {
	if !s.enabled() {
		return "", ErrUnavailable
	}
	key, err := base64.RawURLEncoding.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(key) != publicKey || instanceID == "" || strings.TrimSpace(actor) == "" {
		return "", ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if err = graphLock(ctx, tx); err != nil {
		return "", err
	}
	var id, lifecycle, binding, monitoring, vpsState string
	err = tx.QueryRow(ctx, `select mi.monitoring_instance_id,mi.lifecycle_status,mi.binding_status,mi.monitoring_status,v.lifecycle_status from monitoring_instances mi join vps_assets v on v.vps_id=mi.vps_id where mi.monitoring_instance_id=$1 for no key update of mi`, instanceID).Scan(&id, &lifecycle, &binding, &monitoring, &vpsState)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if lifecycle != "已接入" || binding != "已绑定" || monitoring == "暂停" || vpsState != "active" {
		return "", ErrConflict
	}
	var sessionID string
	err = tx.QueryRow(ctx, `select session_id from monitoring_agent_sessions where monitoring_instance_id=$1 and capability='full' and ended_at is null for no key update`, id).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrConflict
	}
	if err != nil {
		return "", err
	}
	var old string
	err = tx.QueryRow(ctx, `select public_key from agent_upgrade_hosts where instance_id=$1 for update`, id).Scan(&old)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if old == publicKey {
		if err = tx.Commit(ctx); err != nil {
			return "", err
		}
		return s.PublicKey(), nil
	}
	if old != "" && old != publicKey {
		var busy bool
		if err = tx.QueryRow(ctx, `select exists(select 1 from agent_upgrade_targets where instance_id=$1 and state in ('pending','authorized','issued','installed','uncertain'))`, id).Scan(&busy); err != nil {
			return "", err
		}
		if busy {
			return "", ErrConflict
		}
	}
	now := s.now()
	_, err = tx.Exec(ctx, `insert into agent_upgrade_hosts(instance_id,public_key,created_at,updated_at) values($1,$2,$3,$3) on conflict(instance_id) do update set public_key=excluded.public_key,updated_at=excluded.updated_at,last_report=case when agent_upgrade_hosts.public_key=excluded.public_key then agent_upgrade_hosts.last_report else null end,last_report_at=case when agent_upgrade_hosts.public_key=excluded.public_key then agent_upgrade_hosts.last_report_at else null end`, id, publicKey, now)
	if err != nil {
		return "", mapConflict(err)
	}
	if old != publicKey {
		if err = addAudit(ctx, tx, "", id, actor, "register_host", "", now); err != nil {
			return "", err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return s.PublicKey(), nil
}

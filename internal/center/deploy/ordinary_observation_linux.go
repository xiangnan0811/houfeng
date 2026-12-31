//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/settings"
	"houfeng/internal/center/upgradebackup"
)

const ordinaryObservationLimit = 16 << 20

type ordinaryObservationInstance struct {
	ID          string     `json:"id"`
	Fingerprint string     `json:"fingerprint"`
	BindingAt   time.Time  `json:"binding_at"`
	LiveAt      *time.Time `json:"live_at,omitempty"`
	Managed     bool       `json:"managed"`
}

type ordinaryObservationSnapshot struct {
	Version             int                           `json:"version"`
	RequestDigest       string                        `json:"request_digest"`
	SystemID            string                        `json:"system_id"`
	DatabaseOID         uint32                        `json:"database_oid"`
	At                  time.Time                     `json:"at"`
	ActiveWindowSeconds int64                         `json:"active_window_seconds"`
	Instances           []ordinaryObservationInstance `json:"instances"`
}

type ordinaryObservationRecovery struct {
	Instances map[string]struct {
		Until       time.Time `json:"until"`
		Since       time.Time `json:"since"`
		Fingerprint string    `json:"fingerprint"`
		BindingAt   time.Time `json:"binding_at"`
	} `json:"instances"`
}

// ObserveOrdinaryUpgrade preserves the predecessor baseline and verifies the
// receiver after the controller has completed. A failed after-observation may
// be repeated without replaying the upgrade.
func ObserveOrdinaryUpgrade(ctx context.Context, requestFile string, after bool) error {
	if ctx == nil || ctx.Err() != nil {
		return errors.New("upgrade observation: context unavailable")
	}
	request, err := ordinaryReadRequestFile(requestFile)
	if err != nil {
		return errors.New("upgrade observation: invalid request")
	}
	body, err := readOrdinaryPrivateInput(requestFile, 16<<10)
	if err != nil {
		return errors.New("upgrade observation: cannot read request")
	}
	decoded, decodeErr := decodeOrdinaryUpgradeRequest(body)
	digest := ordinaryDigestHex(body)
	clear(body)
	if decodeErr != nil || decoded != request {
		return errors.New("upgrade observation: request changed")
	}
	limit := 20 * time.Second
	if after {
		limit = 50 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	baselinePath := requestFile + ".observation.json"
	baseline, exists, err := ordinaryObservationRead(baselinePath, digest)
	if err != nil {
		return err
	}
	if exists && !after {
		return nil
	}
	if after && !exists {
		return errors.New("upgrade observation: baseline missing")
	}
	if after {
		return ordinaryWithControllerLock(ctx, request.WorkingDirectory, func() error {
			root := filepath.Join(request.WorkingDirectory, "maintenance", "ordinary")
			state, err := ordinaryObserveDisposition(root)
			if err != nil || state.State != "COMMITTED_READY_FOR_RESTART" || state.OperationID != request.OperationID || !ordinaryReadyAllows(root, state, func(intent ordinaryUpgradeIntent) bool { return intent.Request == request }) {
				return errors.New("upgrade observation: request is not the current ready operation")
			}
			return ordinaryObservationRun(ctx, request, baselinePath, digest, baseline, true)
		})
	}
	return ordinaryObservationRun(ctx, request, baselinePath, digest, baseline, false)
}

func ordinaryObservationRun(ctx context.Context, request ordinaryUpgradeRequest, baselinePath, digest string, baseline ordinaryObservationSnapshot, after bool) error {
	conn, physical, err := ordinaryObservationConnect(ctx, request)
	if err != nil {
		return errors.New("upgrade observation: cannot connect to trusted database")
	}
	defer ordinaryCloseControlObserver(conn)
	if !after {
		baseline, err = ordinaryObservationCapture(ctx, conn, digest, physical)
		if err != nil {
			return errors.New("upgrade observation: cannot capture baseline")
		}
		return ordinaryObservationPublish(baselinePath, baseline)
	}
	if physical.SystemIdentifier != baseline.SystemID || physical.DatabaseOID != baseline.DatabaseOID {
		return errors.New("upgrade observation: database identity changed")
	}
	var startingBootID string
	var startedAt time.Time
	if err := conn.QueryRow(ctx, `select boot_id,clock_timestamp() from public.receiver_health where id`).Scan(&startingBootID, &startedAt); err != nil || startingBootID == "" {
		return errors.New("upgrade observation: receiver generation is unavailable")
	}
	// A full observation interval allows the receiver's five-second health
	// checks to settle and provides an opportunity for live receipts.
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("upgrade observation: %w", ctx.Err())
	case <-timer.C:
	}
	current, err := ordinaryObservationCapture(ctx, conn, digest, physical)
	if err != nil {
		return errors.New("upgrade observation: cannot read current monitoring state")
	}
	var bootID string
	var healthySince *time.Time
	var healthy bool
	if err := conn.QueryRow(ctx, `select boot_id, healthy_since, healthy and checked_at <= clock_timestamp() and checked_at >= clock_timestamp() - interval '15 seconds' and healthy_since <= checked_at from public.receiver_health where id`).Scan(&bootID, &healthySince, &healthy); err != nil || !ordinaryReceiverContinuous(startingBootID, startedAt, bootID, healthySince, healthy) {
		return errors.New("upgrade observation: receiver health or generation is unavailable or unhealthy")
	}
	var recoveryJSON []byte
	err = conn.QueryRow(ctx, `select payload from public.state_change_events where object_type='center' and object_id='heartbeat-recovery' order by created_at desc limit 1`).Scan(&recoveryJSON)
	var recovery ordinaryObservationRecovery
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return errors.New("upgrade observation: cannot read reconnect state")
	}
	if err == nil && json.Unmarshal(recoveryJSON, &recovery) != nil {
		return errors.New("upgrade observation: invalid reconnect state")
	}
	if missing := ordinaryObservationCompare(baseline, current, recovery, *healthySince); missing > 0 {
		fmt.Fprintf(os.Stderr, "upgrade observation warning: %d previously active instances now missing live heartbeats\n", missing)
	}
	if err := upgradebackup.Release(request.WorkingDirectory, request.OperationID); err != nil {
		return fmt.Errorf("upgrade observation: cannot release backup pin: %w", err)
	}
	return nil
}

func ordinaryReceiverContinuous(startBoot string, started time.Time, boot string, since *time.Time, healthy bool) bool {
	return healthy && boot == startBoot && since != nil && !since.After(started)
}

func ordinaryObservationConnect(ctx context.Context, request ordinaryUpgradeRequest) (*pgx.Conn, ordinaryPhysicalDatabase, error) {
	if fenceDockerBinary() != nil {
		return nil, ordinaryPhysicalDatabase{}, errOrdinaryUpgrade
	}
	observed, err := fenceInspect(ctx, request.DatabaseContainerID)
	if err != nil || observed.state != "running" || observed.anchor.Service != "db" || observed.anchor.Project != request.Project || observed.anchor.WorkingDirectory != request.WorkingDirectory || observed.oneOff || observed.scheduler {
		return nil, ordinaryPhysicalDatabase{}, errOrdinaryUpgrade
	}
	password, err := readOrdinaryPrivateInput(request.Secrets.Bootstrap, 64<<10)
	if err != nil {
		return nil, ordinaryPhysicalDatabase{}, errOrdinaryUpgrade
	}
	defer clear(password)
	for _, network := range observed.anchor.Networks {
		endpoint, ok := fenceDBNetwork(observed, network.ID)
		if !ok || net.ParseIP(endpoint.IP) == nil {
			continue
		}
		conn, physical, err := ordinaryOpenControlObserver(ctx, endpoint.IP, string(password), request.OperationID)
		if err == nil {
			return conn, physical, nil
		}
	}
	return nil, ordinaryPhysicalDatabase{}, errOrdinaryUpgrade
}

func ordinaryObservationCapture(ctx context.Context, conn *pgx.Conn, digest string, physical ordinaryPhysicalDatabase) (ordinaryObservationSnapshot, error) {
	s := ordinaryObservationSnapshot{Version: 1, RequestDigest: digest, SystemID: physical.SystemIdentifier, DatabaseOID: physical.DatabaseOID}
	var interval, threshold int64
	defaults := settings.FreshInstallDefaults().IncidentDefaults
	if err := conn.QueryRow(ctx, `select clock_timestamp(),
		case when settings_id is null then $1::bigint else (incident_defaults->>'heartbeat_interval_seconds')::bigint end,
		case when settings_id is null then $2::bigint else (incident_defaults->>'stale_threshold_intervals')::bigint end
		from (values (1)) as singleton(n) left join public.center_settings on settings_id='center'`,
		defaults.HeartbeatIntervalSeconds, defaults.StaleThresholdIntervals).Scan(&s.At, &interval, &threshold); err != nil || interval <= 0 || threshold <= 0 || interval > int64((1<<63-1)/int64(time.Second))/threshold {
		return s, errOrdinaryUpgrade
	}
	s.ActiveWindowSeconds = interval * threshold
	rows, err := conn.Query(ctx, `select mi.monitoring_instance_id, mi.binding_fingerprint, mi.binding_epoch_started_at,
		(select h.received_at from public.monitoring_instance_heartbeats h
		 where h.monitoring_instance_id=mi.monitoring_instance_id and not h.is_backfilled
		 and h.fingerprint=mi.binding_fingerprint and h.received_at>=mi.binding_epoch_started_at
		 order by h.received_at desc, h.id desc limit 1),
		mi.monitoring_status='启用' and mi.lifecycle_status='已接入'
		from public.monitoring_instances mi where mi.binding_status='已绑定'
		and mi.binding_epoch_started_at is not null and mi.binding_fingerprint is not null
		order by mi.monitoring_instance_id`)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ordinaryObservationInstance
		if err := rows.Scan(&item.ID, &item.Fingerprint, &item.BindingAt, &item.LiveAt, &item.Managed); err != nil {
			return s, err
		}
		s.Instances = append(s.Instances, item)
	}
	return s, rows.Err()
}

func ordinaryObservationCompare(before, after ordinaryObservationSnapshot, recovery ordinaryObservationRecovery, healthySince time.Time) int {
	current := make(map[string]ordinaryObservationInstance, len(after.Instances))
	for _, item := range after.Instances {
		current[item.ID] = item
	}
	previous := make(map[string]bool, len(before.Instances))
	missing := 0
	for _, old := range before.Instances {
		previous[old.ID] = true
		now, ok := current[old.ID]
		if !ok || old.Fingerprint != now.Fingerprint || !old.BindingAt.Equal(now.BindingAt) {
			fmt.Fprintf(os.Stderr, "upgrade observation: instance %q binding changed or removed\n", old.ID)
			continue
		}
		active := old.Managed && now.Managed && old.LiveAt != nil && !old.LiveAt.After(before.At) && before.At.Sub(*old.LiveAt) <= time.Duration(before.ActiveWindowSeconds)*time.Second
		advanced := now.LiveAt != nil && now.LiveAt.After(before.At) && now.LiveAt.After(healthySince) && (old.LiveAt == nil || now.LiveAt.After(*old.LiveAt))
		if advanced {
			fmt.Fprintf(os.Stderr, "upgrade observation: instance %q received a newer live heartbeat\n", old.ID)
			if after.At.Sub(*now.LiveAt) < time.Duration(after.ActiveWindowSeconds)*time.Second {
				continue
			}
		}
		entry, waiting := recovery.Instances[old.ID]
		waiting = waiting && entry.Fingerprint == now.Fingerprint && entry.BindingAt.Equal(now.BindingAt) && (now.LiveAt == nil || now.LiveAt.Before(entry.Since))
		if waiting && after.At.Before(entry.Until) {
			fmt.Fprintf(os.Stderr, "upgrade observation: instance %q awaiting reconnect until %s\n", old.ID, entry.Until.UTC().Format(time.RFC3339))
		} else if !advanced {
			fmt.Fprintf(os.Stderr, "upgrade observation: instance %q has no newer live receipt\n", old.ID)
		}
		if !active {
			fmt.Fprintf(os.Stderr, "upgrade observation: instance %q was offline or excluded from monitoring\n", old.ID)
			continue
		}
		start := *old.LiveAt
		if advanced {
			start = *now.LiveAt
		}
		if healthySince.After(start) {
			start = healthySince
		}
		if waiting && entry.Until.After(start) {
			start = entry.Until
		}
		deadline := start.Add(time.Duration(after.ActiveWindowSeconds) * time.Second)
		if after.At.Before(deadline) {
			continue
		}
		fmt.Fprintf(os.Stderr, "upgrade observation: instance %q newly missing live heartbeats\n", old.ID)
		missing++
	}
	for _, item := range after.Instances {
		if !previous[item.ID] {
			fmt.Fprintf(os.Stderr, "upgrade observation: instance %q appeared after upgrade\n", item.ID)
		}
	}
	return missing
}

func ordinaryObservationRead(path, digest string) (ordinaryObservationSnapshot, bool, error) {
	var snapshot ordinaryObservationSnapshot
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return snapshot, false, nil
	}
	if err != nil {
		return snapshot, false, errors.New("upgrade observation: cannot inspect baseline")
	}
	body, err := readOrdinaryPrivateInput(path, ordinaryObservationLimit)
	if err != nil || json.Unmarshal(body, &snapshot) != nil || snapshot.Version != 1 || snapshot.RequestDigest != digest || snapshot.SystemID == "" || snapshot.DatabaseOID == 0 || snapshot.At.IsZero() || snapshot.ActiveWindowSeconds <= 0 || snapshot.ActiveWindowSeconds > int64((1<<63-1)/int64(time.Second)) {
		return ordinaryObservationSnapshot{}, false, errors.New("upgrade observation: invalid or mismatched baseline")
	}
	return snapshot, true, nil
}

func ordinaryObservationPublish(path string, snapshot ordinaryObservationSnapshot) error {
	body, err := json.Marshal(snapshot)
	if err != nil || len(body) > ordinaryObservationLimit {
		return errors.New("upgrade observation: baseline too large")
	}
	dirs, err := ordinaryOpenRootDirectories(filepath.Dir(path))
	if err != nil {
		return errors.New("upgrade observation: invalid baseline directory")
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	dir := dirs[len(dirs)-1].fd
	temp, err := ordinaryLaunchTempName()
	if err != nil {
		return errors.New("upgrade observation: cannot create baseline")
	}
	fd, err := unix.Openat2(dir, temp, &unix.OpenHow{Flags: unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_CLOEXEC | unix.O_NOFOLLOW, Mode: 0o600, Resolve: maintenanceGuardResolve})
	if err != nil {
		return errors.New("upgrade observation: cannot create baseline")
	}
	file := os.NewFile(uintptr(fd), "upgrade observation baseline")
	defer func() { _ = file.Close(); _ = unix.Unlinkat(dir, temp, 0) }()
	if unix.Fchmod(fd, 0o600) != nil {
		return errors.New("upgrade observation: cannot protect baseline")
	}
	if n, err := file.Write(body); err != nil || n != len(body) || file.Sync() != nil {
		return errors.New("upgrade observation: cannot write baseline")
	}
	if err := unix.Renameat2(dir, temp, dir, filepath.Base(path), unix.RENAME_NOREPLACE); err != nil {
		if errors.Is(err, unix.EEXIST) {
			_, exists, readErr := ordinaryObservationRead(path, snapshot.RequestDigest)
			if readErr == nil && exists {
				return nil
			}
		}
		return errors.New("upgrade observation: cannot publish baseline")
	}
	if unix.Fsync(dir) != nil || !ordinaryRootDirectoriesUnchanged(dirs) {
		return errors.New("upgrade observation: cannot persist baseline")
	}
	return nil
}

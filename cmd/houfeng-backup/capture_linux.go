package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/composerecovery"
	"houfeng/internal/center/recoveryimages"
	"houfeng/internal/center/upgradebackup"
)

func dockerOutput(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", append([]string{"--host", "unix:///var/run/docker.sock"}, args...)...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("local Docker operation failed")
	}
	return strings.TrimSpace(string(out)), nil
}
func (m *manager) container(ctx context.Context, service string) (string, error) {
	ids, err := dockerOutput(ctx, "ps", "--no-trunc", "--filter", "label=com.docker.compose.service="+service, "--filter", "label=com.docker.compose.project.working_dir="+m.project, "--format", "{{.ID}}")
	if err != nil || len(ids) != 64 {
		return "", errors.New("expected one running Compose service: " + service)
	}
	if _, err = hex.DecodeString(ids); err != nil {
		return "", errors.New("invalid container ID")
	}
	return ids, nil
}

// Compare only committed identity facts. Heartbeats, live counters and queue
// receipts must not turn ordinary monitoring into continuous backup requests.
const identitySQL = `SELECT encode(sha256(convert_to(coalesce(json_agg(row_to_json(i) ORDER BY i.session_id)::text,'[]'),'UTF8')),'hex') FROM (
 SELECT s.session_id,s.monitoring_instance_id,s.capability,s.ended_at IS NULL AS active,
        r.producer_id,h.public_key,m.lifecycle_status
 FROM public.monitoring_agent_sessions s
 JOIN public.monitoring_instances m USING(monitoring_instance_id)
 LEFT JOIN public.agent_replay_states r USING(session_id)
 LEFT JOIN public.agent_upgrade_hosts h ON h.instance_id=s.monitoring_instance_id
 WHERE s.ended_at IS NULL OR s.capability='evidence_only'
) i`

func (m *manager) revision(parent context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	db, err := m.container(ctx, "db")
	if err != nil {
		return "", err
	}
	revision, err := dockerOutput(ctx, "exec", "--user", "postgres", db, "psql", "-X", "-qAt", "-w", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", identitySQL)
	if err != nil || len(revision) != 64 {
		return "", errors.New("cannot read committed identity inventory")
	}
	if _, err = hex.DecodeString(revision); err != nil {
		return "", errors.New("invalid identity revision")
	}
	return revision, nil
}
func newArchive(now time.Time, kind string) archive {
	var nonce [8]byte
	rand.Read(nonce[:])
	return archive{ID: fmt.Sprintf("houfeng-%s-%s-%x.age", now.UTC().Format("20060102T150405Z"), kind, nonce), Kind: kind, Created: now}
}

func (m *manager) create(parent context.Context, a archive) (archive, error) {
	ctx, cancel := context.WithTimeout(parent, 6*time.Hour)
	defer cancel()
	// The official CLI stages plaintext beside its output. Never point it into
	// the directory consumed by an independent off-host replication job.
	staging := filepath.Join(m.root, ".cut-"+a.ID)
	if err := os.Mkdir(staging, 0700); err != nil {
		return archive{}, err
	}
	defer os.RemoveAll(staging)
	path := filepath.Join(staging, a.ID)
	o := composerecovery.Options{ProjectDir: m.project, Archive: path, Recipient: m.recipient, AllowMissingAgentState: true, FreezeTimeout: 20 * time.Second}
	plan, err := composerecovery.BackupPlan(ctx, o)
	if err != nil {
		return archive{}, fmt.Errorf("plan: %w", err)
	}
	scannerID, err := dockerOutput(ctx, "image", "inspect", "--format", "{{.Id}}", "--", plan.ScannerRef)
	if err != nil {
		return archive{}, fmt.Errorf("inspect scanner image: %w", err)
	}
	if err = recoveryimages.Save(ctx, m.export, plan.Identity, plan.ScannerRef, scannerID); err != nil {
		return archive{}, fmt.Errorf("save image inventory: %w", err)
	}
	var disk unix.Statfs_t
	if err = unix.Statfs(staging, &disk); err != nil {
		return archive{}, err
	}
	required := uint64(256 << 20)
	if len(m.state.Archives) > 0 {
		required += 2 * uint64(m.state.Archives[0].Bytes)
	}
	if disk.Bavail*uint64(disk.Bsize) < required {
		return archive{}, errors.New("insufficient space for staging and ciphertext")
	}
	report, err := composerecovery.BackupCreate(ctx, o)
	if err != nil {
		return archive{}, fmt.Errorf("capture: %w", err)
	}
	currentScannerID, scannerErr := dockerOutput(ctx, "image", "inspect", "--format", "{{.Id}}", "--", report.ScannerRef)
	if scannerErr != nil || report.Identity != plan.Identity || report.ScannerRef != plan.ScannerRef || currentScannerID != scannerID {
		return archive{}, errors.New("image or deployment changed during capture")
	}
	if err = recoveryimages.Link(m.export, a.ID, report.Identity, report.ScannerRef); err != nil {
		return archive{}, err
	}
	a.evidence = upgradebackup.Evidence{Identity: report.Identity, ScannerRef: report.ScannerRef}
	return publish(path, m.export, a)
}
func publish(path, dir string, a archive) (archive, error) {
	f, err := os.Open(path)
	if err != nil {
		return archive{}, err
	}
	defer f.Close()
	hash := sha256.New()
	a.Bytes, err = io.Copy(hash, f)
	if err != nil || a.Bytes == 0 {
		return archive{}, errors.New("cannot read back encrypted backup")
	}
	a.SHA = hex.EncodeToString(hash.Sum(nil))
	dest := filepath.Join(dir, a.ID)
	if err = atomicFile(dest+".sha256", []byte(a.SHA+"  "+a.ID+"\n")); err != nil {
		return archive{}, err
	}
	if err = os.Link(path, dest); err != nil {
		return archive{}, err
	}
	return a, syncFolder(dir)
}

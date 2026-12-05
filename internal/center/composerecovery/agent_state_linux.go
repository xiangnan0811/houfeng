//go:build linux

package composerecovery

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"houfeng/agent/syncqueue"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/store"
	"houfeng/internal/contracts/agentapi"
)

var recoverySessionName = regexp.MustCompile(`^mas_[A-Za-z0-9_-]{1,80}$`)

const recoverySessionsSQL = `
select coalesce(json_agg(row_to_json(sessions)), '[]') from (
  select s.session_id as id, s.monitoring_instance_id as instance, s.token_hash, (s.ended_at is null) as required,
    coalesce(r.producer_id::text,'') as producer, coalesce(r.retired_through,0) as retired,
    coalesce(r.allocated_through,0) as allocated, coalesce(r.live_sequence_high,0) as live,
    coalesce((select json_object_agg(b.batch_sequence, encode(b.payload_digest,'hex'))
      from public.agent_batch_receipts b where b.session_id=s.session_id), '{}'::json) as receipts
  from public.monitoring_agent_sessions s left join public.agent_replay_states r using (session_id)
  where s.ended_at is null or s.capability='evidence_only' order by s.session_id
) sessions`

type recoverySession struct {
	ID        string            `json:"id"`
	Instance  string            `json:"instance"`
	TokenHash string            `json:"token_hash"`
	Required  bool              `json:"required"`
	Producer  string            `json:"producer"`
	Retired   int64             `json:"retired"`
	Allocated int64             `json:"allocated"`
	Live      int64             `json:"live"`
	Receipts  map[string]string `json:"receipts"`
}

func stageAgentState(ctx context.Context, dbID, sessionHMAC, sourceDir, destinationDir, snapshot string, allowMissing bool) (recordbackup.ComposeAgentCoverage, error) {
	query := recoverySessionsSQL
	if snapshot != "" {
		if !captureSnapshotPattern.MatchString(snapshot) {
			return recordbackup.ComposeAgentCoverage{}, errors.New("invalid backup snapshot identity")
		}
		query = "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SET TRANSACTION SNAPSHOT '" + snapshot + "'; " + query + "; COMMIT;"
	}
	body, err := docker(ctx, "exec", "--user", "postgres", dbID, "psql", "-X", "-qAt", "-w", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", query)
	if err != nil {
		return recordbackup.ComposeAgentCoverage{}, errors.New("read coordinated Agent sessions")
	}
	var sessions []recoverySession
	if err := json.Unmarshal(body, &sessions); err != nil || sessions == nil {
		return recordbackup.ComposeAgentCoverage{}, errors.New("invalid coordinated Agent session inventory")
	}
	return stageAgentInventory(ctx, sessions, sessionHMAC, sourceDir, destinationDir, allowMissing)
}

func stageAgentInventory(ctx context.Context, sessions []recoverySession, sessionHMAC, sourceDir, destinationDir string, allowMissing bool) (recordbackup.ComposeAgentCoverage, error) {
	coverage := recordbackup.ComposeAgentCoverage{IncludedSessions: []string{}, OmittedActiveSessions: []string{}}
	known := make(map[string]recoverySession, len(sessions))
	required := 0
	for _, session := range sessions {
		if !recoverySessionName.MatchString(session.ID) {
			return coverage, errors.New("invalid coordinated Agent session inventory")
		}
		if _, exists := known[session.ID]; exists {
			return coverage, errors.New("invalid coordinated Agent session inventory")
		}
		known[session.ID] = session
		if session.Required {
			required++
		}
	}
	var entries []os.DirEntry
	if sourceDir == "" {
		if required > 0 && !allowMissing {
			return coverage, errors.New("active Agent sessions require stopped Agent credentials and v2 queues at the same recovery point")
		}
	} else if err := privateRecoveryDirectory(sourceDir); err != nil {
		if !allowMissing && errors.Is(err, os.ErrNotExist) && required == 0 {
			return coverage, nil
		}
		return coverage, errors.New("Agent state directory must be a private root-owned directory")
	} else {
		var err error
		entries, err = os.ReadDir(sourceDir)
		if err != nil || (!allowMissing && len(entries) < required) {
			return coverage, errors.New("Agent state directory does not match the active session inventory")
		}
		if destinationDir != "" {
			if err := os.Mkdir(destinationDir, 0700); err != nil {
				return coverage, errors.New("create private Agent recovery stage")
			}
		}
	}
	verifier := store.NewPostgresSyncRepositoryWithTokenHMACKey(nil, []byte(sessionHMAC))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return coverage, err
		}
		session, exists := known[entry.Name()]
		if !exists || !entry.IsDir() {
			return coverage, errors.New("unknown Agent session in recovery input")
		}
		delete(known, session.ID)
		if err := stageAgentSession(sourceDir, destinationDir, session, verifier); err != nil {
			return coverage, fmt.Errorf("Agent %s: %w", session.ID, err)
		}
		coverage.IncludedSessions = append(coverage.IncludedSessions, session.ID)
	}
	for _, session := range known {
		if session.Required {
			if !allowMissing {
				return coverage, errors.New("missing active Agent session in recovery input")
			}
			coverage.OmittedActiveSessions = append(coverage.OmittedActiveSessions, session.ID)
		}
	}
	sort.Strings(coverage.IncludedSessions)
	sort.Strings(coverage.OmittedActiveSessions)
	return coverage, nil
}

func stageAgentSession(origin, destination string, session recoverySession, verifier *store.PostgresSyncRepository) error {
	dir := filepath.Join(origin, session.ID)
	if err := privateRecoveryDirectory(dir); err != nil {
		return errors.New("missing private session directory")
	}
	children, err := os.ReadDir(dir)
	if err != nil || len(children) != 2 {
		return errors.New("expected exactly the sync token and queue")
	}
	credentials, err := readPrivateRecoveryFile(filepath.Join(dir, "sync-token"), 64<<10)
	if err != nil {
		return errors.New("read private Agent credentials")
	}
	defer clear(credentials)
	var tokenFile struct {
		Instance string `json:"monitoring_instance_id"`
		Legacy   string `json:"node_id"`
		Token    string `json:"sync_token"`
	}
	if err := json.Unmarshal(credentials, &tokenFile); err != nil {
		return errors.New("invalid Agent credentials")
	}
	instance := strings.TrimSpace(tokenFile.Instance)
	if instance == "" {
		instance = strings.TrimSpace(tokenFile.Legacy)
	}
	token := strings.TrimSpace(tokenFile.Token)
	tokenSession, _, hasSecret := strings.Cut(token, ".")
	if instance != session.Instance || !hasSecret || tokenSession != session.ID || !verifier.MatchesUpgradeSyncToken(session.TokenHash, token) {
		return errors.New("Agent credentials do not match the captured database")
	}
	queue, err := readPrivateRecoveryFile(filepath.Join(dir, "sync-queue.json"), 0)
	if err != nil {
		return fmt.Errorf("read private Agent queue: %w", err)
	}
	defer clear(queue)
	state, live, pending, err := syncqueue.DecodeRecoverySnapshot(queue)
	if err != nil || state.SessionID != session.ID || session.Producer != "" && !strings.EqualFold(state.ProducerID, session.Producer) ||
		state.AllocatedThrough < session.Allocated || state.RetiredThrough < session.Retired || live < session.Live {
		return errors.New("Agent queue identity or replay watermarks conflict with the captured database")
	}
	for _, entry := range pending {
		if entry.Request.MonitoringInstanceID != session.Instance {
			return errors.New("pending Agent batch is bound to a different monitoring instance")
		}
		receipt, exists := session.Receipts[strconv.FormatInt(entry.Request.BatchSequence, 10)]
		if exists {
			digest, err := agentapi.CanonicalSyncBatchDigest(entry.Request)
			if err != nil || receipt != hex.EncodeToString(digest[:]) {
				return errors.New("pending Agent batch conflicts with its database receipt")
			}
		}
	}
	if destination == "" {
		return nil
	}
	target := filepath.Join(destination, session.ID)
	if err := os.Mkdir(target, 0700); err != nil {
		return errors.New("create private Agent session stage")
	}
	if err := os.WriteFile(filepath.Join(target, "sync-token"), credentials, 0600); err != nil {
		return errors.New("stage Agent credentials")
	}
	if err := os.WriteFile(filepath.Join(target, "sync-queue.json"), queue, 0600); err != nil {
		return errors.New("stage Agent queue")
	}
	return nil
}

func privateRecoveryDirectory(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("expected canonical recovery directory path")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if path != resolved {
		return errors.New("recovery directory must not traverse symbolic links")
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0077 != 0 || st.Uid != 0 {
		return errors.New("unsafe recovery directory")
	}
	return nil
}

func readPrivateRecoveryFile(path string, limit int64) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var before, after unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0077 != 0 || before.Uid != 0 || before.Nlink != 1 || before.Size <= 0 || (limit > 0 && before.Size > limit) {
		return nil, errors.New("unsafe Agent recovery input")
	}
	if uint64(before.Size) > uint64(^uint(0)>>1) {
		return nil, errors.New("Agent recovery input exceeds addressable capacity")
	}
	// Bound the read by the verified file size, including for Agent queues whose
	// configured capacity can exceed the default. Detect growth with fstat below.
	data, err := io.ReadAll(io.LimitReader(file, before.Size))
	if err != nil {
		clear(data)
		return nil, fmt.Errorf("read Agent recovery input: %w", err)
	}
	if int64(len(data)) != before.Size || unix.Fstat(fd, &after) != nil || backupTreeStat(before) != backupTreeStat(after) || after.Nlink != 1 {
		clear(data)
		return nil, errors.New("Agent recovery input changed during capture")
	}
	return data, nil
}

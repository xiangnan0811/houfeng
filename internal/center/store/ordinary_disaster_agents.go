package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/monitoringinstances"
)

// RecoverOrdinaryDisasterAgents is called only by the isolated ordinary DR
// participant, in the same transaction as the record recovery checks.
func RecoverOrdinaryDisasterAgents(ctx context.Context, tx pgx.Tx, operationID string, excluded []string) error {
	if operationID == "" {
		return errors.New("missing disaster recovery operation")
	}
	selection, err := json.Marshal(excluded)
	if err != nil {
		return err
	}
	var prior []byte
	err = tx.QueryRow(ctx, `select details->'excluded_sessions' from agent_upgrade_audit where action='restore_complete' and details->>'operation_id'=$1`, operationID).Scan(&prior)
	if err == nil {
		var previous []string
		if json.Unmarshal(prior, &previous) != nil {
			return errors.New("invalid disaster recovery receipt")
		}
		encoded, err := json.Marshal(previous)
		if err != nil || !bytes.Equal(encoded, selection) {
			return errors.New("disaster recovery receipt selection mismatch")
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if len(excluded) > 0 {
		var count int
		if err := tx.QueryRow(ctx, `select count(*) from monitoring_agent_sessions where session_id=any($1::text[])`, excluded).Scan(&count); err != nil {
			return err
		}
		if count != len(excluded) {
			return errors.New("excluded Agent session is absent from the recovery point")
		}
		// The old instance-level heartbeat credential must not retain the same
		// token through the legacy path after its session has been revoked.
		if _, err := tx.Exec(ctx, `update monitoring_instances mi set sync_token_hash='' where exists (select 1 from monitoring_agent_sessions s where s.session_id=any($1::text[]) and s.monitoring_instance_id=mi.monitoring_instance_id and s.token_hash=mi.sync_token_hash)`, excluded); err != nil {
			return err
		}
		// The normal runtime deliberately cannot change session identity. The
		// private migrator is the table owner and lifts only this guard while
		// replacing the selected credentials. DDL and changes roll back together.
		if _, err := tx.Exec(ctx, `alter table monitoring_agent_sessions disable trigger monitoring_session_identity_immutable`); err != nil {
			return err
		}
		for _, session := range excluded {
			var random [32]byte
			if _, err := rand.Read(random[:]); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update monitoring_agent_sessions set token_hash=$2, capability='evidence_only', ended_at=coalesce(ended_at,greatest(started_at,clock_timestamp())) where session_id=$1`, session, agentTokenHashPrefix+hex.EncodeToString(random[:])); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `alter table monitoring_agent_sessions enable trigger monitoring_session_identity_immutable`); err != nil {
			return err
		}
	}

	rows, err := tx.Query(ctx, `select monitoring_instance_id,coalesce(pending_action_id,''),coalesce(pending_action_command_id,''),case when last_action->>'status'='pending' then coalesce(last_action->>'action_id','') else '' end,case when last_action->>'status'='pending' then coalesce(last_action->>'command_id','') else '' end from monitoring_instances where pending_action_id is not null or last_action->>'status'='pending'`)
	if err != nil {
		return err
	}
	type action struct{ instance, queuedID, queuedCommand, lastID, lastCommand string }
	var actions []action
	for rows.Next() {
		var a action
		if err = rows.Scan(&a.instance, &a.queuedID, &a.queuedCommand, &a.lastID, &a.lastCommand); err != nil {
			rows.Close()
			return err
		}
		actions = append(actions, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, a := range actions {
		for i, pair := range [][2]string{{a.queuedID, a.queuedCommand}, {a.lastID, a.lastCommand}} {
			if pair[0] == "" || (i == 1 && pair[0] == a.queuedID) {
				continue
			}
			sensitivity := sensitivityForKnownCommand(pair[1])
			if sensitivity == "" {
				sensitivity = "standard"
			}
			if err = insertCommandActionAudit(ctx, tx, commandActionAuditEvent{ActionID: pair[0], MonitoringInstanceID: a.instance, CommandID: pair[1], Sensitivity: sensitivity, EventType: "cancelled", Source: monitoringinstances.CommandActionSourceWeb}); err != nil {
				return err
			}
		}
	}
	statements := []string{
		`update monitoring_instances set pending_action_id=null,pending_action_command_id=null,last_action=case when last_action->>'status'='pending' then null else last_action end where pending_action_id is not null or pending_action_command_id is not null or last_action->>'status'='pending'`,
		`update monitoring_instances set enrollment_token_hash=null,enrollment_token_issued_at=null where enrollment_token_hash is not null and enrollment_token_consumed_at is null`,
		`insert into agent_upgrade_audit(batch_id,instance_id,actor,action,details,created_at) select '',monitoring_instance_id,'restore','restore_cancel_grants',jsonb_build_object('reason','disaster_recovery'),clock_timestamp() from monitoring_instances`,
		`insert into agent_upgrade_audit(batch_id,target_id,attempt_id,instance_id,actor,action,details,created_at) select t.batch_id,t.target_id,a.attempt_id,t.instance_id,'restore','attempt_cancelled',jsonb_build_object('reason','disaster_recovery'),clock_timestamp() from agent_upgrade_attempts a join agent_upgrade_targets t on t.target_id=a.target_id where a.state='offered'`,
		`update agent_upgrade_attempts set state='cancelled',completed_at=clock_timestamp(),outcome='cancelled',evidence=jsonb_build_object('reason','disaster_recovery'),updated_at=clock_timestamp() where state='offered'`,
		`update agent_upgrade_targets set state='cancelled',updated_at=clock_timestamp() where state in ('pending','authorized')`,
		`insert into agent_upgrade_audit(batch_id,actor,action,details,created_at) select batch_id,'restore','cancel',jsonb_build_object('reason','disaster_recovery'),clock_timestamp() from agent_upgrade_batches where state in ('running','paused','failed')`,
		`update agent_upgrade_batches set state='cancelled',revision=revision+1,updated_at=clock_timestamp() where state in ('running','paused','failed')`,
	}
	for _, statement := range statements {
		if _, err = tx.Exec(ctx, statement); err != nil {
			return fmt.Errorf("cancel obsolete Agent work: %w", err)
		}
	}
	_, err = tx.Exec(ctx, `insert into agent_upgrade_audit(batch_id,actor,action,details,created_at) values('','restore','restore_complete',jsonb_build_object('operation_id',$1::text,'excluded_sessions',$2::jsonb),clock_timestamp())`, operationID, selection)
	return err
}

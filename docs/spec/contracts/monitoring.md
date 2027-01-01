# 监控与命令审计合同

## 主机与心跳历史读取

监控实例 `runtime-facts` 的窗口支持 `realtime`、`24h`、`7d`、`30d`、`90d`、`1y` 和 `all`。`all` 从该实例最早可用主机或心跳记录开始；无记录时使用最近 24 小时的空窗口。趋势 `sparklines` 也接受 `90d`、`1y` 和 `all`。缺少可选 `telemetry_windows` 表的旧部署继续读取原始记录。

主机和心跳归档只包含事务中同步移出原始表的数据；不同跨度窗口与迟到原始数据可重叠，读取必须在同一数据库快照中合并而不能按时间覆盖去重。主机趋势按各指标的有效样本数和总和加权，CPU 和网络的缺测、混合网络口径、有效零保持原有语义。源归档桶跨越趋势显示桶时整体归入其首个观测所在显示桶，较长窗口的响应以 `history_bucket_alignment: "may_be_approximate"` 标记时间归属可能有来源跨度内的误差。`host_metric_points` 的原始桶保留原有平均值，归档点来自同一真实采样时刻的多指标快照，`precision_seconds` 表示来源最粗时间精度；无数据仍为缺测。最新主机状态仍遵守当前绑定和接收时间约束。

`history_windows` 和 `heartbeat_history` 的条目为 `{kind,bucket_at,span_seconds,payload}`，按请求窗口显示桶合并；`span_seconds` 是来源最粗精度，不是显示桶宽，`approximate: true` 表示不可拆分的来源窗口跨显示桶。`payload` 包含原始大小写的 `N`、`First`、`Last`、`Stats`、`Points`、`Events`、`Gaps`、`MaxGapMS`、`Partial` 及实时心跳边界。统计来自完整源窗口，不能从保留点反推；请求边缘截断源窗口时仅保留落在范围内的真实点，并标记 `Partial`，不虚构部分桶统计。心跳近期原始记录按不超过一小时的显示桶压缩，live 使用接收时间，backfill 使用观测时间且不建立实时在线证据。显示桶内部的心跳间隔包括其来源窗口之间的间隔，跨显示桶的间隔由相邻实时边界计算；缺失显示桶不得解释为零。响应合并不改变保存的事件证据。

未指定投影时保持完整响应。所有投影沿用原接口鉴权、实例检查和读取快照规则。相同快照和时间边界下，`host_metric_points` 与完整响应一致，包括原始桶均值、归档实采、独立事件、有效零及真实缺测断点。未知非空投影或不支持的窗口组合返回 HTTP 400。

七日同期基线可按需请求 `GET /api/monitoring-instances/{id}/runtime-facts?window=30d&projection=baseline`。仅支持 `30d`，只返回 `monitoring_instance_id`、`read_at` 和 `host_metric_points`。已加载的 30 天详情可直接复用曲线点。

普通历史详情使用 `projection=detail`，支持 `24h / 7d / 30d / 90d / 1y / all`。实时继续使用完整接口。详情保留实例、读取时间、窗口摘要、最新绑定样本和曲线点，省去 `recent_host_samples`。心跳仍逐桶返回，保留真实边界、缺口、回填和部分覆盖信息，省去主机指标和快照字段。手动刷新重新读取快照。

详情 `history_windows` 无归档时为空数组，否则为请求范围内的一条主机归档汇总。`bucket_at` 是请求起点，`source_spans` 列出原显示桶的来源精度，`span_seconds` 为其中最粗值。统计按各指标有效样本数和总和合并，极值相同时保留原显示顺序中首个极值时间。网络口径混合时省去网络汇总。`Partial`、`approximate` 任一源桶成立即保留。`Points` 和 `Events` 保留真实时间及维护、回填、事件标记。含 `PointIndex` 的快照引用同一响应 `host_metric_points` 中从零开始的归档点，读取其非空指标并合入 `Values` 中的补充指标。按索引和原始时间戳校验，不能借用同一时刻的原始均值。无索引的快照独立保留指标。曲线缺口使用服务端合并原始和归档覆盖后生成的断点，不从汇总值推断。

### 主机 I/O 观测

`latest_host_sample`、`recent_host_samples`、`host_metric_points` 和实时 `host_sample` 均可携带四项独立可空的观测。`disk_await_ms` 为采样区间内读写请求的平均延迟（毫秒），没有完成请求时缺测。`disk_queue_depth` 为区间平均在途请求数。`io_psi_some_pct` 和 `io_psi_full_pct` 为内核 I/O PSI 的 `avg10` 百分比。延迟与队列取有限非负数，压力取有限的 0–100。有效零保留，缺测不补零，不与 CPU 或网络有效标志联动。

历史桶分别对每项有值的样本求算术平均，延迟不按完成请求数重新加权。归档按每项有效样本计数和统计，四项参与现有代表点选择，独立事件和真实缺口规则不变。旧归档缺少指标键时该项缺测。迟到回填按观测时间归入历史，保留回填标记，不追发通知。完整、详情和基线共用同一曲线。旧库缺少完整四列时不启用新指标读写，实时流不得发布未持久化的指标。旧 Agent 缺少字段时继续接收其他观测。

## 监控实例列表读取

默认列表只返回归属活跃 VPS 的待接入和已接入实例，按实例创建时间倒序。退役和全部范围保留所属 VPS 的实际生命周期。各范围均保留当前绑定的实时心跳证据和重连截止时间。

列表一次读取最近 24 小时 CPU、内存、磁盘各 24 桶。相同快照和起止时刻下，三个指标与逐条原始观测合并归档的结果一致，指标顺序不影响结果。同一时刻的多条观测按样本 ID 升序分别累加，桶左边界计入新桶，末端及之后的原始观测归入最后一桶。CPU 有效标志为假或使用率、I/O 等待、窃取率任一不在 0–100 范围时，仅跳过 CPU。缺测为 `null`，有效零保留，合并后再四舍五入到一位小数。无观测的实例不生成趋势项。列表筛选不改变趋势接口的实例范围。

## Effective deployment settings: bounded ownership and notification reads

This contract covers only the two settings that may have a deployment source:
Telegram credentials and `incident_defaults.sweep_interval_seconds`. It does
not create a general environment-backed settings framework. All other settings
keep their existing persisted-settings behavior.

### Ownership, raw state, and effective state

- `DeploymentDefaults` is an immutable startup snapshot. Its Telegram values
  and sweep interval come from the successful configuration load; HTTP requests
  never reread the environment or secret files. `ConfigSource` is limited to
  `default`, `deployment`, and `database`.
- The raw `center_settings` row retains Telegram ownership and credentials plus
  the sweep ownership flag and raw seconds. `ResolveEffectiveSettings` is the
  single pure boundary that overlays deployment values only when ownership is
  inherited. A complete database Telegram override wins after restart,
  process/repository recreation, and upgrade; a disabled database override
  remains disabled even when deployment credentials exist.
- `GET /api/settings` with no singleton returns `FreshInstallDefaults` resolved
  against the startup snapshot, sets `settings_source: "default"`, and does
  not insert a row. A missing row may therefore still report an effective
  deployment Telegram channel and `source: "deployment"` (or `default` when
  no deployment value is configured).
- A settings mutation inserts defaults only inside its existing atomic write
  path, locks the row, gives the callback the latest **raw** row, validates,
  and updates the complete row before commit. The callback must not receive
  deployment credentials mixed into a record that can be persisted. Saving an
  unrelated partition (subscription cost, retention, host/probe settings,
  etc.) preserves both ownership flags and raw Telegram/sweep values: it must
  not import a deployment token or freeze the currently effective deployment
  sweep.
- `GetNotificationSettings` is a narrow read of Telegram and Feishu fields.
  It trims credentials and resolves Telegram against the startup snapshot
  without requiring the unrelated settings JSON to decode. A missing row means
  deployment Telegram plus empty Feishu; a SQL/read error is an error, not an
  empty/default success. A managed Telegram row with only one credential is
  corrupt and fails closed; two empty credentials are the valid disabled state.
- `GetEffectiveIncidentDefaults` resolves the sweep ownership from the same
  startup snapshot. It returns effective defaults and `exists=false` for a
  missing row; an existing row's raw sweep value is used when it is page-owned.

Migration `0075_add_settings_deployment_overrides.sql` gives every existing
settings row `incident_sweep_runtime_managed=true`, preserving its raw seconds
and timestamps, then makes the column default `false` for future rows. It does
not create a missing singleton, infer ownership from equality with a default,
or change a saved `false` on repeat. The current migration/ACL transition must
scan and compare this non-null ownership column as part of the full-row
snapshot, verify its future default is `false`, and preserve a saved `false` on
repeat; runtime settings reads do not become schema migration or seeding work.

### Settings HTTP wire and strict mutation rules

`GET` and `PUT /api/settings` keep the existing full-form core fields, but the
deployment-aware fields have this safe shape (effective values are top-level):

```json
{
  "telegram": {
    "mode": "inherit",
    "source": "deployment",
    "active": true,
    "chat_id": "chat-A",
    "token_present": true,
    "token_masked_summary": "********oken",
    "deployment": {
      "configured": true,
      "chat_id": "chat-A",
      "token_present": true,
      "token_masked_summary": "********oken"
    }
  },
  "incident_sweep": {
    "mode": "inherit",
    "source": "deployment",
    "deployment_seconds": 60
  },
  "incident_defaults": { "sweep_interval_seconds": 60 },
  "settings_source": "default"
}
```

- `telegram.mode` is `inherit`, `override`, or `disabled`; `telegram.source`
  reports the effective source. `active` means both effective Telegram
  credentials are present, not that a provider accepted a delivery.
  `deployment` is only a safe startup-baseline summary. Raw tokens never
  appear in the response, errors, logs, or browser DOM.
- `incident_sweep.mode` is `inherit` or `override`; its current effective
  seconds remain in `incident_defaults.sweep_interval_seconds`.
  `deployment_seconds` is the startup deployment value, normalized to the
  same positive-second rule used by the runtime. `settings_source` is only
  `default` or `database` for singleton provenance; it is not per-field
  ownership history.
- The existing `feishu` response remains safe (`enabled`,
  `webhook_url_present`, and optional masked summary); it never returns the
  raw webhook. Other settings keep their existing response shape and secret
  masking rules.
- Both methods send `Cache-Control: private, no-store`; unsupported methods
  return 405, read failures return an explicit error, and failed writes do not
  publish a partial response.
- The `telegram` block and `incident_sweep_mode` are optional request fields.
  Omitting either preserves the lock-held raw value and ownership. Explicit
  JSON `null`, an outer `null` settings body, wrong types, unknown fields, and
  unknown/empty modes are rejected. Legacy wire keys
  `runtime_managed` and `runtime_apply_active` are not aliases and are
  rejected by the strict decoder.
- `inherit` rejects any supplied Telegram credential field, clears stored
  credentials, and clears ownership. It is valid even when deployment Telegram
  is not configured. `disabled` likewise rejects credential fields, clears
  stored credentials, and sets ownership so deployment cannot fall back.
- `override` is merged while the mutation row is locked. An omitted
  `bot_token` or `chat_id` retains the corresponding **current effective**
  value; this is not a client-side masked-token round trip. An explicit blank,
  whitespace-only token, half-configured result, masked token, or `*`-bearing
  secret is rejected. The final stored pair must be complete.
- `incident_sweep_mode: "override"` uses the request's positive,
  range-validated full-form sweep value and sets ownership. `"inherit"`
  clears ownership and restores the raw program default; the effective value
  then follows the current deployment snapshot. If the mode is omitted, the
  echoed effective seconds do not implicitly create an override.
- Any validation, callback, SQL, or commit error leaves the mutation atomic;
  callers must not retry an old full snapshot as a substitute for the
  lock-local merge.

### Effective notification consumers and failure behavior

Incidents, subscription reminders, and Dashboard all use the same narrow
effective notification source. Telegram dispatch checks only effective
`Enabled()` and therefore sends inherited deployment credentials; it does not
silence a channel merely because ownership is inherited. Feishu still requires
enabled plus a webhook.

- A notification-source error never falls back to process environment values
  and never re-enables a page-disabled channel. Dispatch returns the existing
  failed-delivery shape with a safe error, while channel enumeration returns no
  channels. Subscription reminder delivery keeps its existing dedupe and
  suppressed/failed record semantics.
- Dashboard `notification_status` exposes only effective
  `telegram_configured` and `feishu_configured` booleans. A missing singleton
  can report Telegram configured when the deployment snapshot is complete;
  it is not equivalent to all-false. An actual settings/transaction read error
  fails the dashboard read rather than being shown as “not configured”.


## MonitoringInstance command action durability, global audit, and output TTL

### 1. Scope / Trigger

- Trigger: 修改 MonitoringInstance action / remote command / global audit 链路时必须加载本节，包括 `POST /api/monitoring-instances/{monitoring_instance_id}/actions`、`GET /api/command-audits`、`agentapi.PendingAction`、`agentapi.CommandResult`、`syncing.CommandResult`、`monitoringinstances.last_action`、`monitoring_instance_command_action_audit`、`store/command_actions.go`、`store/command_audits.go` 或 `store/sync_batches.go`。
- 目标：单 pending action 模型下保持 command identity 可追踪，加入 backend-owned sensitivity / confirmation / permanent metadata audit / 24h output TTL，并在用户或实例永久删除后仍可稳定分页追溯；任何永久审计路径都不得保存或返回 stdout/stderr。

### 2. Signatures

- HTTP request: `POST /api/monitoring-instances/{monitoring_instance_id}/actions` with body `{"command_id":"uptime"}`；sensitive command 必须是 `{"command_id":"systemctl_status","confirmed_sensitive":true}`。
- HTTP response: `{"action_id":"act_xxx","command_id":"uptime","status":"pending"}`。
- Agent plan: `agentapi.PendingAction{ActionID, CommandID}` serializes as `action_id` + `command_id`。
- Agent result: `agentapi.CommandResult{ActionID, CommandID, Stdout, Stderr, ExitCode}` serializes as `action_id` + `command_id` + output fields。
- DB state: `monitoring_instances.pending_action_id`, `monitoring_instances.pending_action_command_id`, and `monitoring_instances.last_action jsonb`。
- DB audit: `monitoring_instance_command_action_audit(audit_id, action_id?, monitoring_instance_id, monitoring_instance_name_snapshot, command_id, sensitivity, event_type, actor_user_id?, actor_username_snapshot, actor_display_name_snapshot, source, exit_code?, occurred_at, details)`；`event_type in ('queued','dispatched','completed','rejected','cancelled')`，`rejected` 是唯一允许 `action_id is null` 的事件。
- Read API: `GET /api/command-audits`；首次请求支持 `window=24h|7d|30d|all|custom`、custom bounds、实例/命令/敏感级别/outcome/actor/action ID 与 `limit=1..100`，续页只接受 opaque `cursor`。
- Read model: `commandaudits.Query -> commandaudits.Page`；普通 action 按 `action_id` 分组，拒绝按 `audit_id` 分组，固定执行一条 action query 和一条 page events query。
- Backend metadata source: `internal/contracts/agentapi.KnownCommandDefinitions()` owns command IDs and `standard|sensitive` sensitivity tiers.

### 3. Contracts

- Current sensitivity tiers:
  - `standard`: `df_h`, `free_m`, `uptime`
  - `sensitive`: `top_head`, `journalctl_u`, `systemctl_status`, `dmesg_err`, `docker_ps`
- Backend is the enforcement authority for sensitivity. Frontend command metadata is presentation only.
- Queueing an action writes both pending columns and `last_action={"status":"pending","action_id":...,"command_id":...,"sensitivity":...,"queued_at":...}` so API/UI readers see pending immediately.
- Sensitive commands require `confirmed_sensitive:true` before queueing. 对认证会话、已知敏感命令、真实且可执行实例的缺确认请求，handler 必须在生成 action ID 前写且只写一个 `rejected`，`details` 精确为 `{"reason":"sensitive_confirmation_required"}`，随后仍返回 400；无效 JSON、未知命令以及不存在/归档/未绑定/暂停实例不写拒绝审计。
- 所有 `queued` / `dispatched` / `completed` / `rejected` 都必须调用 `insertCommandActionAudit`；helper 使用 `INSERT … SELECT` 从当前实例/用户生成快照，并要求 `RowsAffected()==1`。`rejected` 的同一条 INSERT 还必须重新检查 `archived_at is null`、`binding_status='已绑定'`、`monitoring_status<>'暂停'`，避免 handler 读取后状态变化仍留下不可信拒绝；0 行按审计完整性失败返回 500。调用方不得自行拼接审计 INSERT。
- Queueing inserts a `queued` audit event in the same transaction as pending state, with `source='web'` and `actor_user_id` when a browser session user is available.
- Sync dispatch clears `pending_action_*` columns to prevent duplicate dispatch, but rewrites the same pending `last_action` to keep the in-flight identity durable until a matching result arrives. Dispatch must preserve queued `sensitivity` and `queued_at` from the existing pending `last_action`; only missing legacy values may fall back to backend command metadata and dispatch time.
- Dispatch inserts a `dispatched` audit event only after the clear update affects one row, with `source='agent_sync'`.
- Command result storage must include the real `command_id` and update `last_action` to `status="done"` only when current `last_action` is still `pending` with the same `action_id` and `command_id`.
- Completion inserts a `completed` audit event only after the guarded result update affects one row, with `source='agent_sync'` and `exit_code`; stale result `UPDATE 0` must not create audit rows.
- Audit rows are metadata only。具名数据库约束递归禁止 `details` 任意层出现 stdout/stderr；Go read model 和 HTTP response 也只映射 allowlist fields，不定义/透传 `details`、stdout 或 stderr。Handler 的 action/event/instance/actor response DTO 必须由 handler 自有并逐字段复制，不得把领域 JSON 类型直接嵌入 response；否则领域类型以后增加内部字段会静默扩大 API。
- 实例/用户外键在永久审计升级后解除；迁移只能删除约束列包含 `monitoring_instance_id` 或 `actor_user_id` 的目标 FK，必须保留审计表以后可能拥有的其他外键。稳定 ID 是权威身份，名称/用户名/显示名是事件时快照。永久清理实例或删除用户不删除审计，管理审查的 `command_action_audit_count` 属于 evidence，但不计入 cleanup 的 `deleted_reference_count`。
- 旧二进制兼容依靠三个快照列 `not null default ''`；旧式 queued、dispatched、completed 三种 INSERT 都必须实测仍可写，读取空快照时回退稳定 ID。不要在回滚时自动恢复 cascade 外键。
- Read API 首次请求固定上下界；cursor 使用 versioned base64url JSON 封装规范化筛选、limit、固定 bounds 与 `(before_started_at,before_id)`。排序固定为 action `started_at desc,id desc`、event `occurred_at asc,audit_id asc`；outcome 优先级为 rejected → completed(exit 0 succeeded, otherwise failed) → dispatched → queued。
- `monitoring_instance` 和 `actor` 只做转义后的字面量 `ILIKE` 子串匹配；`%`、`_`、`\` 不得成为通配符。默认 30 天 + limit 20，全局时间/action 索引与固定两次查询是当前容量边界。
- Completed `last_action` includes `completed_at`, `output_expires_at = completed_at + 24h`, and `output_expired:false` while output is visible.
- Read-side scan must hide stdout/stderr and return `output_expired:true` once `output_expires_at <= now`, even before retention physically rewrites persisted JSON.
- Retention cleanup must remove expired `last_action.stdout` / `last_action.stderr` and set `output_expired:true`; action ID, command ID, status, exit code, completion time, expiry time, and sensitivity metadata remain.
- `last_action.status` currently uses only `pending` and `done`; command success/failure is represented by `exit_code`, not by `success` / `failed` status strings.
- Go `monitoringinstances.LastAction.ExitCode` must stay nullable (`*int`) with `omitempty`: pending actions omit it, while completed success still serializes `exit_code: 0`.
- `last_action` is the current visible action state, not a full audit log. Do not infer historical command execution from it after another action is queued.
- 系统目前只有 admin 角色；读取沿用 session/same-origin，不在本链路伪造角色隔离。第二种真实角色出现时按 GitHub #381 同时设计命令授权、审计读取范围与 `authorization_denied` 审计。

### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| Missing `command_id` in MonitoringInstance action request | 400 `command_id required` |
| Unknown `command_id` | 400 `unknown command_id`; no repository write |
| Sensitive command missing confirmation, executable instance | Insert exactly one `rejected`; no action/queue/`last_action` change; return 400 |
| Sensitive command missing confirmation, missing/archived/unbound/paused instance | Keep confirmation 400 priority; do not write rejected audit |
| Standard `command_id` without confirmation | Queue action |
| Unknown monitoring instance | 404 `monitoring instance not found` |
| MonitoringInstance is not bound | 409 `monitoring instance agent not bound` |
| monitoring instance monitoring is paused | 409 `monitoring instance monitoring is paused` |
| Agent result lacks `action_id` or `command_id` | Ignore the result row; do not overwrite `last_action` |
| Agent result identity does not match current pending `last_action` | Ignore the result row; do not overwrite `last_action` |
| Completed output `output_expires_at <= now` | API omits stdout/stderr and returns `output_expired:true` |
| DB write failure while queueing/dispatching/storing | Return wrapped repository error; handler maps to 500 where applicable |
| Trusted rejection lookup/audit write fails | Return 500; do not silently return the ordinary 400 |
| Instance becomes archived/unbound/paused before rejected INSERT snapshot | INSERT 0 rows; return 500 and do not create an untrusted audit |
| Invalid command-audit enum/time/limit/cursor or cursor mixed with another query | 400 `invalid input`; repository is not called |
| User or monitoring instance permanently deleted | Audit remains queryable with stable ID/snapshot and `monitoring_instance.deleted=true` |

### 5. Good/Base/Bad Cases

- Good: user queues `uptime`, API immediately returns `command_id`, `last_action` shows pending `uptime`, agent returns matching `action_id` + `command_id`, and `last_action` becomes done with stdout/stderr/exit code.
- Good: user clicks `systemctl_status`, frontend opens a second confirmation, POST includes `confirmed_sensitive:true`, backend queues it and writes a sensitive `queued` audit event.
- Good: `systemctl_status` pending state is dispatched later; dispatch preserves `sensitivity:"sensitive"` and the original `queued_at` while writing a `dispatched` audit row.
- Good: completed output expires after 24h; API still returns command identity and exit code, but stdout/stderr are empty and retention later clears persisted output fields.
- Good: executable `systemctl_status` without confirmation writes one rejected metadata event, creates no action, and appears in `/api/command-audits?outcome=rejected` without output fields.
- Good: an archived MonitoringInstance is permanently cleaned; global audit pages still show its stable ID, name snapshot, actor snapshot and “deleted” state through the same cursor.
- Base: no pending action and no command results in a sync batch leaves `last_action` unchanged.
- Bad: writing `last_action.command_id=""` from command results makes the UI lose the command label.
- Bad: storing command results with `WHERE monitoring_instance_id = $2` only can let a stale result overwrite a newer pending action.
- Bad: audit `details` includes command stdout/stderr "for convenience"; this turns audit into long-lived sensitive output storage.
- Bad: dispatch rewrites sensitive pending state as `sensitivity:"standard"` or resets `queued_at` to dispatch time; this breaks UI/audit continuity.
- Bad:解除外键后改用 `VALUES` 直接写 monitoring instance / actor ID；这会为从未存在的实体制造永久伪审计。
- Bad:0050 遍历并删除审计表全部外键；以后新增的无关引用约束会被静默破坏。
- Bad:分页续页重新计算 `now()-30d`，或按 `started_at` 单键翻页；同时间 action 和新事件会产生重复/跳页。

### 6. Tests Required

- Agent runtime test: pending action execution returns `CommandResult.ActionID` and `CommandResult.CommandID`.
- Agent handler test: sync request conversion preserves `command_results[].command_id`.
- Store tests: queueing writes pending `last_action` with `sensitivity` / `queued_at`; queue/dispatch/completion audit insert order and metadata; dispatch clears pending columns while preserving pending JSON metadata; result update SQL guards on pending status, action ID, and command ID; `UPDATE 0` mismatch is non-fatal and has no completion audit; result storage runs before dispatching a newly queued action in the same sync transaction; TTL scan and retention clear expired stdout/stderr.
- Handler tests: trusted rejection writes once/no action，non-trusted inputs do not write，lookup/audit failures return 500；command-audit filters/cursor/cursor-only continuation、handler-owned nested response DTO 和 response allowlist are covered.
- Migration tests: 0046→0050 + repeated apply、snapshot backfill、三种旧 INSERT compatibility、只移除实例/actor FK 且保留无关 FK、named constraints and three indexes；fresh install also records 0050 once。
- Real PostgreSQL tests: deletion/cleanup retention、five outcomes、literal filters、same-time composite keyset、real handler cursor and `EXPLAIN (ANALYZE, BUFFERS)`；代表性数据必须使用 global time/action indexes、limit+1，repository query count exactly 2。
- Frontend API/page/browser tests: `postMonitoringInstanceAction` confirmation，`listCommandAudits` cursor-only，URL canonicalization/draft/load-more/deleted identity/output allowlist，以及 `/command-audit` 的 10×3 route、axe、390px named local scroll 与 Modal focus。

### 7. Wrong vs Correct

```go
// 错误：丢失 command identity，且 stale result 可覆盖当前 action。
payload := map[string]any{"action_id": result.ActionID, "command_id": "", "status": "done"}
_, err := tx.Exec(ctx, `UPDATE monitoring_instances SET last_action = $1 WHERE monitoring_instance_id = $2`, payload, monitoringInstanceID)
```

```go
// 正确：结果只落到仍匹配的 pending action。
_, err := tx.Exec(ctx, `
	UPDATE monitoring_instances
	SET last_action = $1, updated_at = now()
	WHERE monitoring_instance_id = $2
		AND last_action->>'status' = $3
		AND last_action->>'action_id' = $4
		AND last_action->>'command_id' = $5`,
raw, monitoringInstanceID, "pending", result.ActionID, result.CommandID)
```

```go
// 错误：dispatch 时丢掉 queued metadata，把 sensitive 命令改成 standard。
raw, _ := marshalPendingLastAction(actionID, commandID, "standard", time.Now().UTC())
```

```go
// 正确：dispatch 从现有 pending last_action 继承 sensitivity / queued_at，缺失时才兜底。
raw, _ := marshalDispatchedPendingLastAction(actionID, commandID, existingLastActionRaw, dispatchedAt)
```

```go
// 错误：解除 FK 后由调用点直接 VALUES 写入，无法证明实例/actor 曾存在。
_, _ = tx.Exec(ctx, `insert into monitoring_instance_command_action_audit (...) values (...)`)

// 正确：所有事件走同一个 INSERT … SELECT helper，并要求恰好一行。
if err := insertCommandActionAudit(ctx, tx, event); err != nil {
	return fmt.Errorf("insert command action audit: %w", err)
}
```

```sql
-- 错误：rejected 只信任 handler 较早读取的状态。
where mi.monitoring_instance_id = $3

-- 正确：写入快照再次执行可信状态安全门；状态已变化时 INSERT 0 行并 fail closed。
where mi.monitoring_instance_id = $3
  and mi.archived_at is null
  and mi.binding_status = '已绑定'
  and mi.monitoring_status <> '暂停'
```

```go
// 错误：领域类型未来增加字段时会自动进入 handler JSON。
type commandAuditActionResponse struct {
	Actor *commandaudits.ActorIdentity `json:"actor"`
}

// 正确：handler 自有 DTO，逐字段复制公开 allowlist。
type commandAuditActorResponse struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}
```

## MonitoringInstance 生命周期、永久归属与在线证据

### 范围与公开接口

监控实例永久属于 `vps_id` 指定的一台 VPS。只允许 VPS 详情的 scoped create 创建；普通集合 POST、关联已有实例、跨 VPS 转绑、解除归属、监控单独归档/恢复归档/永久清理入口均关闭。

实例资料是创建时从 VPS 复制的独立副本，不随之后的 VPS 编辑同步。region/city/provider 未知可为空，显示层使用“未知”而不持久化占位词。scoped create 的旧省略/空串继续继承，显式清空使用排序去重的 `clear_fields`（仅 region/city/provider），其兼容摘要与重放合同见 [资产合同](assets.md#vps-scoped-monitoringinstance-creation)；关联备注默认为空，历史资料不自动清洗。

- `GET /api/monitoring-instances?scope=active|retired|all`：默认仅管理中 VPS 的当前待接入或已接入实例；退役历史通过 VPS 关联历史和 `retired` 查询。
- `GET /api/monitoring-instances/{id}/management-review` 只提供适用的退役资格；已退役禁止新的退役转换。
- `POST /api/monitoring-instances/{id}/lifecycle/retire` 要求非空原因及 `Idempotency-Key`。同一请求重试回放原结果；同键不同请求冲突；新键重复退役冲突。
- `POST /api/monitoring-instances/{id}/binding/reset` 是显式重新接入：沿用实例 ID，下一次 enrollment 创建新会话/阶段。所属 VPS 必须管理中，且不能存在另一当前实例。
- Record 返回 `vps_id`、`vps_lifecycle_status`、`is_current`、`ever_connected`、`last_trusted_online_at`；归档由所属 VPS 派生。

### 状态合同

- 生命周期只有 `待接入`、`已接入`、`已退役`。已确认身份后的首次可信实时心跳即转已接入，不要求性能样本。
- 运行控制独立为 `启用`、`维护中`、`暂停`。维护继续采集并抑制相关告警；暂停停止采集但保留最小在线证据。
- 每台 VPS 最多一个非退役实例，由数据库部分唯一索引保证。不可转移所有权由数据库约束保证。
- 退役、重新接入及归档将旧会话降为 `evidence_only`，保留 token 身份、指纹摘要、开始/结束时间及在线证据；旧会话不能恢复采集和命令权限。
- 退役清除待执行命令并写 `cancelled` 永久审计；管理关闭运行异常保留关闭原因，不伪造自然恢复或发送恢复通知。恢复不重放命令。
- 重新接入将实例置为待接入、启用，清除当前绑定并开启新阶段；`ever_connected` 和可信最后在线事实不可重置。
- 原始心跳保留期不影响安全计时。实时证据使用 Center 收到时间和独立去重标识，回填、重复标识和 Agent 自报时间不能刷新归档安全时钟。
- 暂停、维护、待接入、绑定待确认或无可信在线证据时，查询投影不得将健康显示为正常。
- Target 的 `lifecycle_status=active|retired` 与 `run_status=启用|维护中|暂停` 分离。`GET /api/targets?scope=current|retired|all` 默认 `current`：仅当前工作集的 active Target；`retired` 返回全部退役对象，`all` 返回完整当前与历史对象，历史查询不套用当前 VPS 关联过滤。非法 scope 返回 400，不接受旧 `archived` 状态别名。
- Target 显式动作沿用 `POST /api/targets/{id}/runtime/archive`（置 retired + 暂停）和 `/runtime/restore-to-paused`（置 active + 暂停）；动作重算共享依赖并校验 preview digest/确认。恢复不重开服务、域名关联，不启用探测；退役状态禁止普通维护、暂停、恢复运行操作。历史列表必须提供显式恢复入口。
- 创建服务、域名或关联已有对象时，Target 是否接受当前关联只按 `lifecycle_status` 判断；`retired` 返回 409，即使对象本身为暂停、退役或未知。失败不留下新对象或关联。服务、域名对象状态的独立修订不恢复探测，也不重开或结束关联。
- 直接运行控制动作增加 `control_revision`，即使重复设置相同值，也保护用户后续设置不被先前 VPS 维护结束覆盖。
- 资料字段（`group`、`labels`、`note`）的并发令牌是 `metadata_updated_at`（迁移 `0073` 回填为既有 `updated_at`，非空，默认 `now()`）。`PATCH /api/monitoring-instances/{id}` 的 `If-Match` 只与它比较，资料写入同时推进 `updated_at` 与 `metadata_updated_at`；同步批次、在线信号、事件摘要、运行控制等写入只推进 `updated_at`，不得让资料编辑因心跳而 409 `metadata conflict`。别人先写入资料时旧令牌仍返回 409，不写入。

### 监控详情在线证据流

- `GET /api/monitoring-instances/{id}/runtime-stream` 是同源、持续会话授权的 WebSocket。可选 `include_samples=false` 仅订阅在线证据；省略或 `true` 保留原 `host_sample` 格式与采样订阅，非法值返回 400。
- 新消息固定为 `{"type":"online_evidence","monitoring_instance_id":"…","last_trusted_online_at":null,"read_at":"…"}`；两个时间均为 RFC3339，可信在线时间允许 null。建立连接后立即发送，此后每 5 秒发送，不依赖采样到达或采集控制状态。每次用同一数据库查询读取实例持久化 `last_trusted_online_at` 和数据库实际当前时间 `read_at`，不得用进程时钟或样本时间替代。
- 在线证据包含仅在线证据会话推进的事实；它不恢复采样或命令权限。采样仍执行当前实例绑定、指纹、绑定代际、观测/接收时间及浏览器会话校验。仅在线证据连接不启动采样订阅。
- 单一发送循环串行写入全部消息，持续会话 watcher 不受采样繁忙或慢写影响。会话失效、实例不存在或任一权威读取错误关闭连接；不保留一个继续提供过期证据的连接。新消息可被旧前端忽略，不修改 Agent 协议、数据库结构、心跳超时策略或事件通知规则。
- 回归须覆盖初始与周期消息、无样本/暂停/仅在线证据会话、nullable 在线时间、数据库时间来源、会话失效与数据库错误关闭、实例删除、采样身份与代际拒绝。投影须在真实 PostgreSQL 上验证；handler mock 不能替代持久化可信事实与数据库时钟证据。

### Target 观测新鲜度后端投影

- `TargetRecord.observation_freshness` 与 Dashboard 的 Target 摘要使用同一个服务端投影；它独立于 `current_health_status` / incident，不会自动创建、恢复或修改 incident。
- 当前可见且运行 `启用` 的 Target 按全部 enabled ProbeItem 覆盖判断：任一 enabled probe 过期即为 stale；同一 probe 任一执行者有合格实时结果即可。无 enabled probe 为 `uncovered`，从未有 Target 成功/失败历史的对象整体仍为 `unobserved`。
- 每个 probe 的期限为 `max(3 × 实际生效频率, 60 秒) + timeout_seconds`。实际频率复用 Agent plan 的 type/label 覆盖优先级；`freshness_reset_at` 划分 Target/Probe 代际，旧结果保留作历史但不能跨 reset 证明当前 fresh。`observed_at` 以 Center 收到时间封顶。
- Target 从暂停或维护实际进入 `启用` 时才开启新的观测代际；VPS 维护只有在最后一个仍有效的、未被 revision 取代的 hold 实际恢复目标为 `启用` 时才重置 `freshness_reset_at`。重置时间取已取得图锁和目标行锁后的数据库实际墙上时钟；重复/无变化、较早共享 hold 结束或被后续直接控制取代的结束不得重置。ProbeItem 重新启用、种类或配置变化也在受保护写入边界取实际墙上时钟重置；频率/超时及目标 metadata 变化不重置。
- `stale_target_count` 只计当前可见、启用、已有历史且至少一个 probe stale 的对象；pending 或无历史对象不混入过期集合。读取配置、频率或投影异常必须报错，不以 fresh 或零计数兜底。

### 验收

覆盖不可转移归属、一个当前实例约束、默认列表排除退役/归档、退役重试幂等性与新请求冲突、旧会话仅保留在线证据、显式重新接入同 ID 新会话、命令取消审计、目标生命周期与控制分离、维护/暂停/未接入不冒充健康。归档连续 180 分钟检查和事务边界由资产生命周期合同定义。

## CPU 局部缺测与告警

- usage/iowait/steal 是唯一 CPU 速率组，不含 load 或容器 CPU。原始读取、stream、聚合与告警共同检查 `cpu_rates_valid` 与三值有限 `[0,100]`；nil legacy 保留范围内数值但不宣称已验证。false 不改变在线或生命周期，内存、网络、磁盘等仍正常消费。
- bucket 的样本总数计所有 host rows，CPU 平均只计可用 CPU；整桶 CPU 不可用为 null，真实有效零为 0。latest/recent HTTP 和 WS seed/append 在对外副本中将非有限 CPU 分量替换为可编码的 0 并显式 false；有限分量保留，数据库原值不重写，不能在替换后反判 true。
- 心跳告警默认仍以 5 秒逻辑间隔、12 个缺失间隔计算，关注/告警/严重分别为 60/120/240 秒；它是告警策略而非 Agent 实际同步周期。新 Agent 每 3 秒同步，旧 Agent 每 5 秒同步，均可使用现有恢复证据窗口；已有全局或标签自定义的间隔与阈值不重写，墙钟时间保持不变。
- 资源压力按本次评估的当前主机采样档位判断证据，使用与 Agent plan 相同的标签覆盖顺序：首个匹配标签且提供主机档位的规则获胜。每次完整评估及 CAS 重试重新读取配置；读取失败或非法档位不写事件、不发通知，heartbeat-only 不增加此读取。当前档位不是历史采样频率的追溯证明：调慢可放宽现存样本缺口的接受程度，调快可使窗口变为 unknown。
- 15/30 分钟资源窗口以不晚于评估时刻的最新原始观测为锚点；独立查询取回最近 30 分钟及必要的左边界前驱，不扩大磁盘/inode 和趋势的 recent 查询。档位间隔 `T` 只允许 5s/1m/5m/15m/6h；高频档对新 Agent 虽为 3 秒采样，证据上限仍按 5 秒计算以兼容旧 Agent。缺口及时效上限为 `G = 2*T + 10ms`（相等可用）；最新观测超过 G、未来锚点、窗口不足、无左边界证据或中间缺口超过 G 均为 unknown。必须覆盖完整窗口且至少有两个不同观测时刻；`T` 大于窗口时不能判断，因此 6h 不创建、降级或自然恢复资源持续事件。
- 有精确左边界时不再取更旧前驱，否则使用最近前驱时间戳的全部行验证覆盖和 CPU 有效性。平均值和内存最小值只统计窗内行，不混入前驱；同时间戳重复行不增加覆盖长度。active 按时间戳分组，有实时未抑制行时只消费这些行，仅含维护/回填行的时间点构成覆盖断点，不能删除后桥接两侧。CPU 分支要求独立窗口的全部必要 CPU 组可用，不能过滤 false、越界或非有限值伪造证据；非 CPU 分支只要求完整覆盖。
- 5m/15m 等低频仍可按档位评估，但窗内只有一个不同时间戳时，每个候选的完整数值条件必须同时在窗内统计和边界前驱的独立统计上成立（包括 memory critical 的百分比及 available-memory 条件）。摘要只显示窗内统计；旧点低、最新单点高不能证明持续压力。所有 critical 条件先于 alert，再于 notice；同为 critical 时摘要优先级固定为 CPU、load、memory、iowait，较轻异常不能遮住严重 iowait。
- 资源压力的已有 critical 使用原始 30 分钟恢复窗口，notice/alert 使用原始 15 分钟窗口；恢复允许维护/回填原始证据但抑制通知。覆盖或 CPU 可用性不足时，已有 incident 原记录、摘要和时间保持不变，只允许未受抑制且由完整非 CPU 证据确证的严格升级。没有 active 候选不等于安全：恢复所需窗口的当前统计及单点窗口的边界统计都不得支持压力；critical 恢复同时检查 15/30 分钟条件。单点边界仍支持比新候选更高的等级时不降级。非 critical 最近 15 分钟完整可用时，更早 CPU 缺测或不足 30 分钟不阻止同级更新或合法降级。最新时间点受抑制时不新建或升级；对象维护、暂停、退役的行政关闭仍优先，不伪装成自然恢复。
- 趋势按指标独立加权：load 使用正 host 权重；iowait/steal 使用范围内非空 average 和正 CPU 有效权重。权重沿用 `max(0,count-backfilled-maintenance)`，legacy CPU count 各自回退原 host count；host 权重为零不能抹去有效 CPU 日。无权重的任一基线保持 nil，不生成零基线。
- CPU 趋势当前值要求至少三条、正跨度且全部 CPU 可用。自然恢复要求原 30 分钟跨度、当前 CPU 全可用及三个基线均非空；未知必要指标时仍只允许不受抑制的非 CPU 严格升级。回填不追发通知。

### 告警评估读取范围

- 线上按实例排队的同步评估仍逐次检查心跳、磁盘、inode 和当前策略。主机 24 小时趋势与最近七个完整 UTC 日基线在首次评估、此后间隔满 60 秒的下一次同步时一起读取。期间保留已有趋势事件，不改评估时间、不补发通知。趋势变化可能延后到下次到期评估，间隔内已回落的短时变化可能不触发长期趋势事件。实时告警和 Target 周期不变。
- 实例重新绑定、UTC 日期切换、时钟回退、有效采样档位或阈值变化时重新计算。投影提交失败不推进评估时间，投影冲突重试完整重读。投影提交后的通知回执单独写入，回执写入失败不撤销已提交的趋势判断，也不会因此重新发送通知。进程重启后首次同步重新评估。
- 上次与当前均无资源压力事件、最新观测时间相同且上次窗口含完整左边界或必要前驱时，只在最近一小时的追加写入范围内核对实际记录数。范围从已读取的最早时间戳到当前评估时间，包含两端重复采样。证据未变化时可跳过重复的健康窗口计算。排队期间的新样本、同刻写入及窗口内迟到回填仍触发资源重评。前驱查找只定位最近的时间，再读取该时刻所有采样。

- 磁盘和 inode 共用近 30 分钟的首条主机观测。先按观测时间、实时优先、接收时间与稳定行标识选出最新行，再使用其维护或回填语义。资源压力仍读取其独立的 30 分钟窗口和必要前驱，只读取窗口判定使用的字段。
- 主机 24 小时趋势读取最新行的抑制状态、有效时间跨度、样本数和指标摘要。最新行在应用抑制过滤前选择；维护及回填样本不计入当前趋势统计。同时间戳的原始样本继续分别计数，全部 CPU 可用性的要求与最近七个完整 UTC 日的基线权重不变。
- Target 在原 6 小时范围内按 ProbeItem 和执行监控实例读取序列头、完整的领先失败次数及连续成功证据。TLS 使用各序列最新观测。24 小时延迟趋势读取最新行的抑制状态和各 ProbeItem、执行实例的成功延迟摘要。保留跨点严重度、全序列恢复条件以及回填和维护的通知抑制规则。

## 模型层关键不变量

> 来源：当前代码与 `docs/design/product-and-architecture.md`。本节承接原根规范中的模型不变量；历史架构仅作背景。**任何 SQL / 仓库 / 服务改动都必须先验证这些不变量没被破坏**。

- **VPS 是主服务器控制面对象**，拥有 provider identity、业务生命周期、用途、续费 / 迁移 / 归档决策、账单证据及服务 / 域名上下文；`vps_assets.lifecycle_status`、`usage_tags[]`、`renewal_decision` 是人工业务状态的唯一来源。
- **Subscription 是 VPS 范围内的账单事实**，价格、币种、计费周期、续费日期、自动续费、付款方式和备注服务于 VPS 决策；legacy/internal `status` 不得成为第二套面向用户的业务状态。
- **MonitoringInstance 永久属于一台 VPS**。从 VPS 详情创建实例，从 VPS 派生显示名、provider、位置、labels 与 note；禁止孤立创建、共享、转绑和解除所有权。关联记录保留历史，当前资格由生命周期派生。
- **结束使用并归档 / 退役从详情管理入口发起**，必须经过显式 preview、用户确认和 audit，才可联动运行时或账单事实；不得由普通 Subscription / MonitoringInstance CRUD 反向改写 VPS 业务状态。

1. **MonitoringInstance = agent 接入后的运行观测对象**。同一台机重装系统后可保持同一个 MonitoringInstance（保留 `monitoring_instance_id` 与历史时间序列）；重装或重新接入创建新会话/阶段并保留旧阶段指纹摘要、起止时间和观测；资源回收后重新购买创建新的 VPS，不能转移旧监控身份。指纹变化通过 `binding_status = '指纹变更待确认'` 进入 `pending_binding_*` 字段（见 `monitoring_instances` 表与 `internal/center/enrollment/`）。
2. **Target = 一个可观测入口**，地址 (`host` / `base_port`) 属于 Target；`ProbeItem` 仅描述**如何观测**它（探针种类、频率档、超时、配置），不再额外存地址。Target 与 ProbeItem 是 1:N，删除 Target 级联清理 ProbeItem (`on delete cascade`)。
3. **探针种类只有 `tcp` / `http` / `tls`**（`internal/contracts/agentapi/types.go` 中的 `ProbeKind*` 常量）。`https` 不是独立种类，而是带 TLS 配置的 HTTP 观测。新增种类必须先获得基线批准，并同步更新设计文档与契约包。
4. **健康状态 (`current_health_status`) 是派生量**（`正常 / 关注 / 告警 / 严重`），由 incident service 在写后计算并回写；**不要直接接受外部 API 的健康字段写入**。
5. **MonitoringInstance 生命周期是接入/收尾事实，不是 VPS 业务状态替代物**。VPS 工作台与 MI 详情受控动作复用事务内转换和事件；普通 metadata 不得冒用恢复事件。任何 MI 动作不反向改写 VPS 三轴。
6. **维护模式 (`monitoring_status = '维护中'` / `'暂停'`) 是 runtime control，不是健康状态**。维护期间观测照常落库（`maintenance_context = true`），但 incident / notification 处理需识别该上下文（参考 `store/monitoring_instances.go:74-77`、`incidents/service.go`）。暂停、维护、退役或归档 MonitoringInstance 不应保留当前 active incident 投影；已有 active incidents 以管理动作关闭，保存原因、`natural_recovery=false`；禁止伪造 recovered 自然恢复事件和恢复通知。
7. **先提交原始观测，再评估投影**：handler 经 `internal/center/syncing/` 原子提交 heartbeat / host sample / probe observation 后，调用 post-sync hook；`incidentSvc` 同时提供周期 worker 收敛。不得在 raw-ingest transaction 内发送通知，也不得用 post-sync 评估失败反转已提交的 sync 成功结果。具体 provenance、重复批次与 CAS 规则见后续场景。
8. **回填观测 (`is_backfilled = true`) 必须落库但不得触发实时告警**。请求路径仍旧 `insert`（参见 `store/sync_batches.go:188`），但 incident service 在 select 阶段对历史数据的处理需带条件分支。**不要在 incident 判定里忽略 `is_backfilled` 字段，也不要在写路径里干脆丢弃这条数据**。
9. **notification_records.channel 是真实发送通道，不是 evaluator 默认值**。`incidents.NotificationChannel` 当前只允许 `telegram` / `feishu` 作为生产通道语义；Feishu-only 发送只写 `channel='feishu'`，Telegram+Feishu 混合发送必须按 channel 写多条 record，单个 channel 失败只能把该 channel 标为 `failed`。通知策略关闭、维护/回填抑制或无可用 channel 时写 `suppressed`，但不能把 Feishu-only 或 mixed delivery 误记成 Telegram-only。
10. **告警回执与结果未知**。Telegram `sendMessage` 成功回执会回显正文，按 64 KiB 上限读取；飞书仍为 4 KiB。仅在 HTTP 2xx 且完整、单一的 JSON 回执确认成功（Telegram `ok=true`、飞书 `code=0`）时记 `sent`。发出后断连、超时、回执超限或无法确认结果时，日志以不含凭据、正文或原始响应的 `notification provider outcome unknown` 区别于临时失败和明确拒绝；告警记录仍为 `failed`，不代表已确认漏送，不自动重发。

## Scenario: Replay-safe latest reads and incident projection row-version CAS

### 1. Scope / Trigger

- Trigger：修改 sync batch disposition、host/probe/heartbeat/IP-quality 的 latest/current 查询、incident snapshot/evaluator/writer、对象 summary 更新，或 current APP ACL/migration convergence。
- 目标：live/backfill 任意到达顺序都得到同一 current 事实；旧 incident evaluation 不能晚写回退新投影；生产 exact-current 数据库不因本修复被要求重建。

### 2. Signatures

- `syncing.ResultDisposition`：闭合值 `recorded | exact_duplicate | suppressed | deferred`；v2 `Result` 同时携带 session/producer/sequence/digest/retired floor acknowledgement，详见 [Agent 同步合同](agent-sync.md)。
- latest SQL ordering：`observed_at DESC, is_backfilled ASC, received_at DESC, stable_row_key DESC`；host/probe/heartbeat 稳定键为各自 `id`，IP-quality 为 `report_id`。
- snapshot：`GetObjectRowVersion(ctx, ObjectType, objectID) (string, error)`，固定读取 monitoring instance 或 target 的 `xmin::text`。
- mutation：`IncidentMutation.ExpectedObjectRowVersion string`；typed conflict 为 `incidents.ErrIncidentProjectionConflict`。
- 写事务先取得资产图共享锁并校验来源可写，再对固定对象表执行 `SELECT xmin::text ... FOR NO KEY UPDATE` 比较版本，匹配前不得改写投影。锁与[保留任务](retention.md)的外键读取兼容。

### 3. Contracts

- `agent_replay_states` 的持久退休 floor 与 `agent_batch_receipts` 有界 digest 收据共同阻止重复 raw append；只有 `recorded` 运行常规 post-sync incident 处理。`exact_duplicate`、`suppressed`、`deferred` 不重复评估；暂停/维护/退役/归档对象的行政恢复仍由生命周期操作和 incident sweep 收敛。超窗口 `deferred` 可以提交独立 live/control，但不写事实、执行命令或返回 plan。
- 所有 current/latest consumer 必须优先事件时间，再 live-over-backfill、接收时间与稳定主键；Go normalizer 使用相同前三项的 stable sort，完全同值保留 SQL 稳定键顺序。历史 analytics 不得被误改为只保留 latest。
- 每次 incident attempt 先读取 opaque object row version，再读取对象、active incidents、settings 与本轮所需的 raw facts（见上文告警评估读取范围）；token 不解析、不排序、不持久化，也不进入日志、API 或 event payload。
- 周期巡检沿用当前可见范围和顺序枚举 ID，逐对象重新读事实。Target 仅需管理状态，不依赖页面探测新鲜度。每次完整实例评估从同一份有效设置读取阈值、通知策略、采样档位和标签覆盖，冲突重评重新读取。每次 recorded 的独立评估、回填来源、恢复证据和空投影的版本保护保持不变。
- `alerts.projection_conflicts` 按 `post_sync`、`periodic` 和 `monitoring_instance`、`target` 分四组。每组从本次启动累计 `conflicts`、`retries`、`exhausted`，首次冲突计一次重试，再次冲突计一次耗尽并记录 `last_exhausted_at`（尚未耗尽为 `null`）。各组合计与原总数一致，日志限频不影响计数。来源表示遭遇版本冲突的评估方，不能据此判断并发写入者。HTTP `sync.conflicts` 另计。
- writer guard token 不匹配时，在 active delete/upsert、event insert、summary update、notification append/dispatch 和 commit 之前返回 typed conflict；成功 mutation 才替换 active set、写 events、更新 object summary 并自然推进 `xmin`。
- 周期心跳巡检没有既有或新心跳事件、状态变更和通知时，按写入时相同的活动事件及绑定采样证据检查持久化健康、计数和首要问题。汇总一致则只读结束，保留其他活动事件及对象版本；不一致仍用本轮原始版本保护修复。已有心跳事件、行政关闭和同步后完整评估不走此捷径。
- service 对首次 typed conflict 只做一次完整重读/重评；retry 时间使用 `max(originalTriggerTime, serviceNow)`。第二次 conflict 脱敏、60 秒按对象类型限频记录并安全 yield，已提交 sync response/plan 仍返回成功。实例心跳由后续巡检或实时同步重评，磁盘、资源和主机趋势依赖后续完整评估，短暂变化可能错过，不承诺补发。
- inactive object 且没有 previous active incident 时不写空 mutation，避免每轮无意义推进 `xmin`。对象在枚举后、fresh Get/row-version 读取前，或完整评估后、writer guard 前被删除，都必须通过稳定 missing-object classification 安全 yield；普通 repository error 与未分类 `pgx.ErrNoRows` 保持 `errors.Is` 并 fail closed。
- notification dispatch/append 只在 mutation commit 成功后发生；CAS 不宣称外部 exactly-once，但 stale/duplicate mutation 不得主动增加 event 或 notification record。
- 已排队的同步评估在每个对象开始评估时取当前时间，纳入等待期间到达的样本和实时心跳，不把恢复时间倒记到触发批次的接收时刻。保留原触发批次的回填抑制和事件来源。
- 同步任务的渠道仍顺序发送，单渠道 10 秒上限还受[任务剩余预算](agent-sync.md)限制。发送截止后在同一租约内用预留的短时预算追加各渠道实际结果，保留先前成功渠道，结果未知不重发。服务停止仍取消收尾；周期扫描等其他调用不得越过原取消或冻结边界。
- 同一批次有多个告警决策时，发送预算耗尽即停止后续决策。读取渠道配置时耗尽预算且未取得渠道结果，不为该决策补写默认 Telegram 失败或抑制记录。已实际取得的渠道结果仍在收尾阶段一并保存，包括超时的飞书投递。
- incident row-version guard 本身不新增 schema revision；C80 的协议迁移是独立的已注册 exact successor，见 [APP 当前迁移合同](platform/app-acl-current.md)。未知 future migration 仍 fail closed，不能借 incident 修复偷偷新增 ACL 或现场 GRANT。base monitoring instance/target 的既有 runtime table SELECT/UPDATE 足以完成 token guard 与 summary update，column ACL 必须仍为零。

### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| live/backfill 同 `observed_at` | live 胜出，不受 arrival order 影响 |
| provenance 相同、`received_at` 不同 | 较新 received row 胜出；稳定键不能越级覆盖 |
| exact same provenance/time | stable row key 决胜，结果确定性 |
| exact duplicate sync | raw/events/notifications 不变，post-sync skip；独立的新 live sequence 仍可推进可信在线时间和对象 row version |
| old mutation token 与 current `xmin` 不同 | typed conflict；零 incident/event/summary/notification 副作用 |
| unrelated object UPDATE 推进 `xmin` | 安全 false conflict；完整重读后再评估，不盲重放旧 mutation |
| 两个 writer 同持旧 token 并发 | object `FOR NO KEY UPDATE` 串行化；先提交者成功，等待者比较新 token 后 conflict |
| pre-evaluation read 或 writer guard 返回稳定 object-not-found classification | safe yield；周期 sweep 继续下一对象，零 DML/event/notification |
| empty row-version / unsupported object type / ordinary DB error | fail closed；普通 error cause 保留，不得误归类为对象删除 |
| previous exact-current DB 加 future migration | rebuild-required 且 durable state 不变；本任务不建立 successor |

### 5. Good / Base / Bad Cases

- Good：live T2 后收到 backfill T1；raw facts 都保留，但 latest、active incident、health summary 与通知保持 T2 结论。
- Good：A/B 同读 token N；B 先提交并推进对象 row version，A 从 guard 等待恢复后看到新 token 并在任何 DML 前冲突。
- Base：没有竞争时，token 匹配，incident replacement、events 与 summary 在一个事务提交；通知随后独立追加。
- Bad：latest 只按 `observed_at, id` 排序；相同事件时间下晚到 backfill 或高键旧 receipt 会覆盖 live。
- Bad：先 delete active incidents 再比较 token；即使最终返回 conflict，也已破坏 current projection。
- Bad：把 token 放进 `state_change_events.payload`、日志或 API，或把 `xmin` 当可排序业务时间。
- Bad：为了获得 CAS 加 `updated_at` migration 或 current ACL successor；生产 exact-current 会在 DDL 前要求 rebuild。

### 6. Tests Required

- strict PostgreSQL 16 actual-row test 必须覆盖 backfill-first/live-first 两种顺序，并对 host/probe/heartbeat agent-version/IP summary/IP latest report/asset decision consumer 证明 backfill、received-at、stable-key 三层独立区分力；不能只做 SQL substring/fake rows。
- store/service tests 覆盖 `recorded/exact_duplicate/suppressed/deferred`，证明只有 recorded 执行常规 post-sync，且 committed response/plan 不被 projection conflict 反转。
- incident writer unit tests 必须验证 guard 在投影写入之前，并覆盖 match、mismatch、missing/empty/unsupported、零 DML/commit/token leakage。
- PostgreSQL 16 实时信号在完整评估首次提交前推进版本，健康巡检在重评提交前完成，磁盘告警应只提交和通知一次；已有非心跳事件时重复健康巡检不推进版本，汇总漂移仍能修复。
- strict direct-runtime PostgreSQL 16 CAS test 必须覆盖 monitoring instance 与 target：重叠 writer 在 object guard 上确定性等待、先提交/后 conflict；无关 runtime object UPDATE 的安全 conflict；active/summary/events/notification payload/records/token 在 stale attempt 前后守恒。owner 只 seed/read/assert，生产操作使用 direct runtime role。
- service/store tests 覆盖一次 retry、第二次安全 yield/限频、fresh monotonic retry time、inactive empty no-op、枚举删除、writer-guard 删除、普通 DB/未分类 `pgx.ErrNoRows` 负控、notification-after-commit；direct-runtime PostgreSQL 删除窗口必须覆盖 MI/target 并证明对象/incident/event/notification 零副作用。
- migration regression 必须证明 previous exact-current + future migration 返回 rebuild-required/no mutation；migration/schema/current ACL diff guard 必须为空。

### 7. Wrong vs Correct

```sql
-- Wrong: arrival/key order can let an older backfill win.
order by observed_at desc, id desc

-- Correct: event time, live provenance, receipt time, then stable key.
order by observed_at desc, is_backfilled asc, received_at desc, id desc
```

```go
// Wrong: destructive projection replacement happens before stale detection.
replaceActive(ctx, tx, mutation.Active)
if currentVersion != mutation.ExpectedObjectRowVersion { return ErrIncidentProjectionConflict }

// Correct: lock and compare first; no side effect exists on conflict.
currentVersion := selectObjectRowVersionForUpdate(ctx, tx, mutation.ObjectType, mutation.ObjectID)
if currentVersion != mutation.ExpectedObjectRowVersion { return ErrIncidentProjectionConflict }
replaceActive(ctx, tx, mutation.Active)
```

## Scenario: Heartbeat incident policy and stable live recovery

### 1. Scope / Trigger

- Trigger：修改 heartbeat incident evaluator/service、settings-backed policy、heartbeat receipt snapshot 查询、心跳通知正文、`0063_tune_heartbeat_incident_policy.sql` 或对应 current APP ACL fragment。
- 目标：periodic 与 post-sync 使用同一持久化策略精确判定失联，只用服务端确认的稳定实时心跳恢复，并保持 settings/CAS/通知/迁移边界 fail closed。

### 2. Signatures

- `HeartbeatIncidentPolicy` 是必填显式值，包含 heartbeat interval、missing threshold、recovery successes（当前固定 3）与 max recovery gap（当前固定 `2 * interval`）；evaluator 不得保留 variadic threshold 或硬编码 3 的兼容 fallback。
- `SnapshotReader.ListRecentLiveHeartbeatReceipts(ctx, monitoringInstanceID, startedAt)` 只返回有界的 `SyncBatchID` 与服务端 `ReceivedAt`。
- `syncing.MaxBatchItems = 256` 是 Agent sync handler 与恢复查询共用的单批集合上限；有效 HTTP heartbeat carrier 固定为 `1..MaxBatchItems`，同一请求内每个 heartbeat 必须使用相同 `sync_batch_id`，不得在两处复制 256。

### 3. Contracts

- `N` 是首次事件边界：`N <= missed < 2N` 为关注、`2N <= missed < 4N` 为告警、`missed >= 4N` 为严重。默认 `N=12`；自定义 `N=20` 的精确边界是 20/40/80。
- Center 重启时按实例等待 Agent 重新连接。以 PostgreSQL 时钟计算上次接收检查到 HTTP 监听就绪的间隔，按间隔的两倍加 30 秒等待，最短 30 秒、最长 330 秒，覆盖普通离线重试的 300 秒上限和 30 秒调度余量。`state_change_events` 中 `center/heartbeat-recovery` 的启动记录在重置接收健康时保留上次检查时间，监听成功后在开始处理请求前保存各绑定的截止时间。未成功监听的启动不消耗恢复机会。同一实例未重新连接时再次重启，保留首次截止时间，包括已过期的时间。不能改写真实心跳或以此延长归档所需的连续健康证据。
- `center/heartbeat-recovery` 记录只供 Center 内部恢复使用，不进入事件列表、工作台最近事件或事件统计。
- 列表和详情的可选字段 `heartbeat_reconnect_until` 为该实例尚未收到新实时心跳时的截止时间。仅未来值表示正在等待。历史回填不能解除等待或推进失联计时。收到当前绑定的新实时心跳后解除等待，使用服务端实际接收时间判断后续失联。维护、暂停、退役及归档仍按原管理规则处理。
- 定时扫描和同步后评估均在等待期间保留已有心跳事件，不新建、不升级、不恢复。到期仍未重新连接时，从截止时间计算缺失周期。例如 5 秒间隔、N=12、等待 330 秒时，首次关注、告警和严重分别最早发生在就绪后 390、450、570 秒。旧事件保留开始时间和已有级别，只有更高级别才升级。截止时间不能作为恢复证据。其它告警维度继续独立评估。
- periodic sweep 与 `AfterSuccessfulSync` 必须通过同一个权威 resolver 读取 persisted policy。settings read/decode/validation error 返回内部评估边界且不产生新的 heartbeat mutation/notification；periodic 返回该错误，公开 `AfterSuccessfulSync` 因 sync 事实已提交而记录稳定日志并返回 `nil`，交给 periodic 后续收敛，避免 Agent 重试命中 `exact_duplicate` 后永久跳过 post-sync。CAS retry 必须重读 record、active incidents、settings、notification toggles 与 recovery receipts。
- 非空 heartbeat carrier 全为 `is_backfilled=true` 时，公开 post-sync full attempt 必须跳过 heartbeat start/escalate/recover 并保留 active heartbeat incident，但同批其他维度仍按既有 provenance 规则评估；空 carrier 为兼容 fixture 正常评估，mixed/live carrier 也正常评估。CAS retry 保留首次触发 provenance，但仍重读上述事实与策略。
- settings 校验必须限制 `seconds * time.Second`、`2 * heartbeat interval` 与 `4 * N` 的平台安全上界，domain policy validation 也拒绝越界直接构造；missed-interval 转换必须饱和，不能因 `int` 宽度回绕。
- active heartbeat incident 只在 `started_at` 之后收到 3 个不同 `sync_batch_id` 的 non-backfilled live receipts 后恢复；排序和 gap 均使用服务端 `received_at`，相邻 gap 必须 `<= 2 * heartbeat interval`。1/2 个 receipt、duplicate batch、backfill、pre-incident、超 gap、query error 或单纯提高阈值都保留 active incident。
- PostgreSQL reader 必须先建立 `recent_live AS MATERIALIZED`：限定 monitoring instance、`received_at > started_at`、`is_backfilled = false`，按 `received_at desc, id desc` 排序，并在任何 WindowAgg/去重前 `limit $3`；arg3 固定为 `3 * syncing.MaxBatchItems = 768`。随后才按 `sync_batch_id` 去重并最终 `limit 3`；只 scan batch ID/received time，所有 query/scan/iteration error 用 `%w` 保留 cause。每个 accepted batch 最多 256 条 heartbeat，因此 768 行足以包含最近三个批次的证据；同时间戳以 `id` 稳定决胜，不假设时间唯一。绕过 ingress 上限的 legacy/direct write 至多令查询少取 distinct batch、延迟恢复，不能制造恢复，保持 fail closed。严格 PostgreSQL 证据必须先对大历史 `ANALYZE`，再以 `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)` 递归证明 heartbeat relation 使用 `idx_monitoring_instance_heartbeats_live_received` 的有序 `Index Scan` / `Index Only Scan`；禁止该 relation 的 Seq/Bitmap 路径，并固定约束 scan rows×loops、filter removals 与 shared hit/read blocks。既有 latest/current ordering 不得改变。
- 心跳缺失按实例独立判定。Center 接收证据只补充摘要，同时缺失的实例数不参与判定。接收检查恢复不能解除心跳事件。沿用实际缺失计时区间 `(当前绑定最后一次非回填心跳的服务端接收时间, 评估时间]`，重连等待到期仍未重新连接时从截止时间起算。只有 Agent 侧时间时保留原判定，接收证据记为不足。
- 使用进程内接收观察的最新快照。检查时间不得晚于评估时间，超过 15 秒失效。区间内最近一次故障明确为同步限流、容量不足、内部处理或持久化失败时，说明同期 Center 曾有接收异常，包括已知但尚未写入健康行的故障。故障之后重新开始且仍有效的连续健康检查可说明检查已恢复。只有连续健康检查覆盖缺失起点且没有同期故障时，才提示检查 Agent 及网络。观察过期、时钟异常、覆盖不足或无法判定时说明证据不足。不将全局故障归因于某台实例，不据此判定主机离线。
- 心跳事件开始和升级时，活动异常、事件及通知使用同一次评估的摘要。同级重新评估缺失时可更新活动摘要，不重发通知或改写历史事件。通知仅在提交后格式化为 `VPS/监控实例：<安全名称或未命名监控实例>（<稳定 ID>）`、事件标签（心跳缺失、心跳缺失升级、心跳恢复）和摘要。名称处理固定为：CR/LF 与控制字符替换为空白、bidi controls 移除、Unicode 空白折叠并 trim；最多 80 个 rune，超限以单个 `…` 结尾且总长仍不超过 80，净化后空值 fallback。Telegram/飞书 dispatch 文本必须与对应 `notification_records.summary` 完全一致。行政恢复继续零通知。
- `0063` 把 `center_settings.incident_defaults` 列默认值改为 12，只将现有全局顶层值 3 更新为 12 并推进 `updated_at`；全局 20/其他值与 `override_rules` 中显式 3 保持不变。partial covering index 固定为 non-backfilled `(monitoring_instance_id, received_at desc, id desc) INCLUDE(sync_batch_id)`，迁移可重复执行。
- `0063` 在 current APP ACL registry 注册 explicit empty fragment；`Privileges` callback 必须非 nil 且返回 nil，不能借恢复查询扩张 runtime privilege。不得修改历史 migration。

### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| missed 为 `N-1 / N / 2N / 4N` | 正常 / 关注 / 告警 / 严重 |
| 第三个 distinct live receipt 到达且相邻 gap 合规 | heartbeat incident 恢复一次 |
| receipt 为 backfill、重复 batch、事件前或 gap 超限 | active incident 保持不变 |
| settings 或 receipt query 失败 | fail closed；零新 mutation/notification，error cause 可追踪 |
| 已提交的 post-sync 内部评估失败 | 稳定日志 + 公开 hook 返回 `nil`；periodic 后续收敛 |
| 非空全回填 / mixed-live heartbeat carrier | heartbeat transition 全抑制且 active 保留 / 正常 heartbeat 评估；其他维度各按自身 provenance |
| interval、seconds 或 N 的派生计算越界 | settings/domain validation 拒绝；零回绕计算或副作用 |
| CAS 首次冲突 | 第二次 attempt 完整重读策略、对象、active 与 receipts 后重评 |
| global 3 / global 20 / override 3 应用 `0063` | 12 / 20 / 3；重复 apply 不再改变数据 |
| post-incident live history 远超 768 行 | exact covering index 有序扫描最多候选上界，WindowAgg/Sort 只消费 inner candidate；扩大旧历史量级不得带来线性 block reads；HTTP 拒绝同请求混用 heartbeat batch ID，若写入绕过单批 256 上限或单 batch ID 约束，证据不足时保持 active |
| DisplayName 含 CRLF/control/bidi、全空或超过 80 rune | 净化/折叠/Unicode 安全截断；净化后空则 fallback，稳定 ID 始终保留 |

### 5. Good / Base / Bad Cases

- Good：自定义 `N=20` 时 periodic/post-sync 都在 19 周期保持正常并在 20 周期首次关注；三个连续 live batch 后恢复。
- Good：长期 active 有数千条相同 batch 历史；查询沿 0063 exact covering index 截取最多 768 行，再 WindowAgg 去重；扩大旧历史量级时 scan rows 和 blocks 保持固定上界，三个最新 batch 的 `received_at` 相同时仍由 `id desc` 稳定返回。
- Base：阈值提高但没有 incident 后的新 live receipts，旧 heartbeat incident 继续 active。
- Bad：post-sync 走旧阈值 3、settings 错误时回退默认值，或用最新一条 heartbeat/Agent observed time立即恢复。
- Bad：通知只写显示名而无稳定 ID，或 dispatch 和 notification record 分别格式化导致正文不一致。
- Bad：把最终 `limit 3` 写在 WindowAgg 之后却没有 inner candidate limit；结果虽然只有三行，数据库仍会扫描/排序长期完整历史。

### 6. Tests Required

- evaluator/service focused tests 覆盖 N/2N/4N、自定义 20、跳级、完整 recovery 负例、真实公开 `AfterSuccessfulSync`、全回填与 mixed/live carrier、settings/receipt error 的内部返回及公开 log+ack、CAS 全量重读并保留 trigger provenance、overflow 拒绝/饱和，以及通知开关/多通道/partial failure/nil dispatcher/行政恢复；通知用例还必须覆盖 CRLF/control/bidi、超长多字节、净化后 fallback，并断言 dispatcher/所有 channel records 逐字一致。
- SQL mock tests 固定 receipt filter/dedupe/order、`recent_live MATERIALIZED`、窗口前 `limit $3`、arg3=768、最终 limit 与 `%w`；strict PostgreSQL 16 必须实际 RUN/PASS，以远超候选上限的重复历史和相同时间戳三批次证明结果。对大历史 `ANALYZE` 后，必须对捕获的生产 SQL 执行 `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)`：递归拒绝 heartbeat relation 的 Seq/Bitmap path，断言 exact 0063 Index/Index Only Scan、scan rows×loops/filter removals/shared blocks 固定有界，并用第二量级旧历史证明读取不线性增长；同时保留 WindowAgg/Sort/input actual rows 不超过 768 的断言。迁移测试还要证明 `0063` 数据保留/default/covering index、runtime existing SELECT 可查询且 APP ACL tuple 不扩张，SKIP 不算证据。

### 7. Wrong vs Correct

```go
// Wrong：事实已经提交后把内部评估错误返回给 Agent；exact_duplicate 重试会跳过 post-sync。
if err := evaluateAfterSync(ctx, batch); err != nil { return err }

// Correct：trigger provenance 进入可重试 full attempt；内部错误稳定记录，公开 hook ack。
trigger := heartbeatEvaluationTriggerForSync(batch.Heartbeats)
if err := evaluateMonitoringInstanceWithTrigger(ctx, batch.MonitoringInstanceID, trigger); err != nil {
    logger.Error("evaluate monitoring instance incidents after sync failed", "error", err)
}
return nil
```

全回填 trigger 只令 heartbeat class 使用 `skip(previousHeartbeat)`；不得跳过 host/target 等其他 class，也不得把 mixed/live carrier 当成全回填。

```sql
-- Wrong：最终 limit 不会限制其前面的 WindowAgg/Sort 输入。
select ... from (
  select ..., row_number() over (partition by sync_batch_id ...)
  from monitoring_instance_heartbeats
) ranked
where batch_rank = 1 limit 3;

-- Correct：先按 covering index 建立 materialized、稳定排序且有界的候选集，
-- 再做 batch 去重；$3 来自 3 * syncing.MaxBatchItems。
with recent_live as materialized (
  select sync_batch_id, received_at, id
  from monitoring_instance_heartbeats
  where monitoring_instance_id = $1
    and received_at > $2 and is_backfilled = false
  order by received_at desc, id desc
  limit $3
)
select ... from (... row_number() over (...) from recent_live) ranked
where batch_rank = 1 limit 3;
```

## Scenario: Administrative incident recovery for inactive objects

### 1. Scope / Trigger

- Trigger: 修改 `internal/center/incidents/service.go`、MonitoringInstance `monitoring_status/lifecycle_status/archived_at` 语义、Target `run_status` 语义、或 active incident mutation / notification 写入。
- 目标：用户主动暂停、维护、退役或归档的对象不再在页面上表现为“当前 active 风险”，保留管理关闭事件解释历史收敛，不写自然恢复事件。

### 2. Signatures

- Service paths: `EvaluateStaleMonitoringInstances(ctx, now)`、`AfterSuccessfulSync(ctx, batch, result)`、`EvaluatePeriodicState(ctx, now)`。
- Repositories:
  - MonitoringInstance repo must provide current record for MI evaluation.
  - Target repo must provide `GetTarget(ctx, targetID)` so every touched-target attempt reloads current lifecycle state before evaluating observations.
- Mutation: 清除当前异常投影并写 `incident_closed_by_management`，保存 `closure_reason`、`incident_id`、`natural_recovery=false`；保留原始异常与通知历史。

### 3. Contracts

- MonitoringInstance inactive states for incident recovery: `monitoring_status in ('暂停','维护中')`、`lifecycle_status='已退役'`、or 所属 VPS 已归档。
- Target inactive states for incident recovery: `run_status in ('暂停','维护中')` 或 `lifecycle_status='retired'`。
- Periodic stale sweep must close existing active incidents for inactive MonitoringInstances instead of silently skipping them.
- `AfterSuccessfulSync` must recover inactive MonitoringInstance incidents before host metric evaluation, so old samples cannot keep disk/resource incidents active after an administrative stop.
- Periodic Target sweep must recover inactive Target incidents and skip probe/TLS/trend evaluation.
- If a touched Target is inactive, `AfterSuccessfulSync` must recover prior target incidents and skip new evaluation for that target. If the Target disappears before the fresh load or writer guard, the attempt must safely yield with no projection/event/notification side effect; observation-only fallback is forbidden because it can recreate incidents for a deleted object. Ordinary repository errors still fail closed.
- Administrative closure writes incident_closed_by_management events and does not call notification append/dispatch. User-initiated stop should not generate a recovery notification storm.

### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| paused / maintenance / retired / archived MI has prior active incident | mutation active is empty; management closure event written; no notification records |
| inactive MI has no prior active incident | no mutation required |
| active MI stale heartbeat | normal heartbeat evaluation still applies |
| paused / archived Target has prior active incident | target mutation active is empty; management closure event written; no notification records |
| touched paused Target has fresh failing observations | administrative recovery wins; no new active probe incident |
| Target getter or writer guard returns stable object-not-found classification | safe yield with zero projection/event/summary/notification side effect |
| Target getter returns an ordinary repository error | fail closed; preserve the error cause and do not retry |

### 5. Good/Base/Bad Cases

- Good: 用户暂停监控实例后，旧 heartbeat/disk active incident 被按“暂停管理动作”关闭，当前异常列表清空。
- Good: 用户归档 Target 后，旧 TLS/probe active incident 被管理关闭，事件流保留收敛说明。
- Base: 正常运行对象继续按 stale threshold、probe failure 和 TLS expiry 生成/恢复 incidents。
- Bad: stale sweep 对暂停对象直接 `continue`，旧 active incident 永远挂在 Dashboard 上。
- Bad: 行政恢复调用通知派发，用户暂停一批对象后收到大量“恢复”消息。

### 6. Tests Required

- Service tests: MI periodic inactive recovery, MI `AfterSuccessfulSync` inactive recovery before metric evaluation, Target periodic inactive recovery, touched Target inactive recovery, all assert no notification records/sends.
- Regression tests: active MI/Target still evaluate normally; MI/Target not-found at fresh read or writer guard safely yields and the sweep continues; ordinary repository errors remain fail-closed negative controls.

### 7. Wrong vs Correct

```go
// 错误：非运行态直接跳过，旧 active_incidents 投影仍留在当前风险列表。
if !shouldEvaluate(record) {
	continue
}
```

```go
// 正确：非运行态先做行政恢复，再跳过实时评估。
if !shouldEvaluate(record) {
	return s.recoverActiveIncidentsForInactiveObject(ctx, objectType, id, now, summary)
}
```

---

## Incident / 通知 vs 业务错误

**重要区分**：

- **业务错误**：HTTP 请求处理 / 仓库读写出错，使用 `error` 返回链路，`writeError` 翻译成 4xx/5xx。
- **incident（异常事件）**：监控实例 / 目标的健康观测结论，是**派生数据**，不是 `error`。它由 `internal/center/incidents/` 的 `Service.Run(ctx)` 异步产出 `IncidentRecord` / `StateChangeEventRecord`，写入 DB 与 Telegram。

请求路径**只**收原始观测、入库；**不要在 handler / service 内把 incident 失败当成 HTTP error 抛回 agent**。incident 评估失败由 `s.logger.Error("evaluate monitoring instance incidents after sync failed", ...)` 记录后继续，不阻塞 sync 应答。

`active_incidents` 是当前状态投影，不是 append-only 审计事实。写入必须对重复评估、worker 重放和遗留确定性 `incident_id` 行保持幂等：替换对象当前 active 集合时，插入 active incident 必须使用 `on conflict (incident_id) do update` 刷新当前事实，避免 `active_incidents_pkey` 把 center 进程拖崩。状态变化历史仍由 `state_change_events` 承担，不要通过保留重复 active rows 模拟历史。

---

## 全局告警触发条件

`GET /api/settings` 的 `incident_defaults.triggers` 返回完整生效值。`PUT /api/settings` 可省略整个 `triggers`、任一组或任一字段。Center 在设置事务锁内以当前值补齐未提交字段，保留显式 `false`，拒绝 `null`、未知字段、类型错误、越界和合并后顺序错误。无效提交返回 400，整次保存不生效。`override_rules` 中原有事件覆盖继续仅保存和校验，不参与判定，新增字段只作用于全局。

心跳失联沿用计算周期和 N、2N、4N，磁盘与 Inode 沿用三段百分比。资源压力保留原 CPU、内存、IOWait、Load5 配置和中点计算。以下各组在没有扩展配置时采用表内值。

| `triggers` 分组 | 字段及默认值 | 生效条件 |
| --- | --- | --- |
| `resource` | `swap_enabled=true`、`swap_warning_pct=10` | 15 分钟平均 swap 占用率严格大于阈值时关注。关闭仅排除这一项，保留其阈值及其他压力候选。 |
| `resource` | `steal_warning_pct=5`、`steal_alert_pct=10`、`iowait_notice_floor_pct=10`、`mem_critical_available_mib=512` | steal 15 分钟关注、30 分钟告警。IOWait 15 分钟达到附加阈值也可关注。内存严重同时要求 30 分钟平均占用达标且窗口最低可用内存不超过配置值。 |
| `host_trend` | `ratio=1.8`、`load5_floor=1.6`、`load5_delta=0.6`、`iowait_floor_pct=8`、`iowait_delta_pct=4`、`steal_floor_pct=3`、`steal_delta_pct=2`、`alert_metric_count=2` | 近 24 小时均值相对前 7 个 UTC 日基线同时达到倍数、绝对下限及增量。倍数计算的基线下限为 0.1。单项关注，达配置项数时告警。 |
| `probe_failure` | `warning_count=2`、`alert_count=3`、`critical_count=5`、`tcp_critical_count=6`、`tcp_critical_executor_count=2`、`http_critical_item_count=2` | 按最近 6 小时内各序列连续失败次数分级，探测间隔限制可累计次数。达到关注的 TCP 执行实例数或 HTTP 探针项数达到各自门槛时也判严重。各序列连续成功 2 次才可恢复。 |
| `tls_expiry` | `warning_days=30`、`alert_days=14`、`critical_days=3` | 剩余天数小于等于对应阈值生效。恢复须所有相关序列具备有效证据且剩余天数大于关注天数。 |
| `latency_trend` | `ratio=1.8`、`delta_ms=100`、`floor_ms=250`、`alert_item_count=2`、`alert_executor_count=2` | 同一趋势窗口内达到基线倍数且达到增量或绝对延迟下限时关注，劣化探针项数或执行实例数达标时告警。 |

计数、天数、MiB 和毫秒取 1 至 2147483647 的整数，主机趋势指标数最多 3。资源百分比为 1 至 100 的整数，主机趋势百分比大于 0 且不超过 100。Load5 下限和增量为有限正数，倍数为大于 1 的有限数。steal 关注低于告警，连续失败关注低于告警且告警低于两种严重门槛，TLS 天数从关注到严重严格递减。

保存只更新设置。下一次有效评估按新值判定，保留采样覆盖、回填与维护抑制、基线、心跳及各类恢复证据要求。关闭 swap 不直接关闭已有资源事件，缺少恢复证据时继续保留。设置读取或校验失败不能用默认值替换自定义策略并写入事件。

升级不回填历史数据。全部扩展条件为默认时 `center_settings.incident_defaults` 不写 `triggers` 键，自定义时存完整分组。旧客户端省略扩展仍保留自定义值。旧 Center 严格解码，无法直接读取含扩展键的设置。可选择恢复扩展默认值并保存以移除此键，其他兼容条件仍须独立满足。升级、前向修复和[协调恢复](../../deploy/local-and-systemd.md#upgrade-rollback-and-secret-rotation)均不要求先重置。

## Scenario: incident threshold settings order

### 1. Scope / Trigger

- Trigger: 修改 `centersettings.IncidentDefaults`、`IncidentDefaultsOverride`、`internal/center/incidents.MetricThresholds`、`/api/settings` 的 incident defaults 请求/响应，或前端监控阈值展示/设置提交。
- 目标：异常等级阈值必须严格递进，避免用户保存倒序配置后 evaluator、图表阈值线和中文等级文案互相矛盾。

### 2. Signatures

- Backend settings type: `internal/center/settings.IncidentDefaults`。
- Backend override type: `internal/center/settings.IncidentDefaultsOverride`。
- Frontend settings type: `web/src/lib/types.ts` `IncidentDefaults` / `IncidentDefaultsOverride`。
- Frontend runtime resolver: `web/src/config/thresholds.ts` `resolveThresholds(...)`。

### 3. Contracts

- CPU / memory / disk / inode 三段阈值必须满足 `warning < alert < critical`。
- IOWait / Load5 两段设置必须满足 `warning < critical`；alert 只能由中点派生。
- `settings.Validate` 是持久化与 API 输入的权威校验入口，必须拒绝倒序或相等阈值并返回可 `errors.Is(err, ErrInvalidSettings)` 判定的错误。
- override 只给出部分 incident threshold 字段时，必须先与当前已规范化的全局 `IncidentDefaults` 合成，再校验有效阈值顺序；不能与代码默认值合成。
- 前端 Settings 页提交前必须做同样校验，错误文案使用中文等级名，例如 `CPU 阈值必须满足 关注 < 告警 < 严重。`。
- 前端展示用 `resolveThresholds` 收到旧脏数据时，按 metric 回退到 `DEFAULT_THRESHOLDS`，不要渲染倒序阈值线。

### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| CPU `warning >= alert` 或 `alert >= critical` | `settings.Validate` 返回 `ErrInvalidSettings` |
| Load5 / IOWait `warning >= critical` | `settings.Validate` 返回 `ErrInvalidSettings` |
| override 局部字段与当前全局 defaults 合成后倒序 | `settings.Validate` 返回 `ErrInvalidSettings` |
| Settings 页用户输入倒序阈值 | 页面显示中文校验错误且不发 `PUT /api/settings` |
| `resolveThresholds` 收到倒序 runtime settings | 该 metric 使用默认阈值 |

### 5. Good/Base/Bad Cases

- Good: `CPU 80/90/95`、`IOWait 20/50`、`Load5 4/8` 保存成功，evaluator 和图表均按递进等级工作。
- Base: 全局 CPU 改成 `50/60/70`，某个 override 只把 critical 改成 `75`，按 `50/60/75` 校验后允许。
- Bad: `CPU 95/80/90` 被保存，导致关注/告警/严重语义在 evaluator 中反转。
- Bad: override 与代码默认值合成而不是当前全局配置合成，误放行或误拒绝局部阈值。

### 6. Tests Required

- `internal/center/settings/types_test.go`: 覆盖默认阈值三段/两段倒序与相等拒绝、override 局部字段按当前全局 defaults 合成校验。
- `web/src/pages/SettingsPage.test.tsx`: 覆盖倒序设置显示中文错误，且 `fetch` 只发生初始 GET、不发生 PUT。
- `web/src/config/thresholds.test.ts`: 覆盖 runtime settings 倒序时按 metric 回退默认阈值。

### 7. Wrong vs Correct

```go
// 错误：只校验范围，不校验等级顺序。
if warning < 1 || warning > 100 { return err }
```

```go
// 正确：范围校验后必须校验有效等级顺序。
if !(warning < alert && alert < critical) {
	return invalidSettings("cpu thresholds must satisfy warning < alert < critical")
}
```

---

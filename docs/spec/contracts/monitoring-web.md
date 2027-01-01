# 监控 Web 合同

具体页面、状态、请求与回归要求在本文件维护；通用组件与数据层约定见 [Web 规范](../web/README.md)。

### 详情命令与比较视图

- 最近命令快捷入口仅展示结果；执行入口和提交时均检查只读预览、退役及归档状态，管理菜单只对符合条件的实例提供执行操作。
- 退役确认中的关联记录统计包含保留的样本和审计，不能描述为清理量；分别说明退役影响与历史证据保留。
- 比较视图独立读取和重试身份与运行指标，失败源重试不能重新读取或隐藏已成功的另一源。各实例运行窗口来自独立请求；共享悬停只能读取对应窗口内包含该时刻的本实例时间桶，窗口外或对应桶缺失时显示无对应数据。
- Center 运行窗口的起止时间与数据库查询使用相同的微秒精度；前端兼容旧响应中纳秒精度的窗口边界，按 PostgreSQL 有效微秒边界比较。桶按 SQL 的起点、宽度和索引定位，普通桶左闭右开，窗口结束时刻属于最后一桶；浮点时间戳误差不能使相邻桶匹配含糊。
- 回归覆盖只读/历史结果入口与执行资格、退役记录文案、分源重试、纳秒窗口与微秒桶、带时区的偏移窗口、桶边界和缺失桶中各面板的值与时间。

### 全新安装的真实生命周期验收

- `scripts/test-vps-lifecycle-live.sh` 构建匹配的 Center/Agent，在独立 PostgreSQL 中验证首次接入、暂停后最小在线证据、退役、同实例新会话、共享关联、归档恢复及归档后上线跟进。受控时钟夹具与真实经过 180 分钟的验收必须分别报告。
- `scripts/test-vps-state-local-live.sh` 构建当前 Web/Center 并创建独立数据库运行 `web/e2e/local-live/vps-state-live.spec.ts`。浏览器真实登录，验证不可转移监控归属、续费意向不改账单、共享服务/域名关联、失效归档摘要、详情页人工例外归档、历史恢复、显式重新接入，并保存桌面/移动与暗亮主题截图。该入口不安装依赖，不模拟 Agent sync，也不能替代上述真实 Agent 验收。
- 已运行的独立 loopback Center 可通过 `LOCAL_LIVE_CENTER_URL`、`LOCAL_LIVE_USERNAME`、`LOCAL_LIVE_PASSWORD` 环境变量传给浏览器脚本；只允许专用可写验收环境，不复用其他正在验收的实例。凭据不写入证据。脚本默认启动自己的隔离环境；常规 Chromium 配置继续排除此真实后端测试。

### Runtime WebSocket 持续会话授权

- runtime stream 使用真实 Cookie 经 RequireSession 认证及授权后写入的可信 session context。握手前校验会话；缺 context 返回 401，缺 validator 或权威读取故障返回 500；不存在/过期会话返回 401。握手失败不启动订阅或 watcher，同源规则不变。
- 已连接后每条在线证据与满足原实例 fingerprint/epoch/time 条件的采样消息在写入前重新验证会话；实例/在线证据与会话查询各最多 2 秒，socket 写入仍最多 5 秒。独立 watcher 每 5 秒执行不续期的会话验证，繁忙消息、空闲或慢写均不能绕过它。
- 撤销、自然过期或校验故障均取消 stream 并 CloseNow，正常调度下周期加查询最多 7 秒发起关闭，真实端到端验收给 10 秒上限。清理顺序为 cancel、强制关闭、等待 watcher 退出、关闭订阅；不等待 graceful close 握手。
- 每次读取最新持久化 expiry，正常 HTTP 续期继续有效；改密保留当前 A 会话/连接，撤销 B 只关闭 B。被动验证不修改 last_seen_at/expires_at。已经通过校验并在途的旧帧不追回，不承诺撤销与网络发送全局原子；不持数据库锁跨网络。
- 真实 PostgreSQL/RequireSession/WebSocket 回归必须观察首帧、撤销后连接终止、保留会话继续收到合法新样本，并覆盖空闲过期、续期、查询失败、客户端断开与订阅清理；不能用直接 handler mock 替代认证证据。

### Incident threshold settings contract

#### 1. Scope / Trigger

- Trigger: 修改 `IncidentDefaults` / `IncidentDefaultsOverride` 前端类型、Settings 页监控策略表单、`web/src/config/thresholds.ts`、监控列表/详情阈值展示，或后端 `internal/center/settings.IncidentDefaults`。
- 目标：前端提交、API 类型和监控图表阈值语义必须与后端 settings 校验一致，不能让用户保存或看到倒序等级。

#### 2. Signatures

- API response/request fields: `incident_defaults.heartbeat_interval_seconds`、`stale_threshold_intervals`、`sweep_interval_seconds`、`notify_on_*`、`cpu_warning_pct`、`cpu_alert_pct`、`cpu_critical_pct`、`mem_*`、`disk_*`、`inode_*`、`iowait_warning_pct`、`iowait_critical_pct`、`load5_warning`、`load5_critical`。
- Settings page builder: `web/src/pages/SettingsPage.tsx` `buildIncidentDefaults(form)`。
- Runtime presentation resolver: `web/src/config/thresholds.ts` `resolveThresholds(incidentDefaults)`.

#### 3. Contracts

- CPU / 内存 / 磁盘 / Inode 三段阈值必须满足 `关注 < 告警 < 严重`，对应后端 `warning < alert < critical`。
- IOWait / Load5 的原关注与严重输入必须满足 `关注 < 严重`。告警阈值由原两值的中点派生，IOWait 取整数下界。IOWait 展示的关注线取原关注与附加关注中的较低值，关注、告警按 15 分钟平均值，严重按 30 分钟平均值。
- `heartbeat_interval_seconds` 是失联计算周期，不控制 Agent 同步。`stale_threshold_intervals = N` 为首次判定失联所需的周期数。默认 5 秒 × 12 = 60 秒，`2N` 时升级为告警、`4N` 时升级为严重，恢复需要连续 3 次不同 batch 的非回填实时心跳。
- `IncidentDefaultsSection` 必须直接解释首次 `N`、默认 `12≈60s`、`2N/4N` 升级和 3 次实时心跳恢复；继续复用现有输入和 Settings façade，不新增字段、Context、依赖或组件内 direct fetch。
- 自定义阈值必须按原值 round-trip；例如 GET 返回 `N=20`，即使用户只改扫描间隔，PUT 仍提交 `20`。只把代表全局默认配置的 fixture 从 3 更新为 12，包括 `scripts/visual_evidence.py` 当前 `/api/settings` browser-sanity mock；显式 override/迁移反例中的 3 不得机械替换。
- Settings 页本地校验失败时必须显示中文错误并阻止 `PUT /api/settings`。
- 设置页的全局告警扩展使用 `incident_defaults.triggers`，分组、范围和判定规则见[全局告警触发条件](monitoring.md#全局告警触发条件)。旧 Center 响应缺少扩展时提示当前版本不支持，不提交该字段。关闭 swap 保留其关注值。IOWait 附加关注条件与原关注值均可触发。事件覆盖仍显示未应用。
- 保存自定义扩展前说明旧 Center 无法直接读取带新键的设置。提供可选的扩展恢复默认操作，仅修改新增条件草稿，经保存后移除扩展键。升级和协调恢复均不以重置为前提。
- `resolveThresholds` 是展示层防御边界：即使 API 返回历史脏数据，倒序 metric 也必须回退到 `DEFAULT_THRESHOLDS`，避免图表阈值线和等级 tooltip 反向。
- 修改默认阈值时必须同时检查 `web/src/config/thresholds.ts` 与后端 `internal/center/settings/types.go` 的默认值是否一致。

#### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| 用户输入 CPU `95 / 90 / 96` | Settings 页显示 `CPU 阈值必须满足 关注 < 告警 < 严重。`，不提交 |
| 用户输入 Load5 `4 / 4` | Settings 页显示 `Load5 阈值必须满足 关注 < 严重。`，不提交 |
| 默认 settings 返回 `stale_threshold_intervals=12` | 输入显示 12，并展示约 60 秒、2N/4N 与三次实时心跳恢复说明 |
| persisted settings 返回 `stale_threshold_intervals=20` | 修改其他字段后的 PUT 仍携带 20 |
| API 返回倒序 CPU 阈值 | 图表/列表使用 CPU 默认阈值 |
| API 返回有效 IOWait `10 / 40` | 展示阈值为 `10 / 25 / 40` |

#### 5. Good/Base/Bad Cases

- Good: Settings 页保存 `CPU 80/90/95` 后，监控详情 tooltip、阈值线和后端 evaluator 语义一致。
- Good: Settings 页读取自定义 `N=20` 后只修改扫描间隔，保存 payload 保持 `stale_threshold_intervals=20`。
- Base: `/api/settings` 暂时失败或返回缺失阈值，页面继续使用 `DEFAULT_THRESHOLDS`。
- Bad: UI 把默认 12 写死回所有响应，覆盖已有全局 20 或 override 中显式 3。
- Bad: Settings 页只校验正整数，允许 `CPU 95/80/90` 发到后端。
- Bad: `resolveThresholds` 对 `IOWait 50/20` 派生 `35` 并渲染倒序阈值线。

#### 6. Tests Required

- `web/src/pages/SettingsPage.test.tsx`: 覆盖倒序阈值本地拒绝和不发 PUT，以及默认 12 文案与自定义 20 原样 PUT。
- `web/src/lib/api.test.ts`: GET response 与 PUT request 的代表默认 fixture 都固定 `stale_threshold_intervals=12`；不得用旧默认 3 伪装 fresh-install API 形状。
- `scripts/test_visual_evidence.py`: 调用 active mock 的 `/api/settings` 并断言 `stale_threshold_intervals=12`，防止 browser-sanity 与真实 fresh-install 默认漂移。
- `web/src/config/thresholds.test.ts`: 覆盖有效两段阈值派生 alert，以及倒序 runtime settings 回退默认值。
- 跨后端改动时同步跑 `go test ./internal/center/settings`。

#### 7. Wrong vs Correct

```tsx
// 错误：逐项解析后直接提交，等级顺序未校验。
cpu_warning_pct: parsePositiveInteger(form.cpuWarningPct, 'CPU 关注')
```

```tsx
// 正确：解析后校验递进关系，再提交。
assertThreeLevelThresholdOrder('CPU', cpuWarning, cpuAlert, cpuCritical)
```

### Effective settings and deployment snapshot Web contract

#### Center 运行诊断

会话中间件在找不到用户、找不到会话、会话失效时返回 401。基础设施临时故障时拒绝读取并返回不含内部详情的 503，与 `/api/auth/me` 保持一致，防止轮询误将故障当作会话过期。

- `/settings?tab=diagnostics` 与 `GET /api/settings/diagnostics` 沿用部署配置的主管理员能力，每次读取重新验证，响应 `private, no-store`。其他方法返回 405。诊断页不读取设置表单，不提供写操作，不输出连接串、凭据、请求正文、IP、实例标识或原始异常。可见时每 30 秒刷新，手动刷新合并在途请求。权限丢失清除快照，临时失败注明上次更新时间，进程重启重新累计。
- `started_at`、`observed_at` 和 `uptime_seconds` 区分进程与窗口。`receiver` 复用 5 秒接收健康观察，15 秒后过期；最近一次故障不代表仍异常。`pool` 只反映主连接池，累计等待仅含池空后成功取得连接，取消单列。
- `sync` 使用最近 60 个秒桶，接收结果按结束时间统计，启动不足一分钟显示实际窗口。限流放行量使用限流器自身的滑动窗口。活跃数按成功携带实时信号的不同实例估计，超过 8192 个标记截断。补传字节是包含补传事实的整个请求体。响应成功按服务端 HTTP 200 统计，写出错误另计。共享槽位在响应与异步任务都结束后才释放。`alerts` 的排队和执行数为实时值，其余计数从启动累计，详见[同步合同](agent-sync.md)。
- 同步接收分开展示当前槽位归属、阶段和本次启动以来最近一次容量耗尽现场，明确标注历史时间，窗口过期后仍可查看。后台告警按同步后和周期巡检、实例和目标展示冲突、重试、耗尽及最近耗尽时间。旧响应缺少细项时不推断为零。历史现场和累计冲突不能单独用于判定当前接收故障或单机失联。
- `storage` 约每五分钟读取一次目录统计和当前数据库大小，保留最多 289 个进程内样本。关系及索引按父表聚合。`pg_stat_wal` 为集群累计生成量，重置时间随数据展示。没有权限或不支持的来源显示缺失，失败保留上次成功时间。`retention` 的最近尝试和最近提交分开呈现，续跑标记只表示尚需执行批次，策略见[保留合同](retention.md)。
- `network` 约每 10 秒采集 Center 网络命名空间的非回环接口增量。首次、重置或缺失时不补零。`cache`、`filesystem` 只读已知的升级制品缓存和所在卷。宿主机、数据库卷、日志、附件、备份、WAL 实际占用均不可据此反推。应用正文、Agent 选定接口流量、历史覆盖估算及服务商账单不应叠加。

#### 1. Scope / Trigger

This section applies to `/api/settings`, the notification/monitoring
settings sections, and the supervisor-only `/api/settings/deployment` tab. It
covers only deployment defaults for Telegram and incident sweep; it does not
turn the rest of the Settings form or browser appearance preferences into
environment-backed configuration.

#### 2. Signatures

- `GET/PUT /api/settings` returns the existing full-form settings plus the
  safe `telegram`, `incident_sweep`, and `settings_source` fields defined by
  the [effective settings backend contract](monitoring.md#effective-deployment-settings-bounded-ownership-and-notification-reads).
- `GET /api/settings/deployment` returns
  `{ "items": [{ "key", "group", "source", "value", "configured",
  "sensitive", "application" }] }`. `group` is one of
  `process|database|notifications|monitoring|authentication|records|storage`;
  `source` is `environment|file|default|unset`; `application` is
  `startup|bootstrap_only|fallback|inactive|reservation_only`.
- `value` is `string | null`; a sensitive item always uses `null`, while an
  ordinary empty string is represented by `configured: false`. The snapshot
  is an allowlist, not a reflection of `CenterConfig` or all environment keys.
- `/api/settings/deployment` is read-only from the browser; `/api/settings`
  keeps its authenticated GET/PUT mutation contract. Both endpoints use
  `Cache-Control: private, no-store`. Deployment settings are available only
  to an active supervisor through the server's current session check; hiding a
  tab is not an authorization boundary.

#### 3. Contracts

- Settings response values are effective values, not an editable raw
  snapshot. Telegram displays `mode`, effective `source`, `active`,
  `chat_id`, `token_present`, an optional masked summary, and a safe
  `deployment` baseline (`configured`, `chat_id`, `token_present`, optional
  masked summary). It never renders a raw token. `active` means a complete
  credential pair exists, not successful provider delivery.
- The Telegram UI presents **继承部署配置 / 页面覆盖 / 停用**. A disabled
  channel remains visible so it can be restored. The sweep control presents
  **继承部署 / 页面覆盖** and uses `deployment_seconds` as the read-only
  inherited value; no other incident field gains an environment override.
  Switching to inherit must not discard the local override seconds: switching
  back to override before saving restores that draft value.
  While inherit is selected, validation and submission use the displayed deployment
  seconds, not a preserved (possibly invalid) hidden override draft.
- A frontend draft is not effective until the `PUT` succeeds. The form keeps
  non-sensitive draft values and the current effective summary on cancel or a
  failed save, but must not claim a failed draft is active. Switching tabs or
  leaving the page uses the existing dirty-section protection. Disable and
  restore are draft actions: restore confirms that saving will clear the page
  override and reuse deployment values; it clears local token input before
  submitting. The token input is always blank/password-typed and says that
  leaving it blank retains the current effective token only for an override
  merge; a masked summary is never a secret input.
- `buildUpdateInput` sends `telegram` only when its mode/chat/token draft
  differs from the loaded baseline, and sends `incident_sweep_mode` only when
  sweep ownership or value differs. An omitted block therefore preserves
  lock-held server state; the page must not serialize an effective deployment
  token as a new database override. After save it re-derives active channels
  from the fresh response instead of retaining a stale local `Set`.
  If a save response arrives after a newer edit, rebase untouched draft fields
  onto that response and retain only genuinely newer edits. Telegram credentials
  and sweep ownership/value remain coherent groups; unrelated edits must not
  convert another session's disabled channel or sweep override into inheritance.
  Already-saved secret input is cleared rather than replayed on the next save.
- The deployment tab has independent loading, error, retry, and cancellation
  states, has no save button, and never joins the ordinary settings payload.
  Direct navigation must show capability loading/error/forbidden states; a
  normal active admin receives 403 from the API and no deployment values.
- On narrow screens, Telegram status/edit actions and mode controls wrap within
  their section; overflow clipping must not hide an action or mode choice.
- The deployment response is an explicit allowlist snapshot from successful
  process startup. It does not reflect later edits to `.env`, secret mounts,
  Docker interpolation, or deployment files until a process restart. Secret
  values are `null`; secret-file/keyring paths, raw DSNs, passwords, HMAC
  material, webhook/token contents, and arbitrary environment variables are
  never returned. Free-text endpoints are reduced to safe configured
  summaries when their shape could contain credentials or query material.
  `bootstrap_only` items explain that they affect only empty-user bootstrap;
  `reservation_only` items are reserved paths/inputs, not proof a runtime
  component loaded a key; `inactive` items are not presented as active
  runtime settings.
- `HOUFENG_RECORD_DEPLOYMENT_ID_FILE` is an internal file input for deployment
  identity (the production Compose authority mount), not a second editable
  identity setting. The allowlist exposes the effective
  `HOUFENG_RECORD_DEPLOYMENT_ID` with `source=file` when this input is used;
  it never exposes the file path.
- `HOUFENG_RECORD_DELETION_KEY_FILE` and `HOUFENG_BACKUP_HMAC_KEY_FILE` are
  `reservation_only` inputs. Their configured state reserves key paths for
  key-reuse checks; it does not mean permanent deletion or backup is enabled,
  nor prove that either feature loaded a key. Values and paths remain hidden.
- `fallback` describes a deployment input that a notification/monitoring
  consumer may use only when the settings ownership is inherited; it does not
  override a database page choice.
- Compose project names, image tags, proxy networks, database provisioning
  passwords, and other orchestration inputs remain outside this endpoint; the
  page directs operators to deployment files.
- Existing privacy, local appearance, subscription persistence, and ordinary
  settings boundaries remain unchanged. Deployment configuration is read-only
  display, not a second writable settings form.

#### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| Settings GET/PUT succeeds | Effective source/mode and safe deployment summary are visible; no raw secret |
| Telegram disable or restore is drafted then cancelled | No PUT; current effective state remains visible |
| Save fails after a non-sensitive edit | Draft remains, effective summary does not change, retry is available |
| Deployment tab loading/error/retry | Only the tab state changes; ordinary settings draft/payload is untouched |
| Unauthenticated deployment request | 401 with no snapshot |
| Active non-supervisor deployment request | 403 with no snapshot |
| Non-GET deployment request | 405 |
| Startup `.env` changes without restart | Snapshot remains unchanged |
| deployment item is sensitive/inactive/bootstrap-only/reserved | Value is null or safe status; no content/path is disclosed |

#### 5. Tests Required

- Settings page tests cover inherit/override/disabled, omitted-token merge,
  restore confirmation, cancellation, failed save, dirty tab protection,
  effective-channel re-derivation, and sweep ownership/value payload
  minimization.
- Deployment page/API tests cover supervisor 200, unauthenticated 401,
  normal-admin 403, non-GET 405, startup-source snapshot behavior, explicit
  group/application allowlist, secret `value:null`, no DSN/path/key material,
  inactive/bootstrap-only/reservation-only labeling, and retry/cancellation.
- Browser acceptance uses the real loopback Center and isolated database,
  including normal-admin denial; frontend fixtures cannot claim backend,
  provider, restart, migration, or production acceptance.


### MonitoringInstance onboarding 一键安装数据流

#### 1. Scope / Trigger

- Trigger: 修改 `MonitoringDetailPage`、`MonitoringInstanceInstallCommandIssue`、`issueMonitoringInstanceInstallCommand`、MonitoringInstance 创建后跳转 onboarding 的流程，或任何安装命令展示/复制行为。

#### 2. Signatures

- Frontend type: `MonitoringInstanceInstallCommandIssue` fields mirror center JSON snake_case: `command`, `issued_at`, `expires_at`, `installer_url`, `public_base_url`, `agent_version`, `release_repo`。
- Frontend API: `issueMonitoringInstanceInstallCommand(monitoringInstanceId)` -> `POST /api/monitoring-instances/{monitoring_instance_id}/install-command`。
- Page flow: VPS 详情创建其专属 MonitoringInstance 后跳转 onboarding；`MonitoringDetailPage` 按用户操作生成/重新生成 center command，不再依赖 create flow 预发 plaintext token。

#### 3. Contracts

- Browser must never construct the production install command from `window.location.origin`, route params, or request metadata. The center-generated `issue.command` is the only command shown for copy.
- The command contains a one-time enrollment token; UI should hide/reveal/copy deliberately, show expiry metadata, and avoid rendering full token in incidental notices or conflict-resolution copy.
- Config errors from backend 409 (`public base URL is not configured`, `agent release version is not configured`) are actionable deployment errors and should be displayed as-is.
- Binding conflict UI must not say the enrollment token is unchanged; a pending fingerprint attempt may have consumed it, so operators may need to regenerate after confirm/reject.
- Manual fallback can remain for troubleshooting, but it must be secondary to center-generated one-command install.

#### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| Generate command succeeds | page shows command, expiry, installer URL, version/repo metadata, and copy controls |
| User regenerates command | old visible command is replaced by new center response |
| 409 public URL/version config error | page shows backend message and does not synthesize fallback command |
| Binding conflict displayed | copy explains one-time token may be consumed and regeneration may be required |
| Create MonitoringInstance succeeds | navigate to onboarding page instead of caching a plaintext token in module global state |

#### 5. Good/Base/Bad Cases

- Good: user clicks generate, reviews masked/revealed command, copies the exact backend command, and runs it on a VPS.
- Base: command expired; user clicks regenerate and copies the replacement.
- Bad: page builds `curl ${window.location.origin}/api/agent/install.sh ...` and silently ignores missing `HOUFENG_PUBLIC_BASE_URL`.
- Bad: create flow stores plaintext enrollment token in module/global state for cross-page transfer.

#### 6. Tests Required

- `web/src/lib/api.test.ts`: `issueMonitoringInstanceInstallCommand` posts to `/api/monitoring-instances/{id}/install-command`.
- `MonitoringDetailPage.test.tsx`: generate success, regenerate, reveal/hide/copy, config errors, metadata display, and conflict copy warning about consumed one-time tokens.
- `MonitoringPage.test.tsx`: create flow navigates to onboarding without pre-issuing or caching an enrollment token.

#### 7. Wrong vs Correct

```tsx
// 错误：浏览器自己拼安装命令，绕过 center 的 URL/version/token contract。
const command = `curl -fsSL ${window.location.origin}/api/agent/install.sh | sudo sh -s -- --server-url ${window.location.origin}`
```

```tsx
// 正确：只展示后端返回的命令。
const issue = await issueMonitoringInstanceInstallCommand(monitoringInstanceId)
setInstallIssue(issue)
```

### MonitoringInstance 详情 metadata 与运行态合并

#### Contracts

- `MonitoringDetailPage` 把 `group`、`labels`、`note` 视为资料维护字段；保存必须走 `updateMonitoringInstanceMetadata(monitoringInstanceId, input, { expectedUpdatedAt })`，并通过 `If-Match` 使用当前资料令牌 `metadata_updated_at`（不是会被心跳推进的 `updated_at`）；命令轮询等非资料回写合并记录时，资料字段与 `metadata_updated_at` 一起保留打开时的值。创建目标对话框的“给实例加上执行标签”是同一接口的另一个调用方：写入前重读实例，只追加一个标签，带回当前 group 与 note，`If-Match` 用重读到的 `metadata_updated_at`，资料冲突时重读重试一次（见 targets-web）。
- 运行控制、绑定接入确认、命令轮询、实时样本等非资料更新即使返回整条 `MonitoringInstanceRecord`，前端合并到当前 state 时也必须保留当前 `group`、`labels`、`note`。这些响应可能来自资料保存之前发出的请求，不能覆盖用户刚保存的资料。
- 资料保存成功后只把 `group`、`labels`、`note`、`updated_at`、`metadata_updated_at` 合并回当前监控实例（必须带上新资料令牌，否则连续第二次保存会用旧令牌 409），不能把保存响应里的运行态字段反向覆盖掉更新后的 `monitoring_status`、`binding_status`、`last_action` 或心跳事实。
- 切换 `monitoringInstanceId` 时必须重建 metadata draft、清理提交中状态和错误，避免旧实例的资料草稿或错误泄漏到新实例。

#### Tests Required

- `MonitoringDetailPage.test.tsx` 覆盖：编辑 Group / labels / note、取消后 draft 重置、PATCH payload 含 `If-Match`、保存后页面显示新资料。
- `MonitoringDetailPage.test.tsx` 覆盖：非资料运行态响应返回旧 `group` / `labels` / `note` 时，详情页仍保留当前资料字段。

#### Wrong vs Correct

```tsx
// 错误：运行态响应整条覆盖，可能把刚保存的 Group/标签/备注打回旧值。
setMonitoringInstance(updated)
```

```tsx
// 正确：非资料响应只更新运行态字段，保留当前资料字段及其令牌。
setMonitoringInstance({
  ...updated,
  group: current.group,
  labels: current.labels,
  note: current.note,
  metadata_updated_at: current.metadata_updated_at,
})
```

### MonitoringInstance 命令操作确认与输出过期

#### 1. Scope / Trigger

- Trigger: 修改 `MonitoringDetailPage` 命令抽屉、`postMonitoringInstanceAction`、`MonitoringInstanceRecord.last_action`、命令常量、或命令输出展示组件。
- 目标：前端只做 presentation 和用户确认辅助；backend-owned sensitivity / confirmation / audit / TTL 是安全边界。UI 必须避免绕过 sensitive confirmation，也不能展示已经过期的 stdout/stderr。

#### 2. Signatures

- Frontend API: `postMonitoringInstanceAction(monitoringInstanceId, commandId, options?)`。
- Sensitive options: `{ confirmedSensitive: true }` serializes as `confirmed_sensitive:true` in `POST /api/monitoring-instances/{id}/actions` body.
- Command metadata: `MonitoringInstanceCommand.sensitivity` is `'standard' | 'sensitive'` and must mirror backend command tiers for presentation.
- `LastAction` fields: `sensitivity?`, `queued_at?`, `completed_at?`, `output_expires_at?`, `output_expired?`, plus existing `action_id`, `command_id`, `status`, `stdout`, `stderr`, `exit_code`.

#### 3. Contracts

- Standard commands (`df_h`, `free_m`, `uptime`) post immediately with body `{"command_id":"..."}`.
- Sensitive commands (`top_head`, `journalctl_u`, `systemctl_status`, `dmesg_err`, `docker_ps`) must open an `ActionConfirmationModal` before POST. Clicking a sensitive command must not call `fetch` until the user confirms.
- Confirming a sensitive command must call `postMonitoringInstanceAction(..., { confirmedSensitive: true })`; canceling must close the confirmation and leave fetch call count unchanged.
- Command rows must visually distinguish sensitive commands with a compact marker, but that marker is not authorization.
- Pending-action disabling stays tied to `last_action.status === 'pending'`; adding confirmation must not allow another command while one is pending.
- Optimistic pending state must include `action_id`, `command_id`, `status:'pending'`, `sensitivity`, and `queued_at` so the drawer can keep identity visible until polling refreshes.
- When `last_action.output_expired` is true, `MonitoringInstanceCommandResult` must not render stdout/stderr sections from stale data. It should show a short expired-output message while preserving command label and exit code.
- Global audit browsing lives at `/command-audit` and is metadata-only；role-based command/audit authorization remains GitHub #381 follow-up，Monitoring detail 不得自行实现第二套权限或审计列表。

#### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| Standard command click | One POST with `{"command_id":"uptime"}` |
| Sensitive command click | Open confirmation; no POST yet |
| Sensitive confirm | POST includes `confirmed_sensitive:true` |
| Sensitive cancel | Confirmation closes; no POST |
| Existing `last_action.status === 'pending'` | All command buttons disabled |
| `last_action.output_expired === true` | No stdout/stderr blocks; expired-output message visible |

#### 5. Good/Base/Bad Cases

- Good: 用户点击 `systemctl status`，看到二次确认；确认后 payload 含 `confirmed_sensitive:true`，抽屉显示 `systemctl status · 等待 agent 执行…`。
- Good: 24h 后后端返回 `output_expired:true`，UI 显示“命令输出已过期”，不把旧 stdout/stderr 文本重新展示出来。
- Base: 用户点击 `uptime`，没有二次确认，保持原有快速诊断流程。
- Bad: 前端只靠“敏感”标记但点击后直接 POST，后端会拒绝且用户体验混乱。
- Bad: `output_expired:true` 时仍根据残留 `stdout` 字段渲染 `<pre>`，会把后端已经判定过期的输出重新暴露。

#### 6. Tests Required

- `web/src/lib/api.test.ts`: standard command body不带 `confirmed_sensitive`；confirmed sensitive body 带 `confirmed_sensitive:true`。
- `MonitoringDetailPage.test.tsx`: sensitive click opens confirmation and does not POST immediately；confirm posts with confirmation field；cancel does not POST；standard command still posts immediately；expired command output hides stdout/stderr and shows expired state。

#### 7. Wrong vs Correct

```tsx
// 错误：sensitive command 直接 POST，绕过用户确认辅助。
onClick={() => onExecute(command.id)}
```

```tsx
// 正确：sensitive command 先打开确认，确认后才发送 confirmed_sensitive。
if (command.sensitivity === 'sensitive') {
  setPendingSensitiveCommand(command)
  return
}
onExecute(command.id)
```

```tsx
// 错误：output_expired=true 时仍使用残留 stdout。
const stdout = action.stdout ?? ''
```

```tsx
// 正确：过期输出在展示层也强制清空。
const stdout = action.output_expired ? '' : (action.stdout ?? '')
```

### Global command audit URL, cursor, and metadata-only contract

#### 1. Scope / Trigger

- Trigger: 修改 `/command-audit`、`CommandAuditPage`、`pages/command-audit/`、`listCommandAudits`、`CommandAudit*` types、共享 command metadata 或 MonitoringInstance 审计入口时必须加载本节。
- 目标：让 URL、API snapshot cursor、action/event 展示和危险输出 allowlist 只有一个明确 owner；筛选、翻页或恶意附加字段都不能把旧结果或 stdout/stderr 带进 DOM。

#### 2. Signatures

- Page route: private lazy `/command-audit`；MonitoringInstance 入口为 `/command-audit?monitoring_instance=<stable-id>`。
- API: `observabilityApi.ts` 的 `listCommandAudits(filter?: CommandAuditListFilter) -> Promise<CommandAuditListResponse>`；cursor continuation 只序列化 `cursor`。
- URL filters: `window=24h|7d|30d|all|custom`、`started_from`、`started_to`、`monitoring_instance`、`command_id`、`sensitivity`、`outcome`、`actor`、`action_id`；默认 `30d` 不写 URL。
- Response types: `CommandAuditAction` / `CommandAuditEvent` only include stable identity, snapshots, command/sensitivity/outcome, actor, timestamps, exit code and normalized rejection reason；类型中不存在 `details`、stdout、stderr。

#### 3. Contracts

- `filterModel.ts` 是 parse → normalize → canonical URL → API query 的唯一 owner。非法/冗余参数用 replace canonicalize；custom browser `datetime-local` 在 API query 转 RFC3339。日期校验必须先验证真实日历日和支持的 datetime/RFC3339 结构，不能只用会把 `2026-02-30` 滚动到三月的 `Date.parse`。
- 实例搜索防抖 220ms，按 Enter 立即应用。切换结果或时间时一并提交正在输入的实例词。清空筛选、历史导航和卸载取消旧定时器。URL 是已应用筛选的依据，变更后保留最新请求代次的结果、游标和选择，丢弃过期响应。
- 高级 Modal 打开时从当前 applied/primary draft 初始化；Cancel/Escape/close 丢弃 draft，Reset 只清 advanced fields，Apply 才写 URL/发请求。
- 首次请求按 URL filters；加载更多只调用 `listCommandAudits({cursor})`，按 action `id` 去重；无 cursor 不发请求。加载更多失败必须保留现有 items 与原 cursor，显示局部错误并允许使用同一 cursor 重试。
- 表格/时间线只能读取显式字段，禁止 `Object.entries`、spread-to-DOM 或 JSON dump。即使 runtime response 额外带 `stdout` / `stderr` / `details`，页面也不得渲染。
- 当前实例名称链接 `/monitoring/:id`；`deleted=true` 显示快照名 + 稳定 ID + “已删除”，不生成失效链接。actor 显示优先 display name → username → user ID → 系统。
- command labels/options/sensitivity 由 `web/src/config/commands.ts` 共享；Monitoring detail 与审计页不得复制 command list。审计列表与详情共用页面级状态，样式由 `command-audit.css` 负责。

#### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| `/command-audit` 或 `?window=30d` | 请求 `/api/command-audits`，canonical URL 无默认参数 |
| invalid enum/unknown parameter/incomplete custom time | 回退合法 filters 并 replace URL，不发送非法 query |
| impossible custom calendar date such as `2026-02-30` | 回退默认 30d 并 canonicalize；不得静默查询滚动后的三月日期 |
| advanced draft Cancel/Escape | URL/request 不变；重新打开恢复 applied values |
| initial/filter request races | 只接受最新 generation；旧响应不回填列表 |
| load-more response repeats an existing ID | 保留已有项一次，追加新 ID；按 cursor 继续 |
| deleted monitoring instance | snapshot/ID/“已删除”可见；无 detail link |
| runtime payload adds stdout/stderr/details | types 不声明；table/timeline DOM 不出现其 key/value |
| 390px viewport | document 不横向溢出；named focusable table wrapper owns horizontal scroll |

#### 5. Good / Base / Bad Cases

- Good: 用户从 MonitoringInstance 菜单进入预筛选审计，展开两条 allowlisted event，再用 opaque cursor 加载更多；URL 只保存可分享 filters。
- Good: 实例和 actor 已删除，表格仍显示稳定 ID 与快照； hostile fixture 附带 output 字段但 DOM 没有输出文本。
- Base: 当前筛选无结果，页面显示 bounded empty state；加载更多失败保留已加载 items 并提供局部错误。
- Bad: 把 cursor 与 filter 一起发给 API，或筛选改变后继续 append 旧 cursor page。
- Bad: 为“调试方便”遍历 event object 并输出所有 key，导致恶意/未来 stdout 字段泄漏。

#### 6. Tests Required

- `filterModel.test.ts`: default omission、custom RFC3339、trim、非法/不存在日历日期 canonicalization 和 stable filter key。
- `api.test.ts` / `commandAuditContract.test.ts`: `observabilityApi` 的 default no-query、normalized initial query、cursor-only 和 source/type output-field absence。
- `CommandAuditPage.test.tsx` + private component tests: drafts、race、load-more success/failure retry/dedupe/reset、five outcomes、actor fallback、deleted link、event order、hostile output 和 named local scroll region；宽表尺寸使用共享 spacing token，不新增硬编码像素。
- `web/e2e`: exact default fixture + undeclared cursor fail-closed，10×3 core route，axe，390px keyboard list selection, phase inspection and Modal focus；staging 只要求 metadata-only copy，不依赖存在真实 audit rows。

#### 7. Wrong vs Correct

```tsx
// 错误：把 runtime response 当任意对象 dump，未来字段会直接进入 DOM。
<pre>{JSON.stringify(action, null, 2)}</pre>

// 正确：presentation 只消费显式 metadata contract。
<CommandAuditTable
  rows={response.items}
  expandedIDs={expandedIDs}
  onToggle={toggleExpanded}
/>
```

```ts
// 错误：续页重新带 filters，可能与 cursor snapshot 漂移。
listCommandAudits({ ...appliedFilters, cursor: nextCursor })

// 正确：cursor 自含规范化 filters/bounds/last key。
listCommandAudits({ cursor: nextCursor })
```

### MonitoringInstance 归属、生命周期与当前工作集

- 实例永久归属于一台 VPS，生命周期仅为 `待接入 / 已接入 / 已退役`。运行控制 `启用 / 维护中 / 暂停`、在线证据、绑定确认、页面数据新鲜度分别展示。维护、暂停、待接入和数据不可用不得显示为健康。
- 创建入口仅从 VPS 详情发起 `POST /api/vps/{id}/monitoring-instances`。监控列表接入入口导航到 VPS 库存；不提供独立实例创建、共享或跨 VPS 转绑。
- `MonitoringPage` 默认只读取管理中 VPS 的当前实例；前端也排除 `已退役`、`is_current=false` 和所属 VPS 已归档的记录。计数、筛选及批量操作使用同一工作集。历史实例从 VPS 监控历史访问。
- VPS 接入面板在操作前重新读取归属与当前实例数量。历史实例不计入当前数量；归属不匹配、数量证据不一致或多个当前实例时阻止创建。已有当前实例直接进入该实例接入页；仅有历史实例时允许显式重新接入或创建新实例。
- 退役入口只在非退役实例且当前管理审查允许时显示。即使旧审查误称允许，也不得向已退役实例再次提供退役。独立归档、恢复生命周期、恢复归档和永久清理入口全部移除。
- 退役使用原因、当前预览摘要和稳定 `Idempotency-Key`；网络重试保留同一用户意图的键，失败不关闭确认框，成功刷新对象与操作资格。重复点击不得并发产生新意图。
- 已接入实例和已退役实例的重新接入均由用户显式生成命令触发：先调用 `binding/reset` 建立新的接入阶段，再签发安装命令；仅打开抽屉不重置。已退役实例要求所属 VPS 管理中，后端同时确认无其他当前实例。旧会话仅保留最小在线证据权限，不恢复采集和命令。
- 所属 VPS 已归档时只查看监控历史，不提供采集控制、命令、资料修改或接入。恢复 VPS 不自动恢复历史实例；重新接入必须再次显式进行。
- 详情提供按需加载的接入阶段历史，读取 `/api/monitoring-instances/{id}/phases`，展示会话权限、指纹摘要、起止时间及最后可信在线。旧的仅在线证据会话可在结束后继续产生在线证据，不能将其当成采集恢复；不展示凭据或原始指纹。
- 管理审查、安装命令和动作响应继续绑定实例 ID、请求代次与当前页面身份；旧对象慢响应不得改变新对象，过期预览不得自动重新提交。关闭接入抽屉后刷新实例与管理审查。接入抽屉不外露实例/VPS 内部 ID（标题已写实例名称）。签发命令后抽屉立即读取一次会话列表（`/phases`）作为基线，之后每 5 秒例行读取一次；每次签发同一时刻只保留一个在途请求，上一次签发遗留的请求不阻塞新签发，其迟到响应被忽略。只有不在基线中、`started_at` 不早于命令 `issued_at`（均为服务端时间）、能力为 full 且已连上的会话才判定接入完成——此前命令建立的会话、降级的旧会话以及与签发并发而在签发返回前提交的接入都已在基线里，不会被误认；基线读取失败时以第一次成功读取为基线，宁可不自动推进；此时显示“接入完成”、隐藏命令且不再提供重新生成（避免重置刚建立的绑定）。命令生成后“完成并返回 VPS / 查看监控实例”为主操作，重新生成降为次操作，并提示窗口会自动检测首次心跳。
- 回归覆盖 `MonitoringPage.test.tsx`、`MonitoringDetailPage.test.tsx`、`MonitoringDetailManagementMenu.test.tsx`、`MonitoringInstanceOnboardingDrawer.test.tsx` 与 `VPSOverviewMonitoringOnboarding.test.tsx`：退役入口消失、历史排除、稳定重试键、归档所属对象禁用、显式新阶段、归属异常拒绝与异步请求归属。

### Agent 在线升级

- 详情与列表的显式多选进入同一升级流程。预览显示冻结实例、当前版本、正式目标版本、平台、试点、批次大小和不可执行原因。若范围缩到一台，预览按单台的一波生成。确认使用稳定幂等键，过期预览必须重新确认。
- 批次详情和历史展示逐台进度、实际观测版本、缺少的确认依据、回退结果和审计。重试后，旧尝试的确认依据仍归属旧尝试。结果未知的已签许可保留待确认，批次取消不能覆盖其状态。页面按 Center 返回的操作资格及原因要求提供放行、暂停、继续、取消、重试和回滚。权限被拒时，页面暂停提交并显示原因。详见 [在线升级合同](agent-upgrade.md)。
- 标准首次接入沿用原安装命令，自动准备在线升级。对已接入而需要补装的主机，监控详情的「准备在线升级」入口按当前实例生成保持绑定的单条命令，提供复制和过期后重新生成。准备命令只在当前对话框中展示，关闭即清除。实例收到本机签名报告之前仍显示等待准备，不把生成或复制命令视为完成。

### Monitoring 列表工作台状态

MonitoringPage 是运行证据扫描页。主路径是 attention tabs → 可见 FilterBar → 监控实例列表 → 行级处理，批量操作为次级控制。

#### Contracts

- Quick view 负责表达当前扫描主线，至少覆盖全部、异常、待接入、维护/暂停、绑定异常；维护/暂停视图必须同时包含 `monitoring_status === '维护中'` 与 `monitoring_status === '暂停'`，不要用单个 `run_status` 推断。
- 快捷视图、搜索、筛选按钮和已生效的筛选标签留在列表。筛选弹窗内的字段即时应用，关闭弹窗保留选择，移除标签即可撤销对应条件。更新 URL 使用 replace，保留无关 query 和 history state。
- 窄屏“筛选 (N)”的 N 只统计已应用的字段筛选：health、run status、group、region、city、provider、lifecycle，以及每个 label 各计 1，与“清空所有”的判定同一组字段；搜索 `q` 在窄屏常驻可见，不计入 N；quick view 本身也不混入字段筛选计数。
- 批量操作区默认隐藏；只有用户显式打开批量操作、已经选择全量/部分监控实例、存在待确认批量动作、提交中或错误需要展示时才出现。批量动作按钮仍必须以明确选择为前提，不因列表有数据而默认高亮。
- MonitoringPage 不承载资产判断支撑面，也不展示 MonitoringInstance 资产上下文列；Hero 之后应直接进入 toolbar/filter/batch/table。资产侧判断导向资产决策页、VPS 库存 / 详情和结束使用并归档入口，Monitoring 列表只保留运行观测扫描职责。

#### Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| 修改可见 FilterBar 筛选 | 立即应用并 replace URL，保留无关 query 与 history state |

| runtime attention quick view | 同时显示维护中与暂停监控实例；空态不得误报为全局无监控实例 |
| 无选择且未打开批量操作 | 批量 bar 不渲染 |
| 打开批量操作但未全选 | 显示范围/选择入口，不显示实际批量动作按钮 |

- 监控详情从 URL 解析窗口（缺省 24h）。同一实例的 24h、7d、30d、90d、1y、all 共用一条 `include_samples=false` 的同源 runtime-stream WebSocket，仅更新页头在线证据。历史窗口互切只读取所选窗口的精简运行事实，保留在线证据和原有超时、重连计时，不因此重读实例。实时窗口读取完整快照并订阅采样和在线证据。实时与历史互切、切换实例或重置绑定时关闭旧连接，丢弃迟到消息；切换实例或重置绑定还须清除旧证据。
- 新窗口、实例切换、刷新、绑定重置和离开详情会取消被替代的运行事实请求。取消不显示错误，旧响应不得覆盖新快照。手动刷新仍读取实例、所选窗口运行事实、异常及事件，在线证据单独重试。连接状态、可信心跳与主机采样是独立事实。样本、回填和握手成功不能证明可信在线，uptime 不由浏览器递增。命令抽屉在命令待完成时使用有界生命周期的轮询，其他页面不增加常驻轮询。
- 详情 record、runtime-facts、settings、异常、事件与关联各自维护请求代次和局部错误/重试；新窗口未成功读取前不能把旧窗口数据标成新窗口。runtime-facts.read_at 是快照读取时间；最新样本来自服务端当前绑定投影，历史桶可保留旧观测。空桶及 network_rates_valid 非 true 的网络证据保持缺测，有效零值保留。较新的权威空快照可以清除旧绑定样本；迟到的较旧快照不能覆盖其 read_at 之后已收到的新实时证据。
- 网络图未悬停时的当前读数来自所显示快照的最新原始主机样本，各时间窗口一致；该样本的网络速率缺测或快照没有原始样本时显示缺口，不使用同桶或更早的有效平均值。曲线和悬停读数仍来自历史桶。历史桶有同一口径的有效网络样本时返回 `network_rate_scope`，值为 `uplink`（选定上联）或 `legacy`（旧版接口合计）。一个桶内的有效网络样本同时含两种口径时，上下行均缺测，其他指标与样本数照常返回。网络趋势查询（sparklines）同样只统计有效速率并保留有效零；混合口径桶为空，相邻两个单一口径桶的口径不同时，新口径的首个桶留空以断开曲线，之后正常返回。

### 采样、保留与历史观测

- 监控策略、覆盖规则和预览在主机最快档展示 3 秒，提交的档位仍为 `5s`。新版 Agent 正常每 3 秒同步，旧版主机最快档仍为 5 秒。探测 `5s` 的目标平均间隔仍为 5 秒，实际间隔受同步轮次影响。其他档位、用户配置和失联时长按原值往返。
- 新版标准 Compose 部署保留主机和心跳明细 72 小时。主机历史此后按 5 分钟汇总至 30 天，按小时汇总至 365 天，再按 UTC 日长期保留。心跳历史按小时长期保留。原始层天数用于探测及旧部署，实时心跳天数仅用于旧部署。所有部署的主机和探测 UTC 日基线共用聚合层天数。保留现有校验及留空继承行为。设置页不根据本地版本推断具体实例的历史覆盖。
- 详情和对比页面从 URL 解析 `window`，历史窗口共用 `24h / 7d / 30d / 90d / 1y / all`。对比页不订阅实时流，切换窗口只重读两侧运行事实，保留身份和返回来源。各自加载、重试和旧响应隔离，详情链接保留所选非默认窗口。列表若收到顶层 `history_bucket_alignment=may_be_approximate`，提示归档时间桶可能近似对齐。
- `host_metric_points` 无 `precision_seconds` 的非空点沿用 SQL 桶均值，展示桶宽。归档点的 `precision_seconds` 表示来源精度。它们按 `observed_at` 实际时距绘制，同一显示桶内可有多个实采点。跨图悬停使用同一实采时间的各项读数，禁止用其他时刻的极值、最新容量或缺测占位零拼成快照。对比页仅在各自命中的显示桶内选最近的真实点，同时显示各自的采样时间。缺桶、空点、混合网络口径保持断线。
- 详情和对比图包含归档点时，未悬停的当前读数取所显示快照中当前绑定的 `latest_host_sample`。缺少该样本时显示缺测，禁止从桶起点和实采点的绘图顺序推断最新值。悬停和选中峰值仍读取所指的历史数据。详情切换时间窗口时清除悬停和峰值选择，保留图表区域和窗口控件。
- 可选的 `history_windows` 和 `heartbeat_history` 项含 `kind`、`bucket_at`、`span_seconds`、`payload` 及可选 `approximate`。来源精度按返回的 `span_seconds` 标注，分桶近似与 `payload.Partial` 覆盖不完整分别说明。边界仅剩真实点时，即使完整统计样本数为零，也要展示实采点。旧响应没有心跳历史字段时省略该区，明确返回空数组时显示该窗口没有心跳记录。
- 归档统计只覆盖 `history_windows`，各指标分别按 `ΣSum / ΣN` 计算加权均值，最小、最大与峰值时间读取 `Stats`。按原始时间合并 `Points` 与 `Events` 实采快照，同一时刻只显示一次，不增加统计样本数。峰值时间有快照时可用键盘或指针选择，在所有主机图定位同一时刻。缺少快照只展示峰值和时间。多种网络口径不合并成一个总均值。
- 速率指标仅在 `CoveredSeconds` 为正时汇总各窗口的估算字节数 `EstimatedBytes` 和覆盖秒数。有覆盖时间但字节估算为零时，服务端省略该零值，前端显示 0 B。展示必须标注估算与实际覆盖时长，不外推到完整窗口。
- 心跳历史分别显示实时数、回填数、缺口数和最长间隔。实时数为 `N - Backfilled`，未返回的时间段留空。桶内使用 `Gaps` 和 `MaxGapMS`，跨桶按相邻实时 `LiveLast` 与 `LiveFirst` 补算，超过 10.01 秒计为间隔缺口。回填不能填补实时缺口，历史间隔不触发浏览器失联判定。
- Records 主机证据 `monitoring-evidence/v2` 的桶、指标与峰值来源支持 `telemetry_window` 和 `mixed`。保留指标、桶与峰值的一致性校验。显示实际精度及来源最粗粒度，压缩或混合数据没有 P95 时显示不可用。旧版证据及探测证据沿用原来源校验。
- 回归覆盖设置往返、长窗口静态快照、跨图峰值、有效计数加权、回填跨桶缺口、局部覆盖、近似分桶、对比悬停、证据来源。`web/e2e/monitoring-online-evidence.spec.ts` 检查桌面与窄屏几何、切换窗口和键盘选中峰值。

### Center 恢复后的心跳重连

- `GET /api/monitoring-instances` 和 `GET /api/monitoring-instances/{id}` 的实例记录可带 `heartbeat_reconnect_until?: string | null`，表示 Center 给出的 RFC3339 重连截止时间。仅当前、未归档、已接入、启用且已绑定的实例在截止前显示“等待重新连接”，并说明 Center 刚刚恢复，正在等待 Agent 上报新的可信心跳。缺省、空、无效或已经到期时按原规则展示。
- 等待期间保留最后可信在线时间、已有活跃异常、级别、数量及摘要，不把等待计入正常，也不因旧心跳额外显示数据陈旧、心跳超时或失联。采样、连接中断和监控控制仍独立展示。服务端清空截止时间或到期后恢复原有判断，退出等待本身不代表活跃异常已经恢复。
- 心跳缺失事件及活动异常沿用服务端评估时的接收证据说明。同期 Center 曾出现接收异常、检查已恢复、连续检查正常和证据不足有不同含义，均不能据此认定 Agent 离线。普通页面不读取管理员诊断接口，不按实例数量推断原因。没有相应事件时只陈述心跳新鲜度，心跳过期不代表其他采样或回填也已停止。
- 有等待实例时，可见列表只重读列表，详情只重读当前实例，每 5 秒检查一次，恢复可见时立即检查。详情在自动重连、手动重试在线证据或实时与历史互切后首次收到有效在线证据时重读一次实例，等待中的可信时间发生变化也触发重读。重读失败时在下一次有效在线证据到达后重试。WebSocket 消息格式不变，不能仅凭样本、回填、连接成功或在线时间推进提前解除等待。刷新失败保留上次结果并提示，截止时间仍生效。没有待重连实例时停止定时重读。详情后台重读不得覆盖资料、编辑令牌、管理确认、命令状态或历史图表。
- `MonitoringPage.test.tsx`、`useMonitoringDetailSources.onlineEvidence.test.tsx` 和 `web/e2e/monitoring-online-evidence.spec.ts` 覆盖资格、正常筛选、已有异常、窄屏、重连发现、截止边界、读取失败和服务端提前清空后自动退出。

### 监控详情在线证据刷新与中断

- `online_evidence` 的固定格式、数据库时钟和权限边界见 [监控合同](monitoring.md#监控详情在线证据流)。单独保存 `last_trusted_online_at` 和 `read_at`；心跳年龄、心跳新鲜度、采样年龄统一参照最新在线证据 `read_at`。运行指标重读不得改变心跳判断参照时间；图表窗口与采样 uptime 仍使用其原始语义。
- 只消费匹配实例、有效 RFC3339 时间及当前连接代次的消息；较旧读取快照不能回退已接受证据。在线证据不合并回资料记录，不覆盖 metadata draft、`metadata_updated_at`、运行并发令牌或管理确认。仅在线证据会话的在线时间允许推进，不据此恢复采样权限。
- 沿用成功读取的心跳策略，默认 5 秒 × 12。正常证据流中达到阈值后的下一条消息显示“可信心跳已超时”与“心跳超时”；新可信心跳清除提示。详情分别显示心跳和采样年龄，不以心跳超时推断采样陈旧，也不新增采样陈旧阈值。
- 断线或连续 15 秒没有有效在线证据显示“在线证据更新中断”，保留并明确标为上次读取结果，停止作为当前在线结论。已经收到过在线证据的连接按 2 秒间隔重连，重连后收到新证据才恢复判断。
- 首次握手成功但 15 秒内没有在线证据显示“在线证据自动更新不可用”及手动重试；不得循环重连或猜测服务端版本。恢复到浏览器前台立即检查时效，过期连接重新建立。
- 实时图表断线重读失败显示局部错误和重试入口，保留并标记旧图表；历史图表不随在线证据滚动。
- 单元及 Chromium 回归覆盖受控四天长停留并持续心跳/采样、阈值边界和恢复、暂停/低频/仅在线证据/回填的独立性、断线与静默、首次无在线消息、前台恢复、窗口/实例切换、迟到响应、重新绑定和资料编辑。真实浏览器受控时钟不等于经过四天的现场观察；本地模拟、真实 PostgreSQL、真实后端会话验收分别报告。

## Monitoring detail diagnostics

 `/monitoring/:id` answers three questions in order: is it abnormal now, is the evidence fresh, and what changed inside the selected window. It orders a name-first identity header with two actions, one status band, conditional notice rows, a page-level time range, one chart section, recent events, then the header management menu. Metadata and destructive lifecycle moved into that menu; there is no page-bottom disclosure. Keep health/freshness separate from pause, maintenance and binding, and show `待接入 / 已接入 / 已退役` independently of the owning VPS lifecycle; monitoring control and online evidence are separate facts.

 The header title is the display name only, with a read-only-preview badge when the build is read-only. The identity list renders only rows that have a value, in the fixed order link / provider / location / group / labels / note / ID; labels stop at three plus a count, and the note clamps to two lines with the full text in `title`. Omit cloud region codes but keep the city, and never write a "location unconfirmed" or "provider unconfirmed" sentence. Default actions are refresh and management; an unbound current instance owned by a managed VPS gets onboarding as the header primary action. Retired instances and instances whose owning VPS is archived hide the runtime group.

 The status band does not repeat the health word (正常/关注/告警/严重). It combines heartbeat, sample age, and sampled uptime on one line. Only badges that mean something appear: monitoring lifecycle, maintenance or pause, unbound or pending-fingerprint, and owning VPS archived. Enabled and bound states need no badge. Omit agent version. Heartbeat age is its own evidence and never inherits the sample time, and `last_sync` stays unrendered because batch arrival is not evidence freshness.

 Abnormal states use a filled notice well: 4px severity rail, tinted surface, mark + title + detail, and the action inside the well next to the copy (`查看事件`, `处置绑定冲突`). Binding conflict, active incidents, stale-without-incident, missing heartbeat on a bound instance, maintenance, pause, runtime-action error, and runtime-metric error share that surface. Never-bound stays the header CTA and does not add a missing-heartbeat well. Incident duration reads 已持续 N, not 持续 N 前. Provider-relation failures belong in the identity row, not here.

 The URL-backed default window is 24h, and the single range control sits in the resource-trend section head. It still governs the whole chart section. Historical windows share the instance’s online evidence stream and retain their selected snapshot. Only realtime subscribes to samples. The connection word sits beside the control, and connection status is not heartbeat evidence. Interrupted evidence is labelled as a previous read, with no current online conclusion.

资源趋势共用同一时间轴。基础八组显示 CPU、内存与交换、磁盘容量、Inode、1/5/15 分钟负载、I/O 等待与磁盘繁忙、网络下行与上行、磁盘读取与写入。窗口中有磁盘延迟、队列深度或 I/O 压力任一有效读数时追加这三组，共十一组十八条序列。四项都缺测时保留基础八组十四条序列并说明本窗口暂无对应数据，不推断主机异常。聚焦放大一行时，其余行仍按同一时刻读数。鼠标悬停、点击锁定和键盘定位共用同一选择，Escape 解除锁定。切换实例或窗口清除旧选择。

磁盘延迟 `disk_await_ms` 是采样区间内读写请求合计耗时增量除以完成请求数，单位为毫秒，没有完成请求时缺测。队列深度 `disk_queue_depth` 是区间平均在途请求数，可为小数。I/O 压力采用内核 PSI avg10 百分比，主线 `io_psi_some_pct` 表示至少一个任务因 I/O 停顿，副线 `io_psi_full_pct` 表示所有非空闲任务同时因 I/O 停顿。两线共用纵轴，与 CPU 的 I/O 等待和磁盘繁忙分开。实时、历史桶、归档实采和七日基线按相同口径显示，字段省略或为 null 时各自缺测，零是有效观测。这三组不参与现有阈值判断。

当前点、桶均值、归档实采和回填必须明确区分。缺样桶只保留时间位置，不计入最新、峰值、同期中位数或连线。真实零值仍显示。只有绑定样本或选中时刻的真实快照可以提供 CPU 窃取率。选择归档峰值时，其余指标显示同一时刻的值，不能各自取峰值。历史统计按指标有效样本数加权。心跳回填和实时接收分开计数，空窗口不伪造可用时间范围。只有最新网络快照时仍展示采样时间、速率及口径，曲线区明确显示无样本。运行时长不得由浏览器自行递增。

详情和单图放大共享完整刻度、局部刻度与七日基线开关。完整刻度从零开始，局部刻度按本行所有曲线及已显示的基线留出余量。鼠标悬停、触摸点按和键盘定位共用一个选中时刻。详情各行沿同一游标在各自图内就近显示读数，时间只标一次。各行无法同屏或空间不足时，在选点旁合并显示窗口内全部资源和序列，单图放大也使用这一浮层。提示随空间换侧，窄屏可移至选点上方或下方，短屏可分行避开选点，保持选点和全部读数可见且不溢出。缺测显示“—”，不借用其他时刻的值，保留真实零值和已开启的当前资源主线基线。再次点按同一位置或在图上按 Escape 解除锁定。

历史窗口按显示桶宽判断相邻原始桶和归档实采点的连续性，密集归档不能使近期连续桶断线或被标成尾部无样本。实时窗口使用实际采样节奏。显式空桶、指标缺失和网络口径切换处保留断点，长时间空档不跨线。单个有效点也应可见。

实时样本不足三个时，连线及尾部静默按生效主机采样档位判断。按规则顺序取首个命中实例标签且指定主机频率的覆盖值，否则使用全局档位。最快档兼容 3 秒和 5 秒采样。放大图注明显示点均值，混合窗口按点数统计，标明归档实采或桶均值。显示桶宽不代表归档点之间的时间间隔。

原始桶和归档实采可以具有相同时间戳。键盘逐点移动保留来源，选择归档峰值时，统计、详情和放大图均显示对应实采点。

七日基线由用户显式开启，当前 30 天窗口复用已加载的 `projection=detail` 曲线点，否则按实例读取 `runtime-facts?window=30d&projection=baseline` 的 `host_metric_points`。单次失败提供重试，关闭或离开时取消在途读取，切换实例后旧响应不能覆盖新实例。前七天每天在同一时刻前后半小时内取该指标最近的一个有效点，跳过缺测，保留真实零值，至少四天有样本才取中位数。基线和归档读取不改变所选窗口和实时订阅。入口延迟与双机对比保持各自的坐标、数据源和独立缩放语义。

基线只对照每行主序列。即使与实测重合，也保留可辨的虚线与选点基线读数。详情按可绘制的曲线、放大图按当前指标区分读取中、失败、无数据和同期样本不足。长窗口标明最近 30 天的历史覆盖限制，缺少同期依据的部分留空。

 Recent events show at most three rows without object ids, and the history / activity / records / evidence entries are always present, so the history drawer stays reachable with zero events. Empty, loading and failed event states are one quiet line beside those entries, not a zero-count card. When `last_action` exists, the header also surfaces a quick trigger to inspect the latest command result.

 Dangerous confirmations freeze the subject, display name, action and record version, and require renewed review if that version changes; review counts, blockers and warnings appear above the reason field inside the confirmation (with the 11 retire DB table counts collapsed inside `<details className="monitoring-retire-counts">` by default, expanding on demand). Preserve metadata If-Match protection, center-issued installation commands and token secrecy. Detail, comparison and history returns retain validated list query/selection and source-VPS navigation state.

## Monitoring list workbench

`/monitoring` is the current VPS runtime-monitoring list, with a separate detail page; it has no archived/all scope switch. Place attention views below the compact title using the same shared Tabs pattern as subscriptions. Below them, keep every immediate filter visible in the shared FilterBar, followed by compact search on the right and an explicit `对比` trigger beside the batch dropdown at the far right. Do not collapse filters behind a disclosure or an Apply step. The first table column is fixed-width multiselect; comparison can be entered from both the explicit `对比` control and the batch dropdown when two distinct instances are selected. Give name, health, and heartbeat bounded practical widths; resource history takes all remaining table width rather than proportionally stretching the earlier columns. Version persisted column layouts when their schema changes so old preferences cannot misassign widths. Names remain native detail links with concise `provider · region · city · group` metadata underneath; rows also navigate to detail. `/monitoring/compare` wraps in `.page`, rejects self-comparison (`id=a&id=a`), loads both instances via `Promise.allSettled` so either side retains identity metadata and per-pane `重试` on runtime failure, synchronizes chart hover readouts (`hoveredAt`) across both panes, aligns load Y-axis maxima across peers, and reads user `incident_defaults` thresholds from settings.

The health column is an attention cell, not a reassuring status. Do not render 正常. Show 关注/告警/严重 with the issue summary and incident count. Maintenance, pause, unbound, and pending-fingerprint occupy that cell and must not stack with 正常. Missing heartbeat on a bound instance is 未知; never-bound is 未绑定, not a second 未知. Fresh heartbeats need no extra copy. The list header action “从未关联 VPS 接入” creates a monitoring instance from an unlinked VPS; the detail header “接入 agent…” issues a command for an existing instance — do not merge the two. 24h trends stay three sparklines (CPU / memory / disk); do not put eight detail tiles in a row. Preserve resizing for data columns and a named keyboard-focusable narrow-window table scroller rather than shrinking text.

The list is a manually refreshed snapshot except during the bounded Center recovery window above. Relative heartbeat age and freshness use the same successful list-read instant. Only validated, successfully read global incident defaults provide the heartbeat threshold; settings failure leaves timestamps readable without an invented policy. Online freshness uses only Center-persisted `last_trusted_online_at`; accepted backfill and sample timestamps cannot refresh it. Evidence-only sessions can refresh online evidence while collection remains stopped. Outside the recovery window, missing or invalid heartbeat evidence is unknown consistently across cells, health filters, abnormal counts, and ordering. Pause, maintenance, and binding remain independent. List, trend, and policy failures have local retry paths; an in-place list refresh failure retains explicitly labelled prior data.
Uptime and two-line upload/download network rates follow heartbeat, before **24h 资源趋势**. They come from one authenticated batch of latest host observations, not per-row detail fetches or trend averages. Display the actual sample age and timestamp; uptime is the sampled system uptime and never advances in the browser. Host sampling cadence is independent of heartbeat freshness, so do not invent a shared stale cutoff or describe these values as live. Missing samples and unknown/invalid rates display an em dash; an explicitly valid zero rate remains zero. Runtime-summary refresh failures retain a labelled previous snapshot with their own retry. Keep these two columns bounded and preserve enough trend width through local horizontal scrolling on narrow screens. Cycle traffic and country information are not part of this list.

The 24-hour resource values are downsampled history, not instantaneous metrics. Empty buckets are missing evidence, not zero utilization; genuine zero remains a value. Gaps retain their time position and all segments share one vertical scale. A missing source and a failed source are not the same empty state.

On the server, the runtime-summary batch seeks the latest matching sample per instance, preserving the current binding and deterministic latest ordering. The 24-hour trend read scopes the raw history scan by instance and observation window so that older retained samples do not dominate list load time.

Search, quick view, filters, sort, and row selection are URL-backed. View navigation pushes history; filter edits apply immediately, replace history, and preserve unrelated query fields and history state. Selection is limited to visible eligible instances, with no two-row cap on batch selection. Detail and comparison return through the validated `monitoringListHref`; the existing source-VPS navigation remains independent. Batch confirmation uses frozen selected IDs and the same frozen count, excludes retired records, historical instances and instances whose owning VPS is archived, and keeps failures visible after submission.

Monitoring and entrypoint detail pages lead with compact identity and current observations. Keep management and history subordinate, incident/event failures independently retryable, and missing or disabled probes distinct from failed observations. An empty incident list is not evidence that every runtime source is healthy. Onboarding names its monitoring instance, obtains installation commands only after an explicit request to the center, and keeps sensitive copy/reveal controls inside the authenticated dialog. Pending issuance or copying prevents dismissal; a closed, replaced, or unmounted dialog must not start copying a late response or restore its command. An already-started clipboard write cannot be cancelled. Probe and onboarding dialogs keep their action footer outside the scrolling body.

VPS-to-monitoring navigation retains `return_vps` and inventory history state independently of the one-shot `onboarding` flag. This is source navigation, not proof of a current association: keep actual association results truthful and provide an explicit source-VPS return when that destination is otherwise unavailable, including relation failures and unavailable monitoring details. Install-command errors use the center’s stable error code: an owning-VPS-archived rejection is not a configuration failure, and an unclassified conflict must not be guessed to be one. Existing configuration preflight remains before token issuance; these codes do not change eligibility-check precedence.

VPS monitoring freshness uses the center’s existing persisted heartbeat interval and stale-interval threshold. An old observation is stale evidence, not a new business state or an instruction to notify; a missing first heartbeat remains distinct from a previously observed instance becoming stale. Keep known historical health visible with its freshness qualifier, and do not summarize incomplete observations as currently healthy.


## 图表兼容与安全回归

已落地详情重做的长期要求：不得为只有快照的字段伪造历史；无效网络与缺桶保持缺测，显式零值保留。`MetricChart` 的第二序列必须等长且逐点 `observedAt` 相同，只有通过校验的序列参与空态并集；每条序列独立保留 null/gap。新增单点、阈值标注和布局选项必须 opt-in，未传入时保留既有消费者默认行为。

回归覆盖主序列全空而有效第二序列有值、非法第二序列、单点默认与 opt-in、空阈值 label、Compare 与 Evidence renderer。Target 图表使用自己的真实消费者，不借用主机指标语义。路由 CSS 只依赖已登记 owner；清理样式前验证动态 modifier 和其他页面消费者，不能依据单次字面 grep 删除共享规则。安装 token 保密、metadata If-Match、冻结危险操作主体与版本、绑定确认和零事件历史入口继续由本合同对应章节保护。

## CPU 缺测呈现

- `HostSample.cpu_rates_valid?: boolean | null` 与 usage/iowait/steal 整组有限 `[0,100]` 共同判定。nil legacy 允许范围内值，false 始终不可用；HTTP latest/recent 与 WebSocket seed/append 都经 `hostCPURate` 收敛，真实零不变 null。
- 详情 CPU/iowait 和对比 CPU 卡无 hover 时，纯原始序列定位最后一个 `sample_count > 0` 的 host point，跳过尾部空桶，但不能越过有样本的 CPU null 回看旧值。含归档点时改用当前绑定的最新原始样本。当前样本或桶的 CPU 不可用时显示 `—`、`CPU 采样不可用`及中性样式；完全没有 host 点才显示“暂无观测数据”。hover 保留所指桶值/缺口/时间，其他指标行为不变。
- 列表 CPU 使用同窗同桶内存/磁盘最后有限下标的较大者定位当前 host 点，再读取对应 CPU；不能对 CPU 使用 lastNonNull。当前 null 不隐藏历史曲线，任何有限历史值（含零）仍绘制，全部 null 才用空态。没有非 CPU host 点才是“暂无观测数据”。
- CPU 缺测不推导整机无数据、在线变化或健康色，不增加列表 CPU summary，也不改变 runtime source 的身份/权限/时序策略。

# 数据保留合同

## 范围与接口

`internal/center/settings`、`internal/center/retention`、`store/retention.go` 和 Settings 数据保留面板共同实现此合同。
设置 `retention_policy` 包含 `raw_layer_days`、`aggregate_layer_days` 与可选的 `live_heartbeat_days`。旧配置和响应缺少此字段时继承原始层。保存时省略该字段保留当前值，传 `0` 恢复继承。设置页通过清空实时心跳输入恢复继承。

| 数据 | 默认保留 | 规则 |
| --- | --- | --- |
| 普通 Compose 主机性能、心跳原始明细 | 72 小时 | 截止时间前的明细分批并入历史窗口后删除；保留恢复前缀、最近心跳和当前绑定周期最近主机样本 |
| 探测观测 | 30 天 | `raw_layer_days` 为 30–365，按 `observed_at`，严格早于截止时间才删除 |
| 实时心跳短窗口 | 跟随原始层 | 设置为 1 天至 `raw_layer_days`；普通 Compose 保留 72 小时明细及恢复前缀，旧 profile 沿用短窗口清理 |
| 主机与探测 UTC 日基线 | 365 天 | `aggregate_layer_days` 为正整数，按 UTC `bucket_date`，不删除截止日桶 |
| 主机历史窗口 | 长期 | 五分钟窗口至 30 天、一小时窗口至 365 天、更早按 UTC 日窗口长期保留 |
| 心跳历史窗口 | 长期 | 按小时保留计数、实时接收间隔及回填信息；回填不补造实时在线证据 |
| 事件、通知记录、生命周期审计、业务历史、低频 IP 质量报告及脱敏原始结果 | 长期 | 不参与定时按天清理 |
| Agent 会话、重放水位与有界批次收据 | 独立协议生命周期 | 原始心跳清理不得删除最后可信在线时间、曾接入事实或重放水位；收据仅由持久退休下界推进原子清理 |
| 远程命令 stdout/stderr | 24 小时 | 保留现有 `output_expires_at` 安全清理及读取时隐藏；永久命令元数据审计不含输出 |

归档、退役、恢复和维护都不改变数据的发生时间，也不重置保留起点。归档后的原始数据按相同策略清理；业务历史与 IP 质量继续可查。

普通 Compose 使用 `public.telemetry_windows` 存储历史窗口；没有此表的既有数据库 profile 继续使用旧的原始层和日聚合规则。探测数据与日基线仍遵循原设置，事件、通知和最后可信状态不因窗口压缩删除。旧事件缺少回填标记时，保留看板判定所需的同时间回填原始行，且不将其重复压入窗口。调整原始层天数不会恢复已经压缩的主机或心跳明细。

主机历史按同一时刻整条采样选点。首尾值、明显的磁盘跳变及多个指标相对相邻点的显著偏差共用每窗至多 8 个普通代表点。独立事件、重启和容量变化证据另存。均值依据全部有效值的和与数量合并，极值保留原时间，不能从代表点反推统计量。速率累计量只估算同一批内相邻有效采样之间的覆盖，忽略跨批、回填、重启、统计口径变化及超过 10.01 秒的间隔，同时返回有效覆盖秒数。不能用作完整计费流量。心跳按实时接收时间统计超过 10.01 秒的间隔，回填只贡献数量，迟到实时段重叠导致无法重建内部缺口时标记覆盖不完整。

压缩时对照前一批保留的真实端点，跨 UTC 日的重启和容量变化仍单独保留。主机相邻观测间隔超过 5 分钟加 10 毫秒时断开历史曲线，按实际覆盖段合并迟到数据。低频采集也可能出现空档，空档本身不能证明机器离线。

## 实时心跳短窗口

- 旧 profile 先按原始层常规到期清理，再在同一事务内对每个实例提前清理最多 4,096 条符合条件的实时心跳。普通 Compose 按 72 小时分批压缩，不提前删除短窗口行。边界值保留。
- 候选仅限非回填行。实例须已有掉线恢复查询所需的完整最新实时行前缀，长度与该查询共用，当前为 768 条。只有候选的 `received_at` 严格早于整个前缀，且 `observed_at` 不晚于前缀中任何一行时才可提前删除。这样按旧窗口继续推进截止时间时，只要该候选仍可见，这些更新的行也仍可见。排序前缀中某些旧观测先到期的场景会保留可能重新进入查询的候选。
- 优先级更高的实时行也会遮盖被提前删除的候选在 Records 最近 agent 版本查询中的位置。回填心跳继续按原始层到期，可用于保有期限内旧事件的回填判定。缺少前缀、接收顺序和观测时间交错时，部分行可能超过短窗口才清理。
- 探测原始层仍按设置保留。主机和心跳在普通 Compose 上保留 72 小时明细，较旧的数据读取历史窗口。提高实时心跳窗口无法恢复已经清掉的行。
- 启用后 JSONB 中出现 `live_heartbeat_days`。旧版 Center 严格解码设置，碰到这个键会使整个设置读取失败。对已有授权且其余条件兼容的应用回滚，先在支持该字段的新版清空并保存以恢复继承，确认数据库键已移除，再切换到旧版。已清理明细若需恢复，须使用协调备份恢复点。

## 聚合与事务

Center 新建的 worker 首次立即运行，以后从每轮结束起间隔一小时，每轮重新读取并校验设置。备份围栏解冻时，同一 worker 未到期只等剩余时间，恰好到期或已逾期立即补一轮，不追跑多个周期。读取设置或原始数据与日聚合事务被围栏取消、尚未提交时，解冻后重新尝试；若已提交，即使独立的命令输出清理被取消，也不提前重做聚合。普通失败和跳过仍按原间隔调度，不计为成功。进程重启不继承上次到期时间。

原始数据与日聚合在 Repeatable Read 事务中处理。普通 Compose 每事务最多处理各 5,000 条主机及心跳明细和各 5,000 个待升级窗口，先将完整主体日的主机基线封存，将选中明细合并到窗口，再精确删除这些明细；窗口升级同样先合并后删除来源。晚到数据按发生时间进入适用层，与已有窗口增量合并。批次和不同跨度窗口在时间上可以重叠，读取须同时纳入窗口及仍保留的 raw，不能按时间范围去重。事务失败回滚本批全部变更；有积压时一分钟后继续压缩，探测和近期主机日基线仍每小时刷新，清空后恢复每小时调度。其他 profile 沿用原有完整日桶及原始层清理。事务通过 `pg_try_advisory_xact_lock(hashtextextended('houfeng:retention',0))` 排除重叠 worker；未取到锁返回 `Skipped=true` 并回滚，不记录 completed，也不清理命令输出。

仅 PostgreSQL `40001`（序列化失败）与 `40P01`（死锁）会触发整笔重试，最多三次 RR 尝试；每次失败先完成 rollback，再等待 50ms、100ms，等待可被 context 取消。三次使用同一 now/policy；只报告最终已提交事务的计数，不累加失败尝试。同步身份校验与同步后、周期巡检的 incident 非键投影使用 `NO KEY UPDATE`，允许日桶外键的 `KEY SHARE`。保留原对象版本 `xmin` 校验、写写互斥与退役/降权保护。

raw/aggregate 提交成功后，worker 先记录 `retention pass completed`，再调用独立 Read Committed 事务 `ClearExpiredCommandOutputs(ctx,now)` 清理到期命令 stdout/stderr。RC 在等待并发写入后重新检查当前行的 status/expiry，不能用旧快照清除新命令或新输出。成功单独记录 `command output cleanup completed` 及 count；失败单独记录 `clear expired command outputs failed`，不会将已提交 raw 清理描述为回滚。读路径继续隐藏到期输出。

原始截止时间触及的 UTC 日桶及更早桶在同一聚合语句中标记 `finalized=true`（日桶起点严格早于 raw cutoff；cutoff 恰为午夜时，截止日桶尚不封存）。普通 Compose 主机以 72 小时截止为准，仅处理本批涉及的主体日，先读取该主体的完整日再封存；probe 与其他 profile 仍按原始层设置处理。批次先去重主体日并跳过已封存桶，再读取完整原始日；每小时刷新也先按主体日排除封存桶，避免反复扫描截止日仍保留的明细。输入按完整主体/UTC 日排除已有 finalized 桶：host 用实例+日，probe 用 target+probe item+日，不能误排除同日其他主体或探测项。后续 upsert 也仅更新未 finalized 的桶；这样部分原始数据被删除后，剩余数据或晚到回填不会覆盖原有完整聚合。当前 UTC 日不提前聚合；仍保留完整原始数据的历史桶可以接纳回填并按完整 raw 重新计算 avg/count/p95，不增量叠加。超过原始保留窗口的晚到数据不能重新改写已封存桶。

设置缩短保留时间时也必须先聚合并封存涉及桶，再执行删除。不能先清理后补算，不能把较小样本集覆盖到已封存桶。扩大保留期限不会恢复已删除的原始数据或聚合。

CPU usage/iowait/steal 的 avg/max 只纳入整组可用行：`cpu_rates_valid is not false` 且三个值均在 `[0,100]`。三个 nullable 有效计数为 `cpu_valid_sample_count`、`cpu_valid_backfilled_sample_count`、`cpu_valid_maintenance_sample_count`；新聚合必须写非 NULL（包括零），分别计可用、可用且回填、可用且维护。总 host sample_count 及非 CPU 聚合不变；整日无可用 CPU 时六个 CPU avg/max 为 NULL，非 CPU 日聚合仍保留。

迁移仅添加 nullable marker/count 并放开六个 CPU avg/max 的 NOT NULL，不默认填值、不历史回填或重算 finalized。计数必须非负，CPU 子计数不大于 CPU 有效数，有效数不大于 host 总数；legacy NULL 分别按原 host 总数/回填数/维护数解释。历史范围内 guest 偏差不可恢复，不反推或宣称已纠正；范围外、NaN/Infinity 的 legacy CPU 不成为新聚合或趋势基线。raw 清理后不能由日聚合复活伪零。

## 运行和容量核对

设置页运行诊断展示本进程最近一次保留尝试的状态、开始时间和耗时，以及最近一次成功提交的时间、策略、模式、压缩标记、续批标记和已提交计数。未成功提交前这些结果为未知；续批标记只表示仍需继续处理，不是精确积压量。命令输出清理单独展示成功、失败或取消，其失败不会改变已提交的保留结果。进程重启后诊断状态重新开始，日志仍用于追查更早的运行记录。

在当前部署的 Center 日志中检查最近一次 `retention pass completed` 和之后的失败记录。成功日志包含用时、原始层和实时心跳的观测截止时刻、日聚合的 UTC 上界、汇总行数以及到期删除总数。其中 `deleted_live_heartbeats_early` 是 `deleted_heartbeats` 的子集。失败日志保留阶段与数据库错误。日聚合上界只代表本轮处理范围，实际覆盖以落库桶为准。原始数据尚未到期时，零删除可以正常。

`elapsed_ms` 包含整笔保留事务的重试及等待，不含独立命令输出清理。成功日志另列最终提交尝试中各条 SQL 的耗时（毫秒）：主机和探测聚合 `aggregate_hosts_ms`、`aggregate_probes_ms`，原始心跳、短窗口心跳、主机采样、探测观测清理 `delete_heartbeats_ms`、`prune_live_heartbeats_ms`、`delete_host_samples_ms`、`delete_probe_observations_ms`，过期日桶清理 `delete_host_buckets_ms`、`delete_probe_buckets_ms`。不足一毫秒或未启用短窗口时相应值为零。分段之和不代表总耗时。

用间隔采样比较实际增长。下面的 PostgreSQL 查询为只读，`n_live_tup`、`n_dead_tup` 为估算，写入与删除计数须在同一统计周期比较。

```sql
SELECT clock_timestamp() AS checked_at, bas.relname,
       pg_table_size(bas.relid) AS table_bytes,
       pg_indexes_size(bas.relid) AS index_bytes,
       bas.n_live_tup, bas.n_dead_tup, bas.n_tup_ins, bas.n_tup_del, bas.last_autovacuum
FROM pg_stat_user_tables bas
WHERE bas.relname IN ('monitoring_instance_heartbeats', 'host_samples', 'probe_observations');

SELECT 'host' AS kind, count(*) AS buckets, min(bucket_date), max(bucket_date), max(updated_at)
FROM monitoring_instance_host_sample_daily_aggregates
UNION ALL
SELECT 'probe', count(*), min(bucket_date), max(bucket_date), max(updated_at)
FROM target_probe_daily_aggregates;

SELECT pg_database_size(current_database()) AS database_bytes, pg_current_wal_insert_lsn() AS wal_position;
```

按实际活跃实例、实际每秒写入量、保留天数、样本与索引计量估计平衡存量。探测还要计入实际执行者与任务数量。普通 DELETE 和 autovacuum 可以让已分配空间供后续写入重用，文件大小不一定随行数立即下降。分别跟踪活行、表和索引文件、WAL 产生量、宿主磁盘及日志，覆盖积压清理和随后稳定写入。保留任务不会调整采样频率或清理业务数据。

## 验证

- `internal/center/settings`：默认 30/365、30 与 365 边界、29 与 366 拒绝、已移除低频 TTL 不再序列化。
- `internal/center/retention`：启动执行、每轮加载最新设置、取消与失败后的继续处理；Skipped 或失败不记录 completed 也不清理输出；已提交 pass 先记录 completed，再独立记录输出清理成功/失败；并发读取诊断时区分最近尝试、最近提交和独立清理结果。
- `store/retention_test.go`：事务隔离、整笔有限重试、失败计数丢弃、回滚先于取消、重叠跳过与独立 RC 清理；不以 SQL 字符串断言实现。
- `TestPostgresIntegrationRetentionPreservesHistoryAndFinalizedBuckets`：真实数据库与独立 runtime 角色验证 UTC 午夜、缩短保留、缺失旧桶、完整未封存桶重算、CPU 有效性、probe p95、按主体/探测项隔离 finalized、晚到残留不覆盖封存、永久业务事实与清理失败原子回滚。
- `TestPostgresIntegrationTelemetryRetention`：普通 profile 的原始数据保护、窗口压缩、完整日基线及迟到数据合并。
- `TestPostgresIntegrationTelemetryRetentionBoundedBatches`：5,000 条批次跨主体日、完整基线、封存后的迟到回填、同日不同主体、近期未封存日重算以及删除失败回滚。
- `TestPostgresIntegrationTelemetryRetentionConcurrentSync`：同步和保留事务不同提交顺序下的明细选择与保留。
- `TestPostgresIntegrationRetentionConcurrentSync`：RR 快照后 committed/pending 非键父更新、旧 FOR UPDATE 的 40001 对照、同步与退役/降权互斥、重叠保留跳过、真实 PostgreSQL 40001/40P01 三次尝试/取消、RC 命令替换竞态、聚合之后到达的旧 raw 不会被同轮删除。测试以事务事件及 `pg_blocking_pids` 建立 barrier，不靠 sleep 猜测交错。
- `TestPostgresIntegrationRetentionConcurrentIncidentProjection`：RR 快照建立后，分别经完整 agent 同步后处理、周期巡检提交实例与目标非键投影。保留与对应日桶外键兼容，首轮提交且只清理快照可见的到期明细。
- `TestPostgresIntegrationRetentionLiveHeartbeatWindow`：继承、严格边界、批量收束、回填见证、最近版本、稀疏回执、观测顺序交错与长期窗口后续前移。
- `TestPostgresIntegrationRetentionRollingLiveHeartbeatLoad`：25 和 40 个实例按当前 Agent 每三秒一条、每实例每小时 1,200 行的写入量跨过短窗口，观察连续多轮写入和清理后的行数、表和索引分配及 WAL。此前五秒一条的结果是历史基准，不代表当前写入速率。夹具跳过窗口内中间数据，用于验证滚动机制和速率，完整存量与空间重用须在实际运行窗口连续量测。

历史手动删除入口不属于本次范围；不得把新的保留设置解释成手动清理授权。

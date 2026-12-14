# Records 私有草稿与发布

## Scenario: Records private drafts, bounded checkpoints, and atomic publish cleanup

### 1. Scope / Trigger

- Trigger: 修改 `internal/center/records/drafts.go`、`internal/center/store/record_drafts.go`、revision command 的 draft publication 字段、`record_drafts` / `record_draft_checkpoints` SQL，或 draft expiry cleanup 时。
- 该场景覆盖作者私有 server draft、精确 ETag PATCH、bounded checkpoint、显式 discard/revoke，以及与正式 revision transaction 同生共死的 publish cleanup；浏览器 buffer、Records HTTP DTO 与永久删除 core purge 由各自 owner 继续闭合。

### 2. Signatures

```go
type DraftRepository interface {
	GetDraft(context.Context, string, string) (Draft, error)
	CreateDraft(context.Context, DraftCreateCommand) (Draft, error)
	PatchDraft(context.Context, DraftPatchCommand) (Draft, error)
	DeleteDraft(context.Context, DraftDeleteCommand) error
}

func (r *PostgresRecordDraftRepository) ClaimExpiredDrafts(
	context.Context,
	uint64,
) ([]string, error)

type RevisionCommitCommand struct {
	// Existing revision fields omitted.
	DraftID   string
	DraftETag DraftETag
}
```

- `DraftPatchCommand.BaseRevisionID` 为空表示沿用草稿基准；非空且不同于当前基准时是改基准（rebase），只允许已有记录草稿。HTTP PATCH body 只接受可选 `base_revision_id`，`record_id` 仍不可变。
- `DraftID` / `DraftETag` 是 optional pair：两者同时为空表示非 draft 正式保存；两者同时有效表示 publish。
- `ClaimExpiredDrafts` 的 `limit` 闭合为 `1..100`，返回同一事务实际删除的 draft IDs。

### 3. Contracts

- draft payload 是 immutable canonical JSON object；payload hash 与 ETag 必须从 persisted payload、draft ID、author、version 重新计算验证，不能信任数据库中的摘要列或客户端项目/作者字段。
- `GetDraft`、list、PATCH 与作者操作的 cleanup 使用 author-scoped routing SQL；该 SQL 必须在返回 metadata row 前以 correlated `not exists` 排除 existing-record draft 的 `fenced|committed` reservation，并在过滤之后应用 list `limit`。错误作者与已 reserved 的 existing-record draft 在 payload read 前得到 `ErrDraftNotFound`；`record_id is null` 的 new-record draft 保持可见。
- routing SQL 的原子 reservation filter 不能替代 race recheck。PATCH 在一个 admitted pgx transaction 中按 `atomic routing -> optional mutation-fence recheck -> author row FOR UPDATE -> exact ETag -> update -> checkpoint -> expiry prune -> newest-20 prune` 执行；Get/list 使用 read-fence recheck。非改基准且相同 canonical payload 时只续 `updated_at/warning_at/expires_at`，不增加 version、发行 checkpoint ID 或写 checkpoint。
- C81 在 `record_drafts` 的 INSERT/UPDATE/DELETE 与 `record_draft_checkpoints` 的 INSERT/DELETE 上执行相同的 source/launch 准入；`record_id is null` 的独立草稿也不能绕过。缺失或过期 launch、closed 登记、activation/manifest 漂移拒绝写入；较早级别的锁只能 NOWAIT 获取，竞争返回 `40001` 并重启整个事务。受限 core purge/recovery 只可凭当前事务、当前 backend、精确 record 的私有 `core|recovery` effect scope 删除对应草稿及 checkpoint；runtime 无权创建 scope，其他 record、effect、事务或 backend 不能复用。
- 改基准请求在 mutation-fence recheck 之后、author row `FOR UPDATE` 之前先以 `for key share` 锁定并读取记录根，锁顺序与附件上传（记录 `FOR UPDATE` -> 草稿 `FOR UPDATE`）和草稿创建一致，避免交错死锁；`exact ETag` 之后要求目标等于 `current_revision_id` 且 lifecycle 为 active，再与 payload 一起更新 `base_revision_id`。即使 payload 未变也推进 version/ETag，使其他标签页持有的旧 ETag 失效；payload 未变时不发行 checkpoint ID、不写 checkpoint。service 先用当前授权预检：ETag 不符返回 `DraftConflictError`（不能借改基准覆盖另一标签页的修改），头不符返回携带当前头与服务端草稿的 `DraftRevisionConflictError`；store 内复核失败返回同一 typed error。草稿 ID 不变，因此草稿拥有的附件归属不受影响；不得用 discard + create 代替。
- 内容变化时每个 `date_bin(..., 5 minutes, fixed origin)` bucket 最多一个 immutable checkpoint；保留最新 20 个并删除 `checkpoint_expires_at <= transaction_timestamp()` 的行。draft inactivity TTL 为 90 天，warning boundary 为 expiry 前 7 天；所有时间以 database transaction time 为准。
- discard/revoke、publish cleanup 与过期清理在删除 checkpoints/draft 之前，于同一 transaction 释放仍归该草稿所有（`record_attachments.draft_id = D`）的附件：`draft_id` 是不可延迟的 `on delete restrict` 外键，不先释放就会以 FK 错误变成 500。publish 时被新修订引用的附件已由 revision participant 转给记录，只释放其余的（包括 created/uploading/quarantined/rejected/expired 与未引用的 available）。释放在已持有草稿行锁之后进行，按 `quota account FOR UPDATE -> attachments/uploads FOR UPDATE -> processor workspaces FOR UPDATE -> processor jobs FOR UPDATE -> busy 判定 -> lock blob_objects -> 删除 workspaces/jobs/parts/uploads/attachments -> 写回配额` 执行，与处理器完成（quota -> upload/attachment -> job）、工作区清理与回执重放（workspace -> job）、放弃上传过期及 Blob GC（`blob_objects -> parts`）的锁顺序一致；记录永久删除的附件 purge 也先锁配额账户、再取 `blob_objects`/分片表锁，不能反过来，否则会与另一草稿的释放互等。配额：未完成上传退回预留，available 退回逻辑字节，rejected/expired 不变；只被上传分片引用的对象以 `ensureAttachmentBlob` 登记为 Blob（新增时计入物理字节），留给 Blob GC 按 24h 宽限回收，不在请求事务内删除物理对象。处理器持有未过期租约、存在未 purge 的处理工作区、S3 临时对象未删除，或上传/预览仍有未完成（非 `completed`）的 publication intent 时返回 `ErrDraftAttachmentsBusy` 且不改动任何行（intent 在分片记录时即被消费，只有写入中途中断的上传会保持忙，直到 intent 过期清理完成）。为防止释放之后才登记的孤立 intent，`PrepareBlobPublication` 在同一事务先 `FOR SHARE` 锁定并复核所有者（上传行或预览所属处理任务），再取 Blob/分片表锁；所有者已被释放时上传返回 `ErrAttachmentOwnerNotFound`、预览返回 `ErrProcessorClaimLost`，不登记 intent；所有者不在可写入状态（上传非 created/uploading、预览任务非 claimed）时立即拒绝（过期上传为 `ErrUploadExpired`），不去等 Blob 表锁，避免与先取 `blob_objects` 表锁、只删除终态所有者的永久删除互相等待；同一对象正被 GC 删除时同样视为忙。过期清理在 claim SQL 的 `limit` 之前排除附件仍在处理的草稿，避免它们反复占满批次；claim 后仍可能因 GC fence 等瞬时原因变忙，因此对每个拥有附件的草稿开 savepoint，忙则回滚该 savepoint 并跳过、留待下一批。新 S3 上传经 Center 代收，浏览器未提交正文时没有临时键或远端写入，可按未完成上传释放预留。已派发而结果未知的上传继续保留责任。旧版已分配临时键且无法确认版本的上传仍判为忙；已知版本清除后释放草稿也不解除旧预签名责任。普通 Blob GC worker 尚未在生产接线，释放后的孤儿 Blob 暂不回收。
- discard/revoke 与 publish cleanup 都先删除 checkpoints 再删除 draft。publish 必须在现有 revision transaction 内锁定作者 draft，校验 exact ETag 及 create/new-draft 或 update/same-record-and-base shape，在 formal revision/no-change 成功后、idempotency complete 前 cleanup。任一 conflict 或 cleanup error 回滚正式事实并保留 draft。
- existing-record HTTP draft publish 在准备草稿、证据或 Comparison 之前查询 completed claim，并在普通 runtime admission、当前成员、content read fence、当前与历史 revision 的读取授权下验证回执。回执以版本化 digest 精确绑定归一化 actor scope、project、route record、idempotency key、原始 base/lock/authorization CAS、draft ID/强 ETag、有序 capture/existing evidence 输入或完整 Comparison token、原 semantic request fingerprint 与精确结果 revision/created 标志；claim 与已删除草稿、revision/activity/outbox 同事务完成。replay 返回原状态（created 为 201，否则 200）、原 revision 时间和原 CAS（仅 created 加一），不受后续头或归档影响。
- writer 在 locked replay 时同样验证现代回执；不匹配不能降级成 semantic replay。直接 runtime 保存与 bare legacy 行继续使用原 semantic fingerprint。仅 evidence-free HTTP legacy 请求且结果无 evidence，才能用 immutable 结果 author/save reason/hash（no-change 使用当前授权 actor 和 base 的 save reason/hash）重建并精确比较旧 fingerprint；无法证明的历史请求保留原响应，不猜测已消费 capture 或 Comparison。
- 首次读取未命中后，如果草稿、证据准备或 CAS 因并发赢家而失败，至多重新查询一次 completed proof；没有 proof 时保留原错误，不重复 mutation。completed claim 按现有 `ResolveIdempotencyV1` 在行保留期间重放，不刷新 expiry；timestamp-limited completed-key peek 不能授权新的 capture 或过期 Comparison 准备。
- 普通 draft create/read/PATCH/discard/revoke/expiry cleanup 不写 `record_domain_activities`、`record_outbox`、search 或 notification；只有 publish 成功产生正式 revision 既有的 activity/outbox。
- `ClaimExpiredDrafts` 必须在 claim SQL 中、`order by/limit` 之前以 correlated `not exists` 排除 existing-record draft 的 `fenced|committed` reservation，同时返回 nullable `record_id`。claim 完成后、任何 checkpoint/draft delete 之前，对去重后的每个非空 record ID 再执行 mutation-fence recheck；并发 reservation 命中时整批 rollback。`record_id is null` 的 new-record draft 不受对象 reservation 过滤影响。
- expiry cleanup 先以有界 discovery 收集候选，再按 namespace→record→draft→quota/Blob 顺序锁定并复核；discovery 不授予 ownership。竞争中的 worker 可选中同一窗口，随后 `SKIP LOCKED` 返回不足 limit 或空批次；空批次不证明全局无待清理项。无竞争且已知 eligible 的剩余项必须在后续有界调用中清空。
- duration 以 Go `time.Duration.Microseconds()` 作为 `bigint` 传入。一个 bind 参数乘 interval 可沿用现有 SQL；两个参数先做减法时必须显式 cast 两侧为 `bigint`，否则 PostgreSQL parse 会对 `unknown - unknown` 返回 `42725`。

### 4. Validation & Error Matrix

| 条件 | 预期行为 |
| --- | --- |
| draft ID、author、payload、policy 或 optional publish pair 非法 | 对应 `ErrInvalidDraftCommand` / `ErrInvalidRevisionCommand`；SQL 前拒绝。 |
| lookup author 不匹配 | `ErrDraftNotFound`；只执行 author-scoped routing lookup，0 payload read/0 draft write。 |
| existing-record draft 在 routing query 前已有 `fenced|committed` reservation | correlated filter 返回 0 row / `ErrDraftNotFound`；0 routing metadata row、0 payload read、0 draft write。 |
| reservation 在 routing row 返回后并发建立 | transaction 内 read/mutation fence recheck 返回 `ErrRecordDeletionReserved`；0 payload read、0 draft write。 |
| PATCH / publish ETag 已推进 | `ErrDraftConflict`；PATCH typed error携带 current server draft 与 local payload；0 draft/checkpoint write。 |
| existing draft base/current lifecycle 已推进 | create/prepare/publish 返回 `ErrDraftRevisionConflict`；draft 保留。create 时尚无草稿，typed error 不带 draft，HTTP recovery 省略 `draft` 而不是 500。 |
| PATCH 改基准目标不是当前头或记录已归档 | `DraftRevisionConflictError` 携带当前头、锁版本、授权代次与服务端草稿；0 draft/checkpoint write。 |
| new-record draft PATCH 携带 `base_revision_id` | `ErrInvalidDraftCommand`；0 write。 |
| 非改基准 PATCH payload 未变化 | version/ETag/payload 不变，只刷新 90-day TTL 与 7-day warning；0 checkpoint。 |
| 改基准 PATCH payload 未变化 | `base_revision_id` 更新，version/ETag 推进；0 checkpoint。 |
| checkpoint ID、insert、retention prune 或 publish cleanup 任一步失败 | 整个 transaction rollback；不得留下半份 draft 或半份 formal revision。 |
| discard/revoke/publish/expiry 时草稿仍拥有附件 | 同一 transaction 释放附件并按状态退回配额，未登记的分片对象登记为 Blob；草稿与附件行一并删除。 |
| 释放时处理器租约未过期、工作区未 purge、S3 临时对象未删、publication intent 未完成或对象正被 GC 删除 | `ErrDraftAttachmentsBusy` -> HTTP `409 draft_attachments_busy` + `Retry-After: 5`；0 write，草稿与附件保持原状；publish 整笔回滚可用同一 idempotency key 重试；过期清理跳过该草稿。 |
| expiry cleanup limit 为 0 或大于 100 | `ErrInvalidDraftCommand`；不开始 transaction。 |
| existing-record draft 在 expiry claim 前已有 `fenced|committed` reservation | claim SQL 返回 0 row；expired draft/checkpoint 保留，且不占 batch limit。 |
| reservation 在 expiry row claim 后并发建立 | mutation-fence recheck 返回 `ErrRecordDeletionReserved`；整批 0 checkpoint/draft delete。 |
| 两个 cleanup worker 同时运行 | `FOR UPDATE SKIP LOCKED` 使 claimed ID 集合不相交；每个 batch 原子删除 checkpoints/drafts；允许部分或空批次，后续无竞争调用清空剩余 eligible 项。 |

### 5. Good / Base / Bad Cases

- Good：两个客户端持有相同 ETag；先取得 row lock 的请求推进到 v2 并写一个 bucket checkpoint，后取得锁的请求读到 v2 typed conflict 且不覆盖。
- Good：publish 创建 revision/activity/outbox 后在同一 transaction 删除 checkpoint/draft并完成 idempotency；同 key retry 不再要求 draft 存在。
- Good：expiry worker 的首条 SQL 跳过已经 reserved 的 existing-record draft；claim 后出现 reservation 时，二次 mutation fence 在 delete 前中止并回滚整批。
- Base：autosave 内容与 server canonical payload 相同，仅刷新 inactivity TTL，避免 version 与 recovery history 噪音。
- Good：用户解决修订冲突后，同一草稿以 `If-Match` + `base_revision_id` 改到确认头再发布；草稿附件仍归它所有。
- Bad：客户端先 DELETE 旧草稿再在新头 create；跨标签页会删掉别处仍在用的草稿，草稿拥有的附件也会随旧草稿被释放。
- Bad：删除草稿时直接 `delete from record_drafts`；只要上传过附件就因 `record_attachments.draft_id` 外键失败成 500，一份被拒绝或过期的上传会让草稿永远无法丢弃或发布。
- Bad：formal revision 先 commit，再调用独立 `DeleteDraft`；cleanup failure 会留下“已发布但仍可编辑”的 server draft，retry 也无法证明单一结果。
- Bad：用 `limit` 但没有 `SKIP LOCKED` 或跨 transaction claim/delete；并发 worker 会阻塞、重复 claim 或留下部分 cleanup。
- Bad：expiry cleanup 只按 `expires_at` claim 后直接 delete；它会绕过 permanent-delete reservation，或者在 claim 与 delete 之间吞掉刚被 fenced 的 draft。

### 6. Tests Required

```bash
go test -race ./internal/center/records ./internal/center/store \
  -run 'Draft|Checkpoint' -count=10

scripts/test-record-platform-integration.sh postgres -- \
  go test -v ./internal/center/store \
  -run '^TestPostgresIntegrationRecordDraft' -count=1
```

- Unit/race 必须覆盖 immutable payload/ETag、作者隔离、two-client conflict、no-change TTL、checkpoint SQL、discard/revoke、expired batch grammar、publish create/update/no-change/conflict/rollback/replay，以及改基准的确认头/头再变/归档/ETag 冲突/new-record 拒绝。
- 真实 PostgreSQL 必须覆盖并发 PATCH 单赢家、五分钟 bucket/newest 20/seven-day retention、并发 cleanup claim 不相交、`fenced|committed` 过期 existing-record draft/checkpoint 均保留、publish/discard/revoke cleanup、草稿附件释放（六种上传状态的 discard、未引用附件随 publish 释放、处理器租约有效时 busy 且 0 write、过期清理跳过 busy 草稿并以 savepoint 撤销其改动、配额与 Blob 登记精确）、改基准只落到当前头（非头 typed conflict、旧 ETag 冲突、同 payload 推进 version 且 0 checkpoint、记录行被他人持锁时不先锁草稿行、改基准后可发布），以及普通 draft 操作的 activity/outbox 零行；runner 不接受 `SKIP`。

### 7. Wrong vs Correct

```sql
-- 错误：两个 bind 参数都是 unknown，PostgreSQL parse 返回 42725。
warning_at = transaction_timestamp()
  + (($9 - $10) * interval '1 microsecond')

-- 正确：明确声明 duration microseconds 的 bigint 运算域。
warning_at = transaction_timestamp()
  + (($9::bigint - $10::bigint) * interval '1 microsecond')
```

```go
// 错误：formal commit 与 draft cleanup 分属两个 transaction。
result, err := revisions.CommitRevision(ctx, command)
if err == nil {
	err = drafts.DeleteDraft(ctx, deleteCommand)
}

// 正确：revision store 在 caller-owned admitted pgx.Tx 内完成 formal writes、
// draft checkpoint/draft cleanup 和 idempotency complete，再统一 commit/rollback。
result, err := revisions.CommitRevision(ctx, commandWithDraftIDAndExactETag)
```

```sql
-- 错误：过期即 claim，随后没有对象 mutation-fence recheck。
select draft_id from public.record_drafts
where expires_at <= transaction_timestamp()
for update skip locked limit $1;

-- 正确：claim SQL 先排除 fenced|committed reservation；scan 完 record_id 后，
-- application 在任何 delete 前对去重的非空 record ID 调用 assertRecordMutationFence。
```

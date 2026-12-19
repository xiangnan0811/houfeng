# G2 剩余执行路线

本页安排持久删除与恢复的剩余工作；行为以[删除合同](../spec/contracts/records/deletion-recovery.md)、[集成与恢复合同](../spec/contracts/records/integration-recovery.md)、[授权合同](../spec/contracts/records/authorization.md)及其引用的现行规范为准。原编号用于追溯，不表示各项均须从头实现。

**普通 local C90 的 J 联合验收 `READY`。完整 J 和 G2 仍为 `NOT_READY`。**

受限历史 V1 九 adapter continuation/portability 与 N ABI V5 有界诊断及失败 readback 已阶段接受并交付，详见 [PR #635](https://github.com/xiangnan0811/houfeng/pull/635) 和[固定修订](https://github.com/xiangnan0811/houfeng/tree/ad460e207bf6d2f7b58e6e08a7c2389b8454ee70)。这些切片不代替整体接受。

源码入口为 `scripts/g2/source/`、`scripts/g2/phase0/` 和 `scripts/g2/http_smoke/`；`phase0` 是固定输入。历史运行资产及私有归档是证据，不是 clean checkout 的运行依赖。新 VM 或 source 运行需要新增明确授权；两次已有 exact 授权均已消耗。

## 阶段合并与后继迁移

C81 已合并并成为不可回写的前驱；已发行迁移保留原字节。后续 schema 或 ACL 变化须追加迁移，检查实际最大编号并使用其后的未占用序号。普通 Compose 的 J-01 修复候选在 C89 后追加 C90，source 专用 `0086` 维持独立合同。

后继 compiler 必须依据精确前驱的 migration/privilege bodies 和 PostgreSQL catalog 事实，注册 predecessor profile、精确后继 fragment/权限差量与 hardening、完整支持的链及 suffix 和独立 oracle。scoped writer 保持单个 `SERIALIZABLE` 事务整体提交或回滚，runtime 只读准入。后继验收覆盖 fresh/successor、声明的升级链、自定义角色、历史字节、repeat、升级前拒绝/后准入、漂移拒绝及失败回滚；细则见 [APP 当前迁移合同](../spec/contracts/platform/app-acl-current.md)。这些迁移不证明 G2、source 或 K 整体闭合，也不开放永久删除 HTTP。

## Native 归因与完整矩阵

先使用已保存失败取证归因 UID SETTLE：selection146/build150 为 **0 PASS / 1 FAIL / 50 NOT_RUN**，已观察到 `RELEASE_RETURN`，等待 `OBJECT_REMOVAL`。取证 `COMPLETE` 只说明失败证据完整，不是场景 PASS；delivery/timeliness 为 `UNKNOWN`，holder 为 `UNRESOLVED`。有界诊断组件及 readback 的阶段接受不能证明 stall 已解决。

这 51 场景是相关历史来源流程的专项要求，不是普通 local Compose 独立验收的前置；涉及普通路径共用机制的保证仍须在普通验收中独立证明。专项若要宣称通过，须取得新运行授权并解决归因，实际接受 registration/WATCH 顺序、held launcher→target、两个 owner probe 的单次只读 bind 与 retired grants、后续 realm registration，以及 pinned-runc OCI 和 broker-kill。按实际合同完成全 51 场景，须 **51 PASS / 0 FAIL / 0 NOT_RUN**；只复用输入与候选未变且覆盖相同的有效证据。

## M1：签发、客户端与 Comparison

对应 **G2-01/05/06、D1/D2**。已有授权、C81、客户端和 comparison 局部实现；普通路径须通过真实签发者与受限角色闭合三票，source 专项另须验证真实 source-bound issuer；均不能以 subset、prepare-gate 旁路或声明代替九 adapter 注册和 receipt。真实权限及二次确认须绑定 project、record、lifecycle/version、auth epoch 和 fence；错误 issuer/worker、过期 operation 拒绝，root-independent gate 持久，租约到期只允许接管。验证 restore/edit 两锁序、fresh 与 predecessor/successor admission、漂移拒绝、失败回滚、exact replay、重启读回和冻结资产保护。

客户端以真实 event/target/receipt 和效果原子提交，root 消失后仍可送达。两 context/两 tab 验证在线关闭、丢 ack 重放、IDB abort 不 ack、迟到 save/unmount/切换拒绝、logout 清当前用户而 401 不删、其他用户/记录保留，以及启动 TTL 和重连 reconcile；离线副本为 unknown/null，不承诺擦除远端设备。无权 record 不可枚举。

Comparison 验证含 metadata-only 输入的真实 A/B、历史 canonical 校验与补索引，损坏或未认证时阻塞；A purge 后 B 的 payload、refs、lineage 和正文 hash 保持，其他 owner 的 distinct 结果精确计数且不泄露身份。浏览器成功或丢响应均不得重复创建 B，A 失效后的旧 save 不得发布或自动改写 B。

客户端清理及 Comparison 交互见 [Records Web 合同](../spec/contracts/records/web-surfaces.md)与[证据快照合同](../spec/contracts/evidence-snapshot.md)；比较库存与保留副本预览见[删除合同对应条款](../spec/contracts/records/deletion-recovery.md#comparison-只读库存与保留副本预览)。

## 全 writer 与九 adapter 的物理闭合

对应 **G2-02/03/04、D3–D6、P1–P5**；依赖各路径的 M1 与实际准入，source 专项另依赖 source 准入。已有九 adapter continuation、local I/O 和 S3 exact-version GC 等切片，仍须核对完整候选的真实接线和接受，不把历史切片当作整票完成，也不从头重迁既有 adapter。

物理 I/O、能力关闭和 GC 按[交付原语](../spec/contracts/platform/delivery-primitives.md)；外发与 artifact 的具体责任按[协作通知](../spec/contracts/records/collaboration-notifications.md)和[可移植性](../spec/contracts/records/portability.md)。

- 覆盖 revision、draft、upload/promotion、processor、copy、evidence、search/activity、collaboration/outbox、import/export/PDF 的真实 writer。gate 前提交纳入清理，gate 后不发布或复活；仅允许原 obligation 登记迟到事实。验证统一 rank、反序 batch、expiry、source/target 与 import/GC 两顺序、重读变化后的 rollback/reselect，并保留其他记录和 origin tombstone。
- 每个 destructive 事务核 current owner/generation/expiry/fence，effects、absence、receipt 原子提交或回滚；错误角色、失权旧 owner 零越权效果，接管重放稳定且 quota 只结算一次。真实 claim/guard 保护共享对象、其他 record、checkpoint 与 tombstone；root-dependent 责任完成或真实移交后 core 最后删除，缺 adapter 或未结义务 fail closed。验证 edit/upload/publication 与 purge、trash restore 与 purge 的两种锁序及中断接管。
- 每次 I/O 有 durable obligation；local 使用 namespace/incarnation、持久 nonce、跨进程 key guard、keywide 核对和封口。root 已无后仍能重启接管、精确 cleanup 和一次 quota；阻塞 Put 保持 pending，迟到 version 只绑定原义务。取消、超时、lease/URL 到期或单次 absence 不证明远端关闭。
- D3/D4：按实际 provider 合同验证慢 body PUT 跨 gate/expiry、断连及晚完成；provider 接受后 kill/丢响应和 root-absent 恢复须找回物化身份。旧能力无法证明时拒绝受影响记录准入并保留补证或迁移前置；未知 provider closure 保持 pending，MinIO 样本不能代证。
- D5：验证 prepared/unbound shared 与 bound noncurrent 交错时 refs/pins/bytes 保留；旧版本删除须精确授权，普通 publication 只处理 current。跨进程封口和 root-absent 接管另证，不借 GC 扩权。
- D6：闭合 processing/unknown/delivered 去重、root-independent finalize 与旧 export/import/PDF artifact 身份转换；验证 send 前 purge 后迟到 finalize、PUT 成功丢响应后重启。已发送或下载副本不可撤回，未知不重发或假报完成。

## 生命周期、自动策略与容量

对应 **D7/Q1**；归档记录先恢复 active 才能移入 trash；trash 可恢复 active；active 或 trashed 的手动 purge 须二次确认，archived 不可直接 purge。验证首次请求、同 key 同 body 重放、异 body 拒绝、新 key 同状态冲突、丢响应及 restore 后旧 purge；旧请求重放不撤销后续状态、不刷新 `trashed_at`，保留既有 archive 语义。

回收站策略的规则、宽限、容量统计和可信 issuer 边界见[删除合同](../spec/contracts/records/deletion-recovery.md#回收站自动策略)；HTTP 和界面分别见[传输合同](../spec/contracts/records/transport-errors.md)及 [Web 合同](../spec/contracts/records/web-surfaces.md)。自动清理依赖实际准入和内部 readiness；普通 local C90 允许通过完整能力检查后的手动确认和明确开启的自动策略。其他部署不开放。局部实现或测试不构成 G2、部署或生产接受。联合接受仍须覆盖并发、零释放、共享、权限变化，以及独立 oracle 对逻辑占用和实际物理释放的分别复算。

## K：正向物理恢复

受保护本地 Compose 备份、迁移和复服已随 [v1.40.0](https://github.com/xiangnan0811/houfeng/releases/tag/v1.40.0) 交付：仅覆盖经证明 fresh 的 C83→C84 source 代次、从未使用历史 V1 删除 ledger 且 birth never-installed 的情况。隔离环境已验收两种代理、目标重启、请求重放、附件和 GC；这不是生产受保护恢复验收。无法证明历史、历史有歧义或存在 V1 删除 ledger 使用时拒绝；已安装或曾停用的 sticky birth lineage 也拒绝。

产品只面向当前普通 C89 生产部署及从当前版本安装的新用户，不存在需要迁移的真实旧实例，因此永久排除带历史 V1 删除 ledger 的受保护 source 备份和恢复，以及已安装或曾停用的 sticky birth lineage 正向连续性恢复，不增加相应兼容路径。此决定不改变历史 V1 continuation、replay、cursor 和 source `0086` 合同，也不改变普通恢复的拒绝规则或 birth 运行时连续性安全要求。

受保护原 C84 应用在迁移中断后跨开机复服永久不支持。仍须支持同次开机的中断恢复，完成最终交接后保持原来源停写，并验证恢复目标重启后的准入。

- 普通本地 C89 可在原 Center 停机后延迟换机恢复。保留经校验的协调归档、解密身份和匹配镜像，在空目标恢复，无需联系原 Center 或独立 W2。切换前隔离旧端并核对 Agent 凭据与队列。
- 受保护来源延迟换机须使用持久读回并由独立 W2 登记最终切点的 `final_transfer` 归档，恢复时仍须连接该 W2。仅作备份的 `backup` 不授权交接。已有最终停机意图或 W2 写入结果不明时保持原来源停写。

该已发行范围仍须遵守 stopped-writer 与同点归档、APP/W2 同世代、旧凭据与 namespace 拒绝、W2 prepare/terminal 对账、真实 filesystem identity 和无根义务接续，以及封存、显式开放和故障重放。S3 不在该发行范围；已安装或曾停用的 sticky birth 正向连续性恢复永久不支持，不再是 K 的必需专项，状态未知仍须拒绝。

当前约定范围内的本地 K 已通过隔离验收。生产受保护恢复尚未验收，完整 J 和 G2 仍未闭合。受保护 source 的永久删除 HTTP 保持关闭，符合条件的普通 local C90 依现行合同有限开放。见[集成恢复](../spec/contracts/records/integration-recovery.md)和 [Compose authority](../spec/contracts/platform/compose-authority.md)。

## J：联合接受、隔离 smoke 与 OLD

**普通 local C90 已通过独立联合验收。** 新装、托管恢复、受支持的冷升级、打包 worker 中断接管、C89 未完成删除的续接和打包浏览器验收已核对为同一候选镜像与测试程序。四程序实测和打包 Web 产物一致。有效 C89 归档直接指定 C90 镜像时，恢复计划和执行均在创建数据库前拒绝。此结论限本地候选，不代表发行、部署或生产验收。

**J-01（P1）已在普通 local C90 候选修复并通过本地隔离验收。** 在 C89，仅预览过 PDF 导出的记录就可能在永久删除获准后停在 `online_purging`，阻止新备份发布。已在打包部署验证：受管冷升级后，旧租约自然到期，worker 接续原操作并完成九项收据；新删除、备份、空目标恢复和终态重放均通过。该结论不表示生产已触发或已升级。

PDF 工作目录和导出文件的责任分别按[可移植性合同](../spec/contracts/records/portability.md)处理。真实 PostgreSQL 回归覆盖手动与策略签发、未决文件身份拒绝、文件落盘后写入失败或返回丢失、共享文件保留及最后一个持有者清理。历史来源专项、完整 J 和 G2 仍未闭合。

普通 local Compose 可独立完成范围内的最终验收，覆盖 C90 新装及受支持升级；冻结完整源码、产品、工具链、配置与输入，在同一候选上按[普通路径验收合同](../spec/contracts/records/integration-recovery.md#3-contracts)验证真实打包与身份、M1、全 writer、恢复及 D1–D7 中适用的共同保证，冻结后不并发写产品。普通恢复拒绝已安装、曾停用或无法证明 birth 状态的来源；已安装或曾停用 birth 的正向连续性恢复永久不支持。普通 C83 归档前向恢复到精确 C84 目标的既有合同保持不变，不扩展为直接恢复到 C88。真实 S3 和受保护 source 各自验收，普通结果不开放其他路径。删除完成后的同镜像归档恢复只证明恢复点内的终态，不能代替全部普通路径验收。

历史 source 专项继续验证 same APP/RID 多 generation、C81 fresh/dual carriers/systemd、三 normal/recovery、source handoff/V1 reconcile、birth/namespace/跨 RID，以及适用的 root-absent/late I/O/quota-once 和 D1–D7；未知真实 provider 义务须独立关闭。C80 A/B 双部署演练仍是相关历史来源流程的专项，包含 Begin-only/ready disposition、C80 A retirement、W1 common head、C80 B Preview/Execute、join/refence、C81 convergence 和 C81 A refusal/B mutation。普通路径使用相同机制时，须独立证明相应安全保证，不能以不适用的专项场景代替。缺失、跳过、失败或未知均不能记为通过。专项未通过不阻止普通路径独立验收。

普通路径验收、专项验收与整体 J/G2 分别报告。普通 local C90 的独立开放限符合条件的手动永久删除及默认关闭的自动清理，不改变其他来源的准入，不授权发行或部署；整体 J/G2 仍须按其适用范围及独立专项分别闭合。

普通路径的同一候选隔离 smoke 须构建并运行 center、processor、record-platform-admin 和 deletion-smoke 四个 binary，使用真实 UID 与受限角色；实际观察 HTTP 上传→processor→下载/import/export、中断重启、stream 拒绝与排空、九 adapter core-last、共享内容保留、独占及临时数据清理与 fsync、quota once、终态重放，以及两个永久删除 endpoint 的真实 503。该 smoke 不开放生产 HTTP。驱动进程内调用 `RunOnce` 不能代替同一候选的[普通 Compose 删除 worker 验收](../spec/contracts/platform/production-compose.md)。

普通路径先核对验收工具的初始化、角色和成员身份与 C88 一致，再验证实际打包的 worker 在任务进行中被中断、重启及接管。随后在同一候选上串联客户端、Comparison、写入并发和恢复证据。能力登记、实际业务效果和对外开放分别判定。

OLD 的 51 项文件差异已逐项对照当前调用方、测试和合同，39 项有直接覆盖，12 项已补证。该核对与历史来源的 51 个原生场景分别计数，不能代替原生验收。[固定修订中的 OLD 文件范围](https://github.com/xiangnan0811/houfeng/blob/ad460e207bf6d2f7b58e6e08a7c2389b8454ee70/docs/design/g2-plan.md#old-工作区未解差异)保留逐文件可发现性；原内容及索引另有私有归档，不是 clean checkout 运行依赖。

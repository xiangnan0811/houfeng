# Record 集成、备份与恢复合同

> 项目权威入口为根 `AGENTS.md`；领域行为见 [合同索引](../README.md)。

---

## 1. Scope / Trigger

修改下列任一位置时必须加载本文件：

- 能力登记、永久删除开关、content-safe 状态矩阵
- 官方备份 / 恢复编排、typed manifest、local / S3 ArtifactStore
- `houfeng-backup` / `houfeng-restore` CLI
- `scripts/run-records-integration.sh`、`run-records-recovery.sh`、`test-record-platform-integration.sh`、`test-records-s3-lifecycle.sh`、`scripts/lib/records-runner-lifecycle.sh`、`run-records-security.sh`、`run-records-capacity.sh`、`run-records-browser.sh`
- 生产 bootstrap 把 deletion / recovery / authority 装进 readiness registry

边界：`record_markdown_client` / `record_comparison` 删除适配器仍需满足各自完整 readiness 合同。普通 local Compose 的同构建恢复和下文列明的前向恢复由 `houfeng-restore` 编排。本文件不授权 staging 或发行操作。后续迁移与 authority 演进见 [当前 APP ACL](../platform/app-acl-current.md) 与 [Compose authority](../platform/compose-authority.md)，不能将历史实施范围解释为它们尚未实现。

---

## 2. Signatures

```go
func recordreadiness.NewRegistry(recordreadiness.RegistryInput) (*recordreadiness.Registry, error)
func (recordreadiness.StatusMatrix) Encode() ([]byte, error)
func recordreadiness.RequiredCapabilityKinds() []recordreadiness.CapabilityKind
func recordreadiness.RequiredSecurityCorpusTests() []string
func recordreadiness.ScanContentSafe([]byte) error
func recordreadiness.ScanProductionBundleSafe([]byte) error

func recordbackup.NewService(recordbackup.Options) (*recordbackup.Service, error)
func (*recordbackup.Service) Plan(context.Context, recordbackup.Request) (recordbackup.Plan, error)
func (*recordbackup.Service) Create(context.Context, recordbackup.Request) (recordbackup.Manifest, recordbackup.CleanupReceipt, error)
func (*recordbackup.Service) Verify(context.Context, recordbackup.Manifest) error
func recordbackup.NewManifest(recordbackup.ManifestInput) (recordbackup.Manifest, error)
func (recordbackup.Manifest) Encode() ([]byte, error)
func recordbackup.DecodeManifest([]byte) (recordbackup.Manifest, error)
func recordbackup.NewLocalStore(absRoot string) (*recordbackup.LocalStore, error)
func recordbackup.NewS3Store(*minio.Client, bucket string) (*recordbackup.S3Store, error)
func recordbackup.NewProfileReport(recordbackup.ProfileReportInput) (recordbackup.ProfileReport, error)

func recordrestore.NewService(recordrestore.Options) (*recordrestore.Service, error)
func (*recordrestore.Service) Plan(context.Context, recordrestore.Request) (recordrestore.Plan, error)
func (*recordrestore.Service) Apply(context.Context, recordrestore.Request) (recordrestore.Result, recordrestore.CleanupReceipt, error)
func (*recordrestore.Service) Verify(context.Context, recordrestore.Request) error
func recordrestore.EncodeExternalCopies([]recorddeletion.SurvivingCopySummary) ([]byte, error)
```

CLI：

- `houfeng-backup plan|create --project-directory <absolute-path> [--project-name <name>]`，`create` 另需 `--archive` 和 `--recipient`。`verify --archive <file> --identity-file <file>` 逐件解密并校验。
- `houfeng-restore plan|apply|verify --project-directory <absolute-path> --archive <file> --identity-file <file>`。正式 CLI 的 `--profile` 当前仅支持 `local`。

集成脚本：

- `scripts/run-records-integration.sh --profile local|s3`
- `scripts/run-records-recovery.sh --profile local|s3 --all`
- `scripts/test-record-platform-integration.sh postgres|postgres-v2-locks|pg16-catalog -- <command> [args...]`
- `scripts/test-records-s3-lifecycle.sh`
- lifecycle helper：`records_runner_prepare_run_id`、`records_runner_verify_volume_ownership`、`records_runner_finish_evidence`、`records_runner_cleanup`

生产：`cmd/houfeng-center/bootstrap.go` 的 `newProductionRecordReadinessRegistry(...)`；HTTP 默认使用 `handlers.RecordDeletions(nil)`，符合条件的普通 local C90 按现行准入接线签发者。

---

## 3. Contracts

- 恰好 20 个 `CapabilityKind`：9 deletion + 7 recovery + membership/witness + backup/restore。`RequiredCapabilityKinds()` 是闭合清单。
- 构造允许不完整（空或只有 deletion）。authority 必须成对；backup 与 restore 必须成对。nil / typed-nil / 未知 / 重复 / 版本不兼容 → `ErrInvalidCapabilityRegistry`。
- `Evaluate`：缺行、不健康、authority 关闭 → `permanent_delete=disabled`。Encode 只允许 `kind` / `family` / `healthy` / `reason` / `version` / `permanent_delete`。禁止 `note`、Health 原文、凭据、URL、内容。
- **普通 local Compose 独立验收范围**：当前普通 C90、新装及其受支持升级可独立接受，不以历史来源的原生 51 场景或 C80 A/B 双部署演练为前置。专项失败记录保留，未通过的专项不能记为通过；普通验收不能代证或开放 source、受保护恢复或真实 S3。普通路径使用专项相同机制时，须独立证明适用的共同保证。普通恢复对已安装、曾停用或无法证明 birth 状态的来源继续拒绝；已安装或曾停用的 sticky birth 正向连续性恢复永久不支持。
- C90 延续 C89 的普通 Compose 准入、受限 worker 与恢复合同，并叠加 C90 迁移及 PDF 清理要求；具名历史前驱和测试证据保持原版本，不能将 C89 候选的验收直接记为 C90 通过。
- **普通路径验收条件**：冻结同一候选的源码、镜像、四个二进制、工具链、配置及输入，核对实际 Compose 打包、镜像与部署身份、真实受限 UID/角色及其准入，并覆盖新装、当前部署和支持的升级。使用现有安装、升级、备份及恢复操作流程，不增加人工步骤、凭据、权限或配置。有效已有证据仅在候选、输入和覆盖相同的范围内复用；缺失、跳过、失败或未知均不能记为通过。
- 在该候选上以真实签发者与权限核对 project、record、lifecycle/version、auth epoch 和 fence。手动删除须二次确认，自动策略须单独验证数据库绑定的策略证据，拒绝无权、错误身份及过期请求。验证写入/发布与 purge、restore/edit 与 purge 的两种锁序、围栏和租约失效后的接管，确认迟到效果不复活记录。受限 worker 实际完成九 adapter 收据、core 最后，效果与收据原子提交或回滚，重放稳定；核对已删除状态、独占与共享数据、其他记录及配额只结算一次。
- J-01 补验须分别覆盖 PDF 仅预览、已发布、已撤销以及尚未结清的文件或写入责任，验证手动与策略签发在无法证明精确文件身份时于永久围栏前拒绝，prepare 亦按同一规则拒绝；恢复后属于先前 incarnation 的 artifact 不因普通 GC 的 restore provenance 获得 V2 purge 授权。对已签发操作验证安全续接、租约接管、九项收据、终态重放和后续备份；工作目录事实与文件清理证据分别核对。覆盖直接从精确 C84、C85、C87、C88、C89 冷升级以及同镜像恢复后的规则保留、自动清理关闭。C89 归档不得跨镜像作为 C90 恢复，既有精确 C83→C84 例外不变。这些是验收要求，不表示本候选已通过。
- 单独的 `HOUFENG_WORKER_COMPOSE_E2E=pdf-continuity` 场景以调用方提供的本机不可变 C89 镜像验证 pending PDF 向 C90 的受管升级及同镜像恢复，调用与依赖见[普通 Compose 验证指南](../../../development/ordinary-compose-validation.md#ordinary-c90-installation-managed-upgrades-and-recovery)。须保留实际回执；场景存在不表示已经通过。
- 通过真实进程中断及重启验证进行中义务、丢响应和终态重放、root-absent 接续及恢复；按既有普通备份恢复流程在真实身份和空目标上核对已完成删除及九项收据、附件、共享内容和配额，验证旧物理身份及应失效的旧世代凭据不能取得恢复后的权限，保持原有故障重放与应保留的会话凭据。存在 `online_purging` 操作时按现有合同拒绝发布归档；删除前的旧备份可能含原数据，不能推断其自动包含后续删除。
- 客户端须以真实事件、目标和持久确认验证在线清理、丢 ack 重放、IDB abort 不确认、迟到保存与切换拒绝、重连 reconcile 和其他用户/记录保留；Comparison 须核对真实 A/B、认证与损坏拒绝、A 清除后 B 内容及谱系保留、丢响应不重复创建。离线浏览器副本为 unknown/null，已外发或下载副本不能撤回；不声称擦除离线设备或远端副本。
- 普通部署的非打包入口使用 `bash scripts/g2/http_smoke/run.sh --browser` 在隔离 APP 上运行当前 Web 构建和真实 Chromium。须核对 WebSocket 事件、原浏览器登记、IndexedDB 提交与数据库确认的对应关系。Comparison 保存成功响应丢失时，原请求重试只能形成一个结果；清除来源后按其他所有者的独立快照计数，保留结果的正文、证据及复制谱系。`TestPostgresIntegrationC88ComparisonDamage` 在独立临时数据库验证认证失败及证据损坏时的拒绝。普通 HTTP smoke 和模拟路由的浏览器测试各自保留，均不能代替上述实跑。
- 同一候选隔离 smoke 须实际构建并运行 center、processor、record-platform-admin 和 deletion-smoke 四个二进制，以真实 UID 和受限角色观察上传、处理、下载/import/export、进程中断重启、stream 拒绝和排空、九 adapter core-last、共享保留、独占与临时数据清理及 fsync、quota once 和终态重放；两个永久删除 HTTP endpoint 均须实际返回 `503 deletion_safety_unavailable`。
- 同一候选还须按[生产 Compose 合同](../platform/production-compose.md)验证镜像内独立运行的删除 worker。`TestWorkerComposeE2E` 分别验证常规执行（`worker`）、同进程结算回滚与接管（`archive-cut`）和在途进程强制中断后接管（`worker-kill`）。进程内 `RunOnce`、同进程租约接管或终态后重启均不能单独证明在途进程中断恢复。
- 普通 local C90 的 Center 每 30 秒观察 20 项能力，主管读取回收站设置也会异步触发观察。展示用的健康结果超过一分钟即失效，策略响应中的 `observed_at` 使用数据库计算期限时的时间。Center 内部日志只记录矩阵编码的变化或观察不可用，恢复后重新报告。设置响应不等待探针，也不公开矩阵内部信息。内部 `permanent_delete=enabled` 仅代表本次观察的能力齐备。读取、保存、启动和健康检查都不能激活清理或授权签发。隔离构造测试只证明装配，真实 Compose 另核对运行中 Center 的实际观察、成员准入、私有健康通道、进程停启、收据、归档与恢复及 HTTP 准入和拒绝。
- 普通验收不改变 20 项清单及 `Evaluate` 的关闭规则。仅合格的普通 local C90 按现行合同开放，验收本身不改变用户选择，也不授权发行或部署。普通验收结果仅适用于该部署范围，不能推导完整 J 或 G2 通过。
- 生产 registry 包装已有 deletion（core / attachments / search / activity / collaboration / portability；evidence 仅在对应 composition 存在时登记）。当前普通 C90 Compose 的 local 和 S3 均可接线。Center 须取得普通启动绑定（source generation 为 0、birth 未安装），启用 worker 接线并构造 evidence 组件，才能登记 Markdown 客户端与 Comparison 删除。两者均检查 worker 实时健康，Comparison 还须通过严格索引检查。缺接线为 `missing`，探针失败为 `unhealthy`，空闲健康不证明实际删除。旧版本及其匹配镜像的验收记录仅适用于原合同。
- 普通部署按当前构建与当前部署共同核验恢复能力。可信镜像内的程序清单覆盖 Center、processor、删除 worker、管理程序、备份和恢复工具。核对实物、已准入启动绑定、数据库、附件物理世代和本次开机，托管部署还须匹配当前操作与启动凭证。新装无需先运行备份、恢复或启用托管启动。升级、重新开机或空目标恢复须按新身份重新核验，不能继承前一实例的成功判断。
- 备份和恢复编排成对判断。核心、证据、协作和导入导出由匹配构建的私有恢复参与者校验。附件还须核对实际本地存储，活动投影和搜索还须核对当前依赖。Center 不获得宿主管理权限、Docker 访问权、迁移凭据或恢复私钥。能力证明只覆盖当前部署可用的程序和依赖，不证明任意宿主副本、备份库存、离线密钥或特定归档可恢复。实际归档和恢复仍执行完整校验，历史账本重放仍须由原管理协调器持维护围栏独立核验。
- 附件恢复库存按字节序核对本地责任表名，数据库默认排序规则不同不得导致合法空库存或非空库存被拒绝。表集合、列、行及身份仍须完整且符合原合同，保留没有业务所有者的责任。数据库快照中的 `physical_evidence` 仍为 `not_observed`，实际文件及挂载身份由恢复流程另行核验。
- 两项 authority 成对接线。普通 local C90 复核当前启动、部署成员身份和有效期。见证按[来源授权合同](authorization.md)核对明确未登记且没有矛盾历史的普通路径，不宣称已连接独立 W2。登记过的来源、身份冲突、无法读取或无法证明时不得按普通路径放行。成员心跳不能证明处理进程实际存活。未提供外部能力证明的基础装配仍缺四项恢复和两项编排，门禁和读取器的存在不构成实际授权。
- Center 的 20 项矩阵、内部 V2 签发和对外开放分别核对。只有普通 local C90 的合格打包部署开放受保护 V2 接口。非打包的四程序验收及不支持的部署保持预览和执行 `503 deletion_safety_unavailable`、状态 `503 deletion_status_unavailable`。自动策略须有主管的持久明确授权。普通归档恢复到新目标时，在发布前关闭自动清理并使原开启版本失效，规则继续保留。内部策略的九项删除适配器检查不代替完整矩阵。G2/J 仍为 `NOT_READY`。
- `TestPostgresIntegrationC88ProductionCapabilities` 用普通 C88 受限角色检查未接线、worker 离线、正常、Comparison 已清除索引但清理尚未完成、终态重放五种状态下的全部 20 项。检查显式人工确认与策略授权不可互换，核对进行中、完成后及恢复后的内部操作状态。两次 APP 转储恢复分别核对有数据的来源及删除完成的切点，验证搜索重建、活动重新投影、幸存协作审计与导入来源事实、已删除记录缺失及收据不变。数据库转储回归不能代证主机归档编排，也不赋予 Center 维护权限。
- Manifest format `houfeng-record-backup/v1`。Create 先 stage database 再 objects，最后发布 manifest。未知 `min_reader_version` → `ErrUnknownManifestVersion`；篡改 completion / database digest → `ErrTamperedManifest`。失败 cutpoint 出 cleanup receipt，失败 Create 不发布 manifest。
- Artifact kind 闭合：`postgres_dump` / `record_attachments` / `record_evidence` / `record_portability` / `manifest`。
- Restore 顺序：空目标 → 校验 manifest/build/migration/ACL → stage → DB → objects → replay deletions → search rebuild → activity rebuild → APP ACL → verify → readiness。非空目标 → `ErrTargetNotEmpty`。不兼容 digest → `ErrIncompatibleRestore`。缺 artifact → `ErrMissingArtifact`。`PurgedKinds` 非空且目标在 replay 后仍有该 kind（或没有 `ArtifactPresence`）→ `ErrResurrectionBlocked`。重试必须换全新空目标。
- 普通 local Compose 走独立封装与主机编排。源端预拷贝附件并短暂停止业务效果，在运行时与管理围栏内排空并导出 PostgreSQL 快照，将同点附件差量、实际部署资产、签名 authority、命名空间日志、凭据和所需 Agent 状态封存。认证读取仍可使用租约和会话续期；采集期间 Agent 应保留可重试批次。
- 普通 Compose 的 `create` 允许 `CLEAN` 和与运行来源一致的 `COMMITTED_READY_FOR_RESTART`。已提交操作须绑定同一工作目录、Compose 项目、Houfeng 镜像和保留的数据库容器。托管部署还须持有当前开机的准入及对应操作的就绪凭证，且该操作尚未交接给后继操作。`ACTIVE` 和未完成的托管启动或升级继续拒绝备份。
- 新拓扑将 deletion worker 纳入原效果围栏，live recipe 精确选择旧双参与者或新三参与者；验证新 worker 的镜像、进程、网络、mount、fence 和 staged secret，并保留已有数据库排空。快照中只要存在尚处于 `online_purging` 的 V2 永久删除 operation，restore classifier 即拒绝，包括附件清理准备前和清理结算后、operation 完成前；create 不发布归档，待 operation 完成后重新备份。既有未完成写入、发布和删除计数诊断保持优先。C83→C84 前向恢复在验证普通来源与授权后、发布目标 launch 前同样执行该检查。已结算 V2 终态 receipt 和 quota 须随普通同构建恢复保留。
- 普通 C90 的隔离 worker 与恢复验收使用 `HOUFENG_WORKER_COMPOSE_E2E=1` 的 `scripts/test-ordinary-compose-recovery.sh`，在同一次运行中以同一候选镜像和测试二进制先执行上述三个 worker 场景，再执行 clean 普通 network 同镜像恢复。worker 使用隔离 syslog 接收器，clean 恢复使用普通日志驱动。两组及三个 worker 子场景均须实际 RUN/PASS，分别保留证据。跳过、失败或本次资源清理失败均不能记为通过。原普通 clean/managed 与 managed 专用选择路径各自保留。
- 同一脚本的 `HOUFENG_WORKER_COMPOSE_E2E=lifecycle` 使用同一候选镜像和测试二进制，分别验证 host、network 下普通新装和托管部署的同构建恢复，以及 host 下普通 C84、C85、C87 和已托管 C88 到当前 C90 的冷升级。各场景单独保留证据，跳过、失败或清理失败均不能记为通过。冷升级须保留历史迁移、签名成员、数据库和附件物理身份；空目标恢复须保留逻辑归属并拒绝旧物理身份。原 Agent 会话的队列重放不得重复写入。托管启动仅覆盖同次开机，不能代证宿主重启或受保护 source 复服。
- `HOUFENG_WORKER_COMPOSE_E2E=joint` 在上述生命周期矩阵后，用同一镜像和测试程序在独立断网宿主执行三个打包 worker 场景。新装、升级和恢复后的检查按实际运行构建判断，历史前驱不要求提供新版本的能力证明。任一场景跳过、失败或清理不完整均不得计为联合验收通过。
- `worker-kill` 在独占附件已从磁盘移除、数据库结算尚未提交时强制终止实际 worker。须确认进程死亡、事务回滚、原清理义务仍未结算，且 Center 和处理器未重启。原容器中的新进程须在旧租约自然到期后接管同一任务，保留原义务和对象身份，完成九类收据并只结算一次配额。核对终态重放及归档恢复后的同一结算证据。恢复后用受限 worker 和当前启动身份提交中断前的原租约续期请求，须拒绝并保持终态不变。不得通过改写租约时间或重新签发替代接管。
- 此验收只覆盖恢复点已包含的 V2 终态及其收据、配额和附件事实。删除之前的备份可能仍含该记录；没有独立且权威的后续删除事实时，不能据此推断普通恢复会重放后来发生的删除或自动抑制旧内容。该局部验收不改变产品行为或现有 HTTP 准入：符合条件的普通 local C90 有限开放，其他不支持的部署保持关闭；它也不证明生产恢复或 K/J/G2 readiness。
- 归档沿用既有三组 secret，排除可派生的 worker staged secret 目录；fresh 或恢复 Compose 的既有初始化自动重新暂存，不增加密钥、权限或人工步骤。旧九服务签名配方与 receipt 原字节不变；同构建旧/新恢复和已有 C83→C84 前向恢复保持各自范围，不推导 C84→不同 C84 构建的前向恢复。
- 普通恢复点使用 age X25519 单一收件人加密。归档清单绑定确切 Houfeng 镜像、PostgreSQL 镜像、平台、deployment ID 和每个成员的尺寸、摘要及所需文件元数据。`create` 只发布完整密文，`verify` 从磁盘重新打开并验证完整流。恢复私钥由操作者独立保管。
- 默认要求每个未结束 Agent 会话的凭据和 v2 队列。`plan` 和 `create` 可显式允许缺少整个会话目录。已提供的凭据与队列必须成对并通过身份、重放水位和回执校验。加密清单记录缺少文件的未结束会话，相关命令输出已包含和缺失的会话 ID。恢复在发布前对照实际归档文件及恢复后的数据库核验覆盖范围。数据库保留所有登记和已提交数据，恢复交接目录只包含已验证的文件对。
- 空目标恢复先验证完整归档及源镜像内的 Compose 资产，在隔离网络内恢复 PostgreSQL、附件与 authority，并校验源构建的 manifest、实际 ACL、签名与未决工作。登记一个新物理 incarnation，并读回附着关系、marker 和旧世代来源后才发布。发布前不连接外部代理、通知或真实 Agent。持久恢复记录绑定归档清单，部分恢复使用新空目标。旧 `maintenance/`、旧容器身份和同机启动证明不从归档回写。
- 普通 C90 的灾难恢复由调用方在 `composerecovery.Options` 显式设置 `DisasterRecovery`，并可提供按会话 ID 指定的 `ExcludedSessions`。仅接受匹配当前恢复程序的普通同镜像归档和空目标；默认协调恢复行为不变。`plan`、`apply` 和 `verify` 使用同一组排除项；持久操作和 namespace receipt 绑定该选择、归档及恢复操作，未知或重复的排除项阻止发布。先核验原归档的 Agent 覆盖，再在私有数据库事务中取消未完成命令、清除待完成命令结果匹配、使未消费登记令牌及先前的升级设置 grant 失效，并取消升级批次和未签发 offer。已签发、安装中或不确定的升级尝试只用于现有 reconciliation，不重新签发执行许可。所选会话降为 `evidence_only` 并替换其凭据摘要，旧令牌及其旧版心跳路径不能再认证；其他会话的凭据、v2 producer、回执和水位保留，幸存队列可按既有最大水位规则续传。完成历史与审计保留；归档之后发生的撤销无法从旧归档推断，操作者须依据独立保存的撤销信息提供排除项。旧来源在激活目标前必须隔离，恢复不能撤回已交付或已执行的命令及外部效果。
- 默认按归档镜像同构建恢复。普通 V2 可显式在 `plan` 和 `apply` 传同一个本地不可变 `--target-image-id`，支持 v1.32.1 的精确 C83 合同直接恢复到支持本流程的 C84 构建。备份源、目标和 PostgreSQL 镜像必须与归档平台一致，CLI 取自目标镜像。`plan` 验证归档与镜像合同，`apply` 另在私有数据库内核验真实前驱，重绑后追加 C84 迁移与原签名投影的后继授权，核验并开放与目标二进制对应的 launch，保留原 authority、记录、附件和 Agent 证明。恢复保留原代理配置、公开地址及会话密钥，发布资产与目标镜像一致。
- 普通 local Compose 的历史 C85 合同及同构建归档保持原有验证与恢复；C84 归档默认使用归档中的匹配镜像恢复。普通 C83→C84 前向恢复仍限原有精确 C84 目标，不扩展至 C85。当前普通 Compose 的 C90 及其升级合同见 [APP 当前迁移合同](../platform/app-acl-current.md)。source 恢复的独立 C85 与普通 C85 不同，资格如下；installed-birth 和其他部署不由此扩展。
- 普通混版本结果的 `identity.build` 为归档源镜像，`target_image_id` 为独立选定的恢复镜像。`verify` 从持久记录取得目标镜像，并核对密封的停止态目标和原归档。精确重跑 `apply` 使用原目标选择，已发布目标只做读回。未知版本边、降级、source 或 birth、非空目标和身份漂移均拒绝普通恢复发布。
- 当前普通 local C90 恢复在目标发布前，以既有迁移角色在同一私有事务内执行证据恢复和业务一致性校验。核对归档切点的 V2 清除终态、九类收据和清理责任，检查协作审计、投递关联与交接，以及导入来源、映射、共享归档和导出文件的归属。矛盾时回滚本事务的证据修复与清理，拒绝发布目标。`legacy-incomplete` 仍保留证据内容，也须通过业务校验。允许合法的未完成业务、历史交付事实及共享引用，不用恢复时的到期状态重新裁决历史删除，不补发通知或追溯清除旧备份。
- 支持证据恢复的目标镜像在普通 Compose 私有数据库内、发布前执行[证据恢复校验与清理](../evidence-snapshot.md#36-deletionexport-与-recovery)。结果与原归档、恢复操作及停止态目标一起核验；早期恢复凭证继续按其原合同读取。已正向识别不含该命令的历史 admin 时，该步骤不执行、操作无 evidence outcome，历史 evidence 不由此步骤改写；`legacy-incomplete` 则表示恢复步骤已执行但来源证明不足。
- 普通同镜像 C84/C85 恢复可使用新的可信 restore CLI，仅在所选归档镜像的 admin 经正向识别确实不含证据恢复命令时例外于匹配 CLI 要求；归档源、目标镜像和部署资产不变，操作绑定该控制器的摘要，精确 `apply` 重跑必须使用同一控制器。独立 `verify` 必须使用能读取该新版操作凭证的 restore CLI，可以使用同一二进制，也可以使用摘要不同的兼容二进制。支持证据恢复的目标在 `plan` 和 `apply` 仍要求匹配 CLI；既有 C83→C84 前向恢复仍使用匹配的 C84 目标 CLI，若其 admin 经正向识别不含该命令，保留无 outcome 的历史操作语义。其他同构建及受保护路径不因该例外扩展；无需新增输入、凭据或人工步骤。
- 对 source-enrolled 部署，普通 restore 顺序不是重新准入的充分证明：独立 W2 与外部 maintenance guard 不属于 APP/attachments/signed authority 恢复单元，必须证明 source reconciliation、APP/W2 当前 generation、completed handoff 和 activated enrollment；W2 active 或恢复快照中的 active 均不足以单独放行。通用 restore 缺真实依赖时继续 fail closed，不得用空 adapter 声称 readiness。
- 受保护 source 备份与恢复已随 v1.40.0 发行，仅限 rootful Linux 本地 Compose：必须证明 source 是 fresh C83→C84 代次，且历史 V1 删除 ledger 从未使用；缺失或含糊的历史不是无使用证明，有使用记录或无法证明均拒绝。带历史 V1 删除 ledger 的受保护 source 备份和恢复永久不支持；不引入新的 ledger 或登记步骤替代现有证据。原受保护启动状态须证明 birth never-installed，installed、曾停用的 sticky lineage 或无法证明状态均拒绝。已安装或曾停用的 sticky birth 正向连续性恢复永久不支持，不再是 K 的必需专项。中断的 transfer 后原受保护 C84 应用跨开机复服永久不支持；同次开机恢复、已完成交接后的原来源围栏和恢复目标重启准入不受该排除影响。该发行路径不覆盖 S3。普通 local C90、历史 V1 continuation/replay/cursor 和 source 专用 0086 保留各自合同。两种代理、目标重启、请求重放、附件与 GC 已在隔离环境验收，不代表生产受保护恢复或完整 K/J/G2 验收。
- 该路径以显式 `--source-request-file` 区分采集与恢复，独立 source 归档格式为 `houfeng-compose-source-bundle/v1`，普通归档保持 `houfeng-compose-bundle/v1`。归档用 age X25519 加密，清单绑定成员内容及元数据、采集 ID 和用途、源 generation、镜像以及 APP/W2 身份；离线 verify 校验完整认证流并输出 manifest 和完整密文摘要。最终移交须停止旧 writer，持久读回同点归档，再由独立 W2 登记唯一最终切点；普通 `backup` 只恢复原服务，不授权前向移交。延迟迁往另一主机时同样需要这个已完成且可核验的最终切点、匹配归档和原请求；完成交接后保持原来源隔离，目标仍须完成封存、核验及显式开放。最终停机意图已存在或 W2 写入结果不明时保持围栏，不得将未知结果当作已完成交接。
- APP 与附件导入隔离空目标后，核验 C84 manifest、catalog、物理库存及 W2 记录的归档摘要、源切点和世代。W2 按同一 RID、实测目标身份推进一次；独立受限 C85 迁移重绑物理身份，保留逻辑身份、历史签名、原 namespace 义务与配额责任。真实物理读回及同 RID W2 交接决定后续动作。只有同一义务、同一 inode 的已登记临时名和正式名能作为一对恢复；未结临时文件依据实际字节、xattr 与原义务核实。
- W2 换代前，隔离恢复器持 writer 围栏校验[逻辑证据](../evidence-snapshot.md#36-deletionexport-与-recovery)，将结果绑定采集、原及后继 generation、精确恢复请求和 RID；`apply` 重跑及 `verify` 核对同一检查点。有效历史导入缺来源证明时保留数据并记录 `legacy-incomplete`，不进行即时清理；损坏或回执冲突阻止换代。
- 受保护来源退役已在 APP 提交、W2 尚未收到终态时，恢复器核对原准备记录和 APP 退役屏障，在本次 RID 下补齐终态。原采集切点的准备记录摘要、终态序号及哈希保持不变。恢复器须验证 W2 终态链包含原切点，逐项核对新增终态的退役身份、原世代、屏障摘要和可见范围，在目标准入关闭时为后继世代登记绑定。只有准备记录且同一来源没有退役屏障或终态时，保留覆盖未知状态，禁止推断已退役。已有终态覆盖同一来源的其他准备尝试。
- W2 补写或 APP 绑定提交后中断，原请求续接只接受完全一致的结果。凭据交接前须核对 W2 封存的准备记录和最终链头与实际终态及 APP 绑定一致。证据不匹配时保持目标关闭。复服后的正常退役可继续推进 W2 链头。
- 首次 `apply` 仅封存 `sealed_closed`；显式 `apply --activate-source` 还须核验真实 APP/W2、交接、新凭据和物理 namespace，在 guard 内开放确切 RID 的 namespace 与 launch，验证隔离和正式路径双成员续租后才启动业务。可能已有 writer 接入的重放须先关闭入口、停止并排空旧 writer 与数据库会话。`verify` 按实际状态核对封存目标或复服目标；普通 restore 不接纳 source 归档，独立 W2、旧 maintenance guard 和旧容器状态不从归档回写。最终停机、拒绝及重启边界见 [Compose authority](../platform/compose-authority.md)，验收范围见[本地恢复](../../../design/local-recovery.md#本地恢复)。
- 已安装或曾停用的 sticky birth 正向连续性恢复永久不支持。既有安全约束仍适用：已安装 birth lineage 时，即使 APP 保留相同 generation/key/binding，恢复后重新准入也必须在完整离线 fence 后推进独立 W2 generation 并撤销旧 producer/proof，再做 request/checkpoint/coverage reconciliation；这不是受支持恢复路径的承诺。APP request 或 enable 行丢失不能重建 never-installed，也不能令同 key 降域。protected sticky expectation 与当前 launch/ACL manifest 必须匹配；所有新效果在连续性未知时保持关闭。该约束不承诺识别恶意 live rollback、并行 clone 或 APP/W2/control 一起回滚。
- Profile report：`houfeng-record-profile-report/v1`，字段只有 format / profile / commit / config_digest / suites / permanent_delete / missing。
  - `missing` 列出本次 profile 未能证明的 Markdown 客户端和 Comparison 删除能力。local、S3 的 integration 与 recovery 须各自在本轮通过相应验收才输出 `[]`。各报告的 `permanent_delete` 均为 `disabled`。部署的全部能力仍以该部署的实时 registry 为准。
  - 四个 profile 都保留普通 C85 的签名成员和启动绑定兼容性验收，通过真实受限角色和私有套接字验证两项探针。无接线时均为 `missing`，已接线但 worker 离线时均为 `unhealthy`，健康时均为 `present`。同一 V2 操作已验证 Comparison 清理收据、原证据尚未清除时，续跑探针仍健康，严格校验将 Comparison 标为 `unhealthy`，Markdown 保持 `present`。
  - 同轮必须核对非空客户端元数据、两项清理收据、幸存记录与结果谱系、原记录删除后的四类清理通知重取与持久确认、终态重放和严格健康恢复。离线浏览器副本仍为未知。永久删除预览与执行 HTTP 均须返回 503。仅在必跑项均有 RUN/PASS 且资源清理成功后输出报告，执行失败或跳过均拒绝出具报告。
  - local recovery、S3 integration 和 S3 recovery 使用各自隔离的 PostgreSQL 集群，在无进行中 V2 删除的两个时间点分别逻辑备份，均恢复到同名、新 OID 的空目标。沿用原角色、签名 authority 和空的本地附件命名空间。每次都须在证据校验与清理前后比对恢复数据，重新验证运行角色、worker、启动绑定及签名成员准入，不得重新播种业务数据。
    1. 首次恢复保留 Markdown 草稿和工作区、Comparison 工作台、保存尝试、依赖及证书和浏览器清理目标。上述就绪、签发、清理与重放必须在该恢复目标上完成。
    2. 第二次恢复点须已完成删除及清理通知确认。核对终态操作、九项收据、幸存记录和谱系、清理事件及确认，已删除的数据不得复活。原请求和 worker 重放不得重复结算或重发已确认的通知。
  - S3 integration 和 S3 recovery 各自必须运行 `TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery`。通过 `recordbackup.S3Store` 将上述两个 PostgreSQL 转储依次发布到本轮隔离 MinIO 版本桶的同一对象键。分别核对当前读回和指定版本读回的字节数及 SHA-256，要求服务端版本非空、非 `null` 且互异。`pg_restore` 仅接收校验通过的远端指定版本读回结果。终态发布后，第一版仍可按原版本读取，但用它恢复终态必须在替换数据库前失败。
  - 上述 C85 证据只覆盖客户端删除与 APP 转储的版本读写。两个 S3 profile 还须分别运行 `TestPostgresMinIOIntegrationRecordDeletionV2Physical`，使用普通 C87、真实业务写入、V2 签发和受限 worker，在本轮隔离的版本桶里核对独占附件与导出对象的精确版本缺失、共享引用与同键其他版本保留、删除后结算失败及接管重放。附件配额只结算一次。此用例不复用 C85 的空本地命名空间作为 S3 清理证明。
  - 两个 S3 profile 都要运行 `TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload`、`TestPostgresMinIOIntegrationRecordDeletionV2UploadRecovery` 和 `TestPostgresMinIOIntegrationRecordDeletionV2UnresolvedUpload`。分别核对 Center 代收后从上传到 V2 精确清理的全过程、派发结果未知时的恢复，以及旧预签名在途 PUT 的阻断。已知临时版本删除后仍可能出现新版本，不能据此签发清理或结算配额。
  - S3 integration 还须验证 C84 直连上传重试、写入前检查失败不留发布意图、数据库提交响应丢失时可读回和不可读回两种结果，以及存储服务返回可重试错误时的实际 PUT 次数。两个 S3 profile 均须验证同一上传相同或不同正文并发、慢正文跨围栏和过期、恢复时草稿与对象锁序、上传根保留和已移除两种恢复结果。
  - 两个 S3 profile 还须运行 `TestPostgresMinIOIntegrationProductionS3Worker`，验证普通 C87 的 S3 worker 接线、真实受限登录、健康通道与已签发操作。local integration 须验证普通 C87 冷升级与原签名承接。隔离版本桶的验收不能证明真实 provider 的远端写能力已关闭，也不授权在任何已部署桶上执行删除。
  - 这两次恢复只证明恢复点中已有的事实随 APP 数据库恢复。更早的备份不能据此推断已包含后续删除。完整 Compose 归档、物理附件重绑、source/W2 恢复和生产部署仍按各自合同单独验收。
- `EncodeExternalCopies` 只输出 `scope` / `kind` / `count_status` / `copy_count`，并按 `SurvivingCopySummary.Validate` 拒绝非闭合 scope/kind 与非法计数：known 必须为正数，unknown 只允许 `record_markdown_client/offline_browser_buffer` 且编码 `copy_count:null`。
- `0059` 是 portability owner 修复，使用 musl 安全的 `blob_key` CHECK。保持已发行 migration 字节不变。普通物理恢复来源与清理接续使用前向迁移和精确 APP ACL 合同。
- 正式 CLI 复用 `recordbackup` 的普通 Compose 包格式与 `composerecovery` 编排，管理员一次性命令仅在隔离目标内执行重绑、获准的前向过渡、证据恢复及读回。通用 `recordbackup` / `recordrestore` 服务保留其独立合同。普通 Compose 恢复成功不增加 G2 readiness，也不单独授权永久删除 HTTP；符合条件的普通 local C90 按现行合同有限开放。
- 受保护 source 的发行与隔离验收范围独立于普通 Compose CLI，不能以任一路径的局部证据声称完整 K/J/G2 readiness 或生产受保护恢复验收。
- 脚本 profile：`--profile local|s3`；Docker、`setsid` 或支持 `--default-signal` 的 `env` 缺失时，在创建 workspace/Docker 资源前 fail-closed。recovery `--all` 不重跑已知 Alpine portability-deletion 种子缺陷。capacity 默认只跑单元；`--profile` 才用 `HOUFENG_ACTIVITY_PERF_SCALE=0.001`（最少 1000 行）。browser 用 Node 22 + `$HOME/.cache/ms-playwright`（若存在）并扫描 `web/dist`。
- 通用 PostgreSQL fixture 的每个数据目录使用上限 4 GiB 的临时 tmpfs；上限不预分配内存，container 删除后数据随之消失。完整百万行性能门禁不能借用 capacity profile 的缩放来规避空间不足，运行主机须提供足够内存/交换空间。
- `postgres-v2-locks` 是独立 owned 2PC/重启验收模式，固定 `postgres:16-alpine`；仅 APP 使用 runner 独占 named volume 和 `max_prepared_transactions=16`，其它三个实例仍用原 tmpfs。volume 创建、挂载与清理都核三 ownership labels；不更改普通 postgres/PG16 或生产配置。该模式拒绝父环境预填 `HOUFENG_RECORD_PLATFORM_V2_LOCKS`、`HOUFENG_RECORD_PLATFORM_APP_CONTAINER_ID`、`HOUFENG_RECORD_PLATFORM_APP_VOLUME`、`HOUFENG_RECORD_PLATFORM_APP_SYSTEM_IDENTIFIER`，由实际启动结果设置，普通模式在 child 环境显式清除四项。
- prepared 验收只运行 `TestRecordDeletionV2PreparedLocks`，runner 明确要求该 parent RUN/PASS 且无 skip。测试必须独立核 full container ID、三 labels、host network、loopback/port、真实 data mount、system identifier、实际 prepared 配置及 worker/database/GID；坐标本身不授权 Docker 动作。四个独立 fixture 覆盖 activity/finish 与 COMMIT/ROLLBACK PREPARED，在 expiry 前成功命令并 PREPARE，实际证明 waiter 阻塞，核身份后按 full ID 重启 APP，再用 fresh pool 证明同 GID/锁与原 worker 结算。失败仅清理本 fixture 的 exact GID，不处理未知 prepared；普通 profile 不运行该 parent。
- 完整 store/migrate 验证按三类依赖执行。通用 PostgreSQL lane 排除 `TestPostgresIntegrationAppACLR2` 和依赖 MinIO 的 store 场景。R2 交由 `postgres-validation.md` 的三个精确镜像 lane。S3 交由 `run-records-integration.sh --profile s3`，包括 `TestPostgresMinIOIntegration…`（含客户端删除双恢复）、`TestPostgresIntegrationAttachmentDeletionPurgesExclusiveS3BlobExactlyOnce` 和 `TestPostgresIntegrationAttachmentUploadServiceS3CenterWorkflow`。business-postgres 使用既有显式 anchor 闭集，不替代这些 MinIO 外部依赖。三类全部 RUN/PASS 才能宣称完整门禁通过，任何一类的 skip/fail 都不能豁免。
- S3 profile 保持原 selector，并包含 `attachments` 包及 `S3BlobStore|PostgresIntegrationAttachmentBlobGC|PostgresIntegrationAttachmentDeletion`，覆盖维护 backend、两条真实 GC consumer 和既有 shared/pin/reference/publication-exclusion 回归。报告 `suites` 与 `config_digest` 登记含 Center 代收上传在内的六个确切 store 测试名、两个历史版本 store 测试、`TestS3BlobStoreDeleteGCVersionExactVersion`、`TestS3BlobStoreDeleteGCVersionFailsClosed` 及 `store.PostgresIntegrationAttachmentBlobGC` / `store.PostgresIntegrationAttachmentDeletion` 组。backend 组需要真实 MinIO，不能混入无外部依赖验收。
- local selector、config material 和报告 suites 必须登记 `TestPostgresIntegrationImportAttachmentGCFence`；S3 同时登记它和 `TestPostgresMinIOIntegrationImportAttachmentGCFence`，不减少原 mandatory suites。两个顶层用例通过真实 signed authority provisioning、activation receipt、同步 heartbeat、direct constrained runtime 与真实 admission 接上 Application/Apply 和 attachment participant；仅用真实 Blob 的 Put 返回后 barrier，不包装 staging 或替换 importer/gate。固定 authority catalog role 必须由 owned fixture 创建和清理，禁止覆盖既存外来角色。矩阵与原子 quota 要求见 [删除合同](deletion-recovery.md) 与 [观察协议](../platform/delivery-primitives.md#import-的-pre-put-gc-生命周期观察)。
- 两个 profile 的 selector、共同 config material 与报告 suites 同时登记
  `TestPostgresIntegrationAttachmentBlobPublicationCrashRestartLocal` 及其
  `ReferenceFences` 顶层；既有 S3 `MinIO` selector 包含 publication crash 顶层。
  prepared/unbound shared-object 与 bound noncurrent V1 场景放在各 backend 原
  crash cutpoint 之后；前者须保留 refs/pins/bytes，后者须一次 RunOnce 后 retry_wait
  且两版本 bytes 保持，不能为了 fixture 清理伪造 terminal outcome。
  独立 local 精确子场景保留原始红绿输出，非 go-test 程序用真实受限 repository/
  backend 证明 retained bytes 保持；local profile exit0/report 不冒充每条 child stream。
- 两个 profile 同时登记 `TestPostgresIntegrationRevisionMutationDiscovery` 的
  `DraftAndStaleSets`、`CertifiedCopies`、`CaptureIntentIsNotConsumed` 三个顶层，
  selector、config material 与报告 suites 一致且不减少旧套件。真实 signed fixture
  在同一受限只读 transaction 内验证 admission，再发现完整 draft/旧状态/认证来源，
  不消耗 capture intent、不改变业务行；这只证明资源声明，不证明锁获取或 gate 围栏。
  comparison 预览的 distinct 保留结果、CAS 与 incomplete 拒绝由既有
  `TestPostgresIntegrationRecordDeletionClientAndComparison` 覆盖。
- 本地持久 I/O 验收在 local profile 登记 namespace/guard、obligation、真实跨进程 SIGKILL/recovery、admin、共享 archive 和 revision batch 等精确顶层及关键子场景；共同 config material 与 suites 从同一 mandatory 清单登记，每项必须实际 RUN/PASS。两个 profile 都登记 `TestLocalBlobManagedNamespaceAndGuard`、`TestPostgresIntegrationLocalBlobObligationLifecycle`、processor crash 和三个 `LocalDraftContract` / `LocalDraftCleanupContract` / `LocalPublicationContract` 顶层。S3 另登记 `TestPostgresMinIOIntegrationPublicationCleanupContract`，该测试须归入真实 MinIO lane，不能在无 MinIO 的通用 PG lane 中以 skip 代替。实际 btrfs 证据要求 `HOUFENG_RECORDS_REQUIRE_BTRFS=1`；真实 UID/生产 binary smoke 另行验收，不用 profile 报告代证。
- local profile 还须验证历史角色绑定、稀疏迁移链及中间摘要异常、删除版本与绑定不可变性，以及草稿检查点删除失败后的回滚和重试。可选 authority 角色缺席与预先存在、上传责任缺失与过期、发布时间微秒精度重放、原生和继承的 Comparison 索引完成失败回滚与重放，均须取得对应子场景的 RUN/PASS。
- local 和 S3 integration 按包设置 60 分钟总超时，覆盖串行执行的真实租约过期和接管等待。各场景内部的时限和性能预算保持不变。local 写入围栏回归必须逐项核对 RUN/PASS。
  - 源记录或目标记录有活跃删除围栏时均拒绝复制，未设围栏时双向复制成功。
  - 已派发的本地上传跨过围栏只能向原写入义务登记物化结果，不发布引用、创建处理任务或结算配额。
  - 已暂存的 Markdown 导出保留原义务与独立字节，禁止发布，元数据与下载均不可用。运行角色不能直接写入导出作业或设置记录删除围栏。
  - 通知启动与排空须覆盖两种锁序、V1 提交时过期回滚、V2 等待中过期回滚和最终授权后持锁晚提交与接管，详见[协作通知合同](collaboration-notifications.md)。
- 两个 profile 还必须实际通过 `TestPostgresIntegrationLocalWriteCommitLoss` 的四种 dispatch/return
  确认丢失与 resolve 可用/不可用场景，以及 `TestPostgresIntegrationLocalMutationAuthority`、
  `TestPostgresIntegrationLocalPublicationRepeatableRead`。这些真实 PG/local 测试要求两个 profile
  的 `TMPDIR` 都在 btrfs 上；local profile 另强制匿名临时 inode 打开、身份 fsync、持久登记、
  链接后的四个进程中断切点。不存在 RUN/PASS 或出现 skip 时拒绝报告成功。
- 两个 profile 的 required tests 同时登记 `TestPostgresIntegrationRecordDeletionV2TransactionLocks` 和 `TestPostgresIntegrationRecordDeletionV2LocalDispatch`。前者覆盖晚提交、过期新命令、savepoint/终态/creator 保护、最终效果等待和 direct-call isolation；后者以实际 key guard、operation-bound SQL 成功后的提交 barrier、真实文件/共享引用及 fresh-owner 恢复验证 late bound claim、late bind 和未 bound 拒绝。它们不替代独立 prepared/restart 或四 production binary smoke。
- local 与 S3 都以 verbose、包级串行方式运行 child；成功或失败均将完整 child 证据输出到 stderr，stdout 保留 v1 profile JSON，`permanent_delete=disabled` 不变。归档时保留两条 stream，逐项确认原有及新增顶层和各子场景 RUN/PASS、无 skip/fail；报告 JSON 或 detector PASS 本身不是业务验收。固定 `postgres:16-alpine` 与 `minio/minio:RELEASE.2024-12-18T13-15-44Z` 的专用服务结果，不代表完整 PG/catalog、独立 S3 恢复/remap、实际恢复环境或 G1/G2 已通过。非 `go test` 的独立 local smoke 应覆盖 Put→GC completion→旧 Apply 冲突/no refs/planned→fresh Apply 成功/readback/quota 一次，不使用 test-only bridge。
- 两个 profile 的 selector、config material 和报告 suites 登记 `TestPostgresIntegrationSourceRetirementAuthority`，包含 W1 legacy source 的精确及 project 级阻断、合法独立 record 路径和其他 source/deployment 对照；这是 source 退休局部验收，不等于 offline fence、恢复 coverage 或完整 credential handoff 通过。
- 冻结 R1 catalog/convergence fixture 只物化 `0001…0051` 的 52 项历史迁移，运行时校验使用相同冻结源集；当前全量迁移仍由 current 合同验证。不能为了让历史 fixture 接受当前 schema 而放宽未知 managed object 拒绝规则。
- Runner identity：`HOUFENG_RECORDS_RUN_ID` 只允许 1–80 个 `[A-Za-z0-9_.-]`；默认值来自随机 workspace basename。每个 workspace 另生成唯一 owner id。container 与 volume 必须同时带 `com.houfeng.records.runner`、`com.houfeng.records.run`、`com.houfeng.records.owner`。
- MinIO runner 在 host network 下同时把 S3 API 与管理 console 限定为 loopback；console 使用 `--console-address 127.0.0.1:0` 分配临时端口，不依赖默认全接口监听。此固定版本日志显示配置端口 0，实际监听端口须以进程 socket 核对，不能把日志中的 0 当可连接端口。
- Resource ownership：candidate 在 create 前登记；S3 volume 使用 owner 派生的显式 name，create 后且 mount 前核验三 labels。cleanup 再次核验三 labels；container 只按 inspect 返回的 immutable ID 删除。name collision、ownership mismatch/inspect failure均 fail-closed，不删除或挂载外来资源。禁止 prefix cleanup、prune 和历史 residue 清理。
- Cleanup：三个 runner 共用 `scripts/lib/records-runner-lifecycle.sh`，顺序固定为 containers → volumes → workspace，并尝试完所有项目。body 非零 N 始终返回 N；body 为 0 且任一 cleanup 失败返回非零。`HOUFENG_RECORDS_KEEP_WORKSPACE=1` 仍删除 containers，只保留并打印 exact volume/workspace，integration 和 recovery 不向标准输出发布验收报告；required gate 必须 unset。
- 本地删除能力探针的数据库转储、临时签名状态及可执行文件位于 runner 私有工作区内。探针在创建容器前登记唯一候选，若启动前发生中断，父 runner 复核该候选及归属后按不可变 ID 清理。
- Evidence：stdout/stderr sink 必须全部 wait。skip scan 的 grep 0 → skip failure，1 → clean，2+ → evidence failure；sink/scan 失败不得 false-green，body 原非零码仍优先。
- Signal：长跑 body 必须位于 runner-owned process group；INT/TERM 只转发给 owned group并有界等待嵌套 cleanup。cleanup/emergency cleanup 期间后续 INT/TERM 不得打断 Docker/filesystem teardown；最终保持 130/143。SIGKILL/daemon crash 仅由本次唯一 run label 的 real gate 提供精确恢复边界。
- Real lifecycle gate：为 integration/recovery 分配唯一 run labels 与 test-owned TMPDIR，运行前要求 label 为空；每条 S3 runner 后断言 container/volume/TMPDIR 零残留，并比较递归 root-owned `/tmp/houfeng-records-*` 快照。emergency cleanup 只处理已登记的 exact label/path，不能清理未知历史状态或把 residue assertion 变绿。local 两 profile 也必须通过。

---

## 4. Validation & Error Matrix

| 条件 | 结果 |
|---|---|
| 缺 markdown / comparison deletion、已接线探针不健康，或 backup/restore 未成对接线 | `permanent_delete=disabled`；缺接线标 `missing`，已接线探针失败标 unhealthy |
| `RecordDeletions(nil)` 或不符合开放条件的部署 | HTTP 永久删除保持关闭；合格的普通 local C90 按现行合同有限开放 |
| 非空 restore 目标 | `ErrTargetNotEmpty`，不 serving / 不 workers |
| `PurgedKinds` 仍可见 | `ErrResurrectionBlocked` |
| Encode / 脚本 / CLI 源含 `postgres://`、`password=secret`、`# title` 等 | `ErrContentLeak` |
| 生产 `web/src`（非测试）或 `web/dist` 含 e2e fixture token | `ErrContentLeak` / browser 脚本失败 |
| Alpine `0058` `blob_key` 512-bounded class repeat | `0059` 改为 `char_length` + 无上界 class repeat；不改 `0058` 原文 |
| 集成 / 恢复 / 安全 / 容量命令出现 `--- SKIP:` | 命令失败，不能当通过证据 |
| evidence sink 非零，或 skip scan 返回 2+ | body=0 时 gate 非零；body=N 时保留 N，并输出 evidence diagnostic |
| body=0，任一 container/volume/workspace teardown 失败 | 尝试完后续清理，最终非零 |
| body=N，teardown 同时失败 | 尝试完后续清理并报告 diagnostic，最终仍为 N |
| container/volume name collision、三 labels 不匹配或 inspect 失败 | 不挂载、不删除外来资源；runner fail-closed |
| INT/TERM 到达长跑 body | 只转发 owned process group；等待分层 cleanup 后返回 130/143 |

---

## 5. Good / Base / Bad Cases

- Good：仅完整健康矩阵可报告内部 `permanent_delete=enabled`。任一项失败都拒绝新签发，禁止把健康状态当作用户确认或自动清理授权。
- Good：Create 只在全部 artifact 发布后写 manifest；Apply 失败永不 ready。
- Good：S3 runner 在 create 前登记 owner-derived volume candidate，create 后核验三 labels，cleanup 按 immutable container ID 删除；real gate 返回后本次 label/TMPDIR 均为空。
- Base：裸程序、非普通部署和缺少编排证明的构造测试不能以局部组件健康代替完整矩阵。
- Base：local profile 没有 MinIO volume，但仍复用相同 body/evidence/signal/cleanup 状态机。
- Bad：把健康空闲 worker 当成删除执行证据，或为让 PD 变绿而跳过真实 markdown/comparison health 或单边接线 backup。
- Bad：把失败集成标成 skip，或把 `AdmissionGateFunc` / allow-all 带进生产。
- Bad：仅凭预生成 name 执行 `docker rm`，匿名 create 成功后才登记 volume，吞掉 `tee`/grep/cleanup 状态，或用 prefix/prune 清理。

---

## 6. Tests Required

- `internal/center/recordreadiness/registry_test.go`：20 kind、成对规则、PD 决策、Encode 无泄漏。
- `security_corpus_test.go` / `acceptance_corpus_test.go`：语料清单在磁盘上存在；脚本 ratchet。
- `recordbackup` / `recordrestore` 服务与 CLI source ratchet：`plan`/`create`/`verify` 与 `plan`/`apply`/`verify`。
- `scripts/run-records-security.sh`、`run-records-capacity.sh`、`run-records-browser.sh`、integration / recovery profiles。
- 断言点：PD disabled 原因精确；复活被拦；外部副本无内容；`web/dist` 无 `dashboardTestFixtures` / `coreRouteProfile`。
- `internal/center/recordbackup/runner_lifecycle_test.go` 必须通过 fake toolchain 执行 integration/recovery local+S3 与 direct child 真实 entrypoint，覆盖 body/cleanup precedence、继续清理、evidence sink/scan、partial create、foreign/replaced ownership、keep 和 signal/watchdog matrix。
- `scripts/test-records-s3-lifecycle.sh` 必须真实运行两条 S3 profile，断言唯一 run label 下 container/volume 为零、test-owned TMPDIR 为空、递归 root-owned 快照不变；另跑两条 local profile。测试只能操作本次 label/path。

---

## 7. Wrong vs Correct

```go
// Wrong: 绕过适用的部署准入和完整能力检查而接线签发者。
handlers.RecordDeletions(unqualifiedIssuer)

// Correct: 不符合开放条件时保持关闭；合格的普通 local C90 按现行合同接线。
handlers.RecordDeletions(nil)
```

```go
// Wrong: 只接线 backup。
input.Backup = orchestration

// Correct: backup 与 restore 同时有或同时无。
```

```bash
# Wrong: name 被登记就直接授权删除；cleanup 状态被吞掉。
containers+=("$name")
docker run --name "$name" ...
docker rm -f "$name" || true

# Correct: candidate 可在 create 前登记，但删除前必须核验本次三 labels；
# container 使用 inspect 返回的 immutable ID，body/cleanup 状态由共享 helper 仲裁。
containers+=("$name")
docker run --name "$name" \
  --label "com.houfeng.records.runner=$records_runner_kind" \
  --label "com.houfeng.records.run=$records_run_id" \
  --label "com.houfeng.records.owner=$records_owner_id" ...
records_runner_cleanup "$body_status"
```

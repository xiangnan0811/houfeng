# Compose authority 与协调恢复

## Scenario: single-host Compose Records authority and membership heartbeat

### 1. Scope / Trigger

- Trigger：修改 `internal/center/recordauthority/`、Compose deploy init/authority runtime、`0060` 历史 heartbeat、`0081` 的 membership/worker admission、current APP ACL fragment、activation/rotation projector、deployment-ID file loading，或 `deployment_contract_state` / `deployment_membership` 的 Compose recovery contract。
- 此场景覆盖 single-host ordinary Compose 的 V2 signed membership 与历史 source-enrolled V1。signed state 位于 PostgreSQL 外；activation/rotation 复用已有 migrator-owned projector，renewal 使用受限 heartbeat。不得让 db-init 直接编造 contract/membership，也不得给 Center allow gate。

### 2. Signatures

```go
func recordauthority.CreateComposeState(root string) (recordauthority.VerifiedComposeState, error)
func recordauthority.LoadComposeState(root string) (recordauthority.VerifiedComposeState, error)
func recordauthority.PersistActivationReceipt(root string, state recordauthority.VerifiedComposeState, receipt []byte) error
func recordauthority.VerifyActivationReceipt(root string, state recordauthority.VerifiedComposeState) error
func recordauthority.PreviewComposeMembershipV2(root string) (recordauthority.VerifiedComposeState, error)
func recordauthority.PrepareComposeMembershipV2(root string) (recordauthority.VerifiedComposeState, error)
func recordauthority.PersistMembershipRotationReceipt(root string, state recordauthority.VerifiedComposeState, receipt []byte) error
func recordauthority.VerifyMembershipRotationReceipt(root string, state recordauthority.VerifiedComposeState) error
func recordauthority.MarshalMembershipHeartbeatCommandV2(state recordauthority.VerifiedComposeState, issuedAt time.Time) ([]byte, time.Time, error)
func recordauthority.MarshalMembershipHeartbeatCommandV1(state recordauthority.VerifiedComposeState, issuedAt time.Time) ([]byte, time.Time, error)
func migrate.ProjectComposeMembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte) ([]byte, error)

func deploy.InitializeCompose(ctx context.Context, config deploy.ComposeInitConfig) error
func deploy.RunComposeAuthority(ctx context.Context) error
```

- `ActivationCommand` 始终从原 V1 genesis 派生；V2 `MembershipRotation` 从已验证 genesis 和 successor 重建，不能信任 caller 改写的 pointer、membership 或 digest。持久化前重新加载并比较完整 state。
- ordinary database boundary 是 owner-only `public.record_platform_compose_inventory_upgrade(bytea, bytea)` 与 authority-only `public.record_platform_compose_membership_heartbeat_v2(bytea)`；processor 另经 runtime-only `public.record_processor_worker_admit(text, text, text, text)` 在效果事务中核 membership。历史 V1 仍使用既有 activation projector 与 `public.record_platform_compose_membership_heartbeat(bytea)`。

### 3. Contracts

- State root 必须完整验证类型、mode、长度、规范 JSON、Ed25519 签名、ledger 链、deployment、原始 database credential digest 与固定 inventory。真实 V1 是可验证的历史输入；原 genesis、key、credential、activation command 和 activation receipt 保持字节不变。V2 是追加的 `private/membership-successor.json`，带 sequence 2、genesis previous hash、相同 public key/credential digest/base activation digest、mutation ID 和固定有序 membership。存在损坏 successor 时拒绝，不能回退 V1。回归使用修改 writer 前捕获的真实 V1 producer 夹具，不用新 writer 重造前驱。
- V2 顺序固定：`compose-center` / `api` / `records.runtime`，epoch 2、fence 1、LB=true、queue=false；`compose-processor` / `worker` / `records.runtime`，epoch 2、fence 1、LB=false、queue=true。project 均为 `default`。这些 signed flags 是授权 inventory，不是进程存活证明。规范 JSON 使用声明字段顺序；domain-separated digest 对 UTF-8 domain、零字节、payload 字节长度的 uint32BE 和 payload 做 SHA-256。identity digest、rotation mutation、successor entry 和 trust head 分别使用 V2 域，rotation 从 genesis 精确推进 ledger/identity/trust 至 2，adapter policy 与 fence 不变。
- `PreviewComposeMembershipV2` 只验证并推导，不发布文件，也不证明 DB 已应用；`PrepareComposeMembershipV2` 发布或重验确定的 successor，successor 存在本身同样不是 DB 应用证明。source 未启用且 birth 从未安装的普通路径，fresh/inactive DB 可准备并原子投影；已经 active 的普通 V1 必须通过显式 cold upgrade，普通 `InitializeCompose` 拒绝自动升级。active DB 与缺失、损坏或不同的 state 拒绝，不能在 active contract 上重新生成。普通投影仍拒绝 source-enrolled；source V2 只经下述独立受控过渡。
- `ProjectComposeMembershipV2` 在同一 `SERIALIZABLE` transaction 内验证 direct migrator、内嵌的当前 source、manifest、ledger、全部 role 与 catalog 后调用受限 wrapper，只有 COMMIT 成功才返回 rotation receipt。fresh activation + rotation + 两行 inventory 同事务；已 active 的 exact V1 center 可保留原 `created_at` 并升级，即使旧 lease 尚未过期，不能覆盖 processor 冲突或其他未知 identity。存在 immutable command anchor 时 replay 精确比较原 activation、rotation、receipt、manifest/source identity 与完整 head/rows，不重跑 genesis CAS、不写状态；OPEN 的匹配 launch 或 CLOSED/absent launch 均可 replay，真正 transition 必须 launch CLOSED/absent。receipt 仅在成功 COMMIT 后持久化到独立 `private/membership-rotation-receipt.json`；未知 COMMIT 通过新事务 exact replay 判定，冲突或缺少 anchor 的已旋转状态拒绝。
- 对已有普通 V2 的 C81→C82 冷切换，控制器冻结真实 C81 manifest、已应用 membership/launch 和目标契约。受控执行者通过 APP 后继校验后追加原签名命令与 receipt 对 C82 head 的授权绑定，随后验证并打开目标 launch。旧 receipt、权威 ledger 与上一轮 READY 不变。仅直接 C82 后继可以沿用绑定。中断后按同一 ACTIVE 操作复核已提交的 manifest 和绑定，并继续发布与验证目标；普通初始化不执行该跨版本授权。
- C83 的普通冷后继从精确 C82 manifest 进入。C83 追加自己的绑定，保留原签名命令及原 C82 绑定。C81 先按原合同到达 C82。
- C84 已签名普通 V2 的承接只接受精确 C83→C84 和 source/birth 缺席。保留 frozen C81→C82→C83 各边及其原有证据，不允许任意后继 manifest 自动承接。
- 普通本机 C84→C85 冷切换只接受精确 C84 manifest、已验签的 epoch-2 命令和 receipt、OPEN launch 及同一物理 local namespace。先关闭前驱，再收敛并绑定精确 C85 后继；原签名证据和旧绑定保持不变。中断重放只接受封存前驱或其精确已提交后继。同构 C85 后继继续使用已有绑定；fresh C85 使用独立 genesis。source/birth 与 C83→C85 不在此路径。
- 普通 C87 冷切换接受精确 C85 或 C84。封存原 OPEN launch、manifest、存储配置和已验签的双成员命令与回执，关闭前驱后才可提交升级。C87 不改写原 transition，承接记录同时核对签名起点、直接前驱和当前后继。只允许重放同一绑定，提交后中断可由原操作继续投影和发布。新建 C87 直接投影，同合同替换保持已有证据。冷升级不切换附件后端或迁移对象。
- 普通空目标前向恢复使用[独立恢复流程](../records/integration-recovery.md)。从隔离库读回精确 C83 和原发布 launch，重绑后关闭此前驱，向 C84 追加原签名命令与 receipt 的绑定，并验证与目标二进制匹配的新 launch。恢复沿用原签名历史，租约由发布后的正常启动续期。原主机的 cold/boot 证明不随归档恢复。
- 新行的 `created_at` 使用真实事务时间，初始两个 membership 都 LB=false、queue=false，placeholder expiry 为事务时间加 90 秒，以满足 frozen `heartbeat_expires_at > created_at` CHECK；不得伪造回溯时间或把 pending 当作 admitted。首次 V2 heartbeat 同事务把两行设置为 signed inventory 的最终 flags 和相同的新 90 秒 expiry，之后只接受完整 all-pending 或完整 all-active pair，renewed/elapsed expiry 不是 identity 漂移。任何 partial pair、混合 flags、不同 head/identity 或错误角色均整体拒绝。
- V2 heartbeat 是 240-byte closed command：projection header version 1、operation 4、9 fields，依次为 deployment、genesis activation bundle digest、ledger sequence/hash、identity epoch/digest、fence、issued/expiry Unix seconds；sequence/epoch 均为 2、fence 为 1，整数必须在正 PostgreSQL bigint 范围。issued 在 DB 时钟 ±30 秒，expiry 必须恰为 issued+90 秒、未来且距 DB transaction time 不超过 120 秒。锁住 source/launch、当前 manifest/contract，再按 center→processor 顺序锁行并原子续租；竞争按现有 NOWAIT/整事务重试规则处理。
- `houfeng_records_authority` 是独立受限 direct login，仅获得 database connect、`public` usage、相应 heartbeat EXECUTE 与 `source_maintenance_status()` / `record_birth_launch_inspect(bigint, bytea)` 等窄只读入口，不获原始表 DML、launch mutation 或通用 projector EXECUTE。V2 heartbeat 还在函数内核对固定 authority direct session；runtime、admin、worker 和 PUBLIC 无 delegated heartbeat EXECUTE。migrator 是函数 owner，不因此把通用 projector 权限授给应用角色。
- 0060 的 177-byte V1 heartbeat 和 epoch-1 signed input 继续服务未转换的 source-enrolled 合同；V1 命令不得续租已切换的 epoch 2 domain。V2 普通与 source authority 均在各自共享 guard 内重载 durable state，验 activation/rotation receipts、当前 OPEN launch 与 DB；source 另须验证真实 W2 和适用 source 绑定。已有 source closure、retirement 保护不移除。30 秒刷新、有效 receipt 内健康，停止时不删除 membership；租约到期后效果准入关闭。
- 首次和周期续租均在取得共享管理锁并通过上述验证后、提交心跳前取得本次签发时间。V1 和 V2 均以同一次取时的 Unix 整秒签发和核对 90 秒到期回执。等待期间原租约照常到期。只有数据库回执精确匹配且管理锁退出复核成功后才更新本地健康期限。失败不延长原租约，沿用既有退出行为。
- Center 与 processor 只读各自的公开 launch binding；文件不含 producer、reader 或管理秘密。Center 默认路径为 `/run/houfeng/records-authority/birth-launch.json`，processor 为同目录 `birth-launch-processor.json`，可由 `HOUFENG_RECORD_BIRTH_LAUNCH_FILE` 指定受保护绝对路径。文件必须为 UID10002:GID10001、0440、单链接普通文件；祖先目录不得由运行用户写入或经符号链接绕过。启动器检查规范 JSON、process kind、配置 deployment ID 和实际 `/proc/self/exe` 摘要，缺文件不是 never-installed 证据。
- C81 introduced `AppRoleSetV2` with a mandatory, distinct `houfeng_record_deletion_worker` direct login. The bootstrap, runtime, platform-admin, deletion-worker and migrator passwords must be pairwise distinct. The authority credential remains independently derived from signed state. Secret staging supplies the worker password to db-init and the ordinary Compose worker's read-only directory. Center, processor and authority never receive it. Current convergence binds all three application roles. Old V1 manifests retain their original two bindings. The ordinary C87 worker checks the existing `compose-processor` queue lease and uses the restricted login and private health socket for both attachment backends. It creates no third signed membership. Source and birth retain their separate admission and do not gain a worker through this path. Matching schema and ACL alone cannot admit a worker or enable permanent-deletion HTTP.
- Source-enrolled Compose 的独立 W2 和受控 maintenance 配置/持久 flock anchor 位于 APP、attachments、signed authority 的恢复单元之外，不能随其回滚。普通 init/migrate/bootstrap/finalize/activation、secret staging 和每次 authority heartbeat 均使用同一受控目录、同一 Linux kernel 与共享 flock domain 的 shared guard；恢复维护持 exclusive guard。锁文件不得 unlink 或替换，身份不匹配 fail closed；跨 host 的 flock 不互斥，不能用它证明旧 endpoint 隔离。已 enrollment 不得通过省略配置关闭检查；正常参与者须核对 APP/W2 domain、active generation、recovery ID、W2 completed handoff 与 activated enrollment，W2 active 本身不够。
- 标准 Compose 的 `deploy-prepare-storage` 在既有 `maintenance` 挂载下自动准备 UID10002:GID10002、`0700` 的 `source/` 私有目录。现有 `maintenance-provision` 将控制文件发布到宿主机的 `maintenance/source/source-authority.json`，对应容器的 `/var/lib/houfeng-maintenance/source/source-authority.json`。标准新文件的 `guard_directory` 为字面值 `guard`，两侧都在控制文件旁打开同一目录和锁文件，并核对 device、inode 和 nonce。原有平铺路径及显式自定义配置继续按其绝对 sibling 路径验证。标准布局的两份配置并存或其中一份不安全时拒绝准入。普通备份和新的普通冷切换遇到任一标准控制文件即拒绝。
- source 离线围栏用 Linux 的挂载 ID 和 `mountinfo` 核对底层目录，显式路径也须通过物理重叠检查。只有标准路径下使用 `guard_directory: "guard"` 的配置可接受已声明的 maintenance bind 重叠。宿主机源、容器目的地、Compose 服务和读写模式均须匹配发布布局。围栏在停机核对和重放时重复验证，拒绝遮挡控制目录的挂载及外部容器的重叠访问。`fences/` 随对应的控制文件保留。普通冷切换继续使用原有挂载约束。
- 使用新目录的 source 交接须使用支持该布局的管理组件。既有配置和 fence 收据保留原路径，在原控制目录内精确重放。
- 使用 `guard_directory: "guard"` 的配置时，新 source fence 收据绑定实际 guard 的 device、inode 和 nonce。显式挂载别名也须在重放时核对该身份。绝对路径配置的历史收据保留原编码并按原请求重放。原控制文件缺失且目录仍有 fence 收据时，首次配置发布拒绝创建新 guard。
- 当前 generation 的角色 credential commitments 必须验证，旧 `.env`/staged secrets 不得作为修复手段回写旧密码。普通部署的 V1→V2 迁移需要上述 cold 边界；source-enrolled 继续既有 V1 合同，轮换/恢复不能绕过当前 commitment 与受控交接。
- W2 同时保存 purpose/principal 绑定的 credential commitment 与独立的 secret fingerprint。后者只对已核验的高熵明文密码做 domain-separated、长度前缀 hash，不含角色名、用途或 generation；恢复 staging 在同一 authority 锁内拒绝任何历史 generation 使用过的 fingerprint，换角色名或用途不能复用旧秘密。exact 重放必须同时匹配 principal、commitment、fingerprint；数据库不保存明文，fingerprint 不替代真实凭据验证或完整交接证明。
- 恢复中的 fresh W2 producer 可先以受约束 NOLOGIN 角色绑定，仅限当前 generation、mode=recovering 且 exact RID 尚未完成；reader/recovery 与普通 active 模式不借此放宽 LOGIN 要求。绑定和 credential staging 不开放 LOGIN，producer 的实际效果仍要求当前角色、active generation 与 completed handoff。
- 首次启用是外部 fencing 的 offline 操作：新发布的 guard 无法排空已经在无 guard 下运行的 callback。操作者必须实际停止、隔离并等待旧 writer/管理操作及 endpoint 退出，同时阻止其重启，再进行 enrollment；仅创建 guard、等待 heartbeat 过期或调用 `enroll-offline` 都不是安全 live cutover 的证明。source 恢复必须满足独立的最终切点、对账和显式开放合同；发行及隔离验收不证明实际部署或完整恢复已完成，不能恢复服务直到准入及 source reconciliation 可证明。
- 使用标准 source 控制目录、尚未安装 birth、且有 `OPEN` 的 generation-zero launch 登记的 C83/V1 部署，`source-authority enroll-compose` 在原 source 独占围栏内验证 APP/W2 身份与准入，并在首笔登记写入前持久发布 `fences/<RID>.launch-intent`。记录绑定原请求、guard、围栏清单、维护网桥、APP/W2 物理身份、已验签 V1 前驱、当前 manifest、原 launch revision/角色/两份规范字节、不可变镜像 ID 及发布目录的路径和 device/inode。停机的 Center 和 processor 正式服务容器必须来自同一镜像，并将同一受保护目录只读 bind 到 `/run/houfeng/records-authority`，且不被其他挂载遮挡；Compose one-off 仍须围栏，但不作为正式服务容器取证。标准挂载的保护校验失败时拒绝登记。记录不包含凭据，也不证明镜像内二进制已独立测量或服务已启动。
- 在既有 enrollment 准入仍有效时，同一 RID 重放精确核对持久记录的前驱、镜像、挂载及原围栏；拒绝漂移，不修复现场，也不重写记录。已发生 APP 或 W2 登记且未保存 launch 记录的历史 RID 不补签，保留既有 enrollment 重放语义。绑定不关闭或开放 launch、不替换文件、不恢复网络；V1 租约到期仍拒绝 enrollment，绑定不是到期后的恢复授权。
- 租约到期后，现有本机管理操作者可显式执行 `source-authority continue-compose-launch --request-file <原请求>`。该入口复用现有凭据，只对已封存的同一 RID 生效；普通 `enroll-compose` 不自动续接。持原独占 guard 重验原围栏、实际 APP/W2 物理身份、signed V1 投影和当前 C83 manifest。两库必须能读回完整且匹配的 generation 1 登记、角色凭据承诺和 W2 activation；缺失、部分登记、提交不明或漂移不补写。保持外部 writer 和管理操作排除，不恢复网络。必须从封存的不可变镜像独立读出两份可执行文件的实际字节并匹配原前驱摘要，再以封存的发布目录身份为准。
- 在首次关闭或替换前，`fences/<RID>.launch-preparation` 不可覆盖地绑定原 seal 摘要、已完成登记的证明和两份确定的后继绑定。它只记录本次准备进度，不替代再次显式授权。允许的重放状态是精确原 revision 和两份原文件，或有匹配准备记录的下一 revision `CLOSED` 且每份文件是原值或后继值。未知、缺失、外来或已经 `OPEN` 的后继不被采纳。只有两份后继文件与 APP `CLOSED` 登记全部持久读回才返回 `prepared_closed`；中断只做可确定的余步，不覆盖外来内容、不回滚或增加重复 revision。不写 enrollment、W2、旧租约或业务网络，不 `OPEN` 或启动服务。
- `source-authority prepare-compose-dual-admission --request-file <原请求> --target-image-id <固定 C84 镜像 ID>` 是显式 source 升级入口，不由 init 或旧续接隐式触发。只接受已封存、完全登记者、birth-never-installed 的精确 C83/V1 `prepared_closed`，在原围栏和独占 guard 内核对 APP/W2、真实 C83 manifest 与原收据，独立读取并绑定获准 C84 镜像的实际二进制。不可覆盖的后继意图须在升级或发布前持久，继续使用同一 RID 且不得改写 C83 证据。只追加 APP 迁移；保留 V1 genesis、source generation 1、W2 activation、凭据和 guard。专用 owner 投影原子写入 epoch 2、可精确重放的 source transition 与两个 pending 成员，不输出现实租约。确定的 C84 launch 与文件一致、仍 `CLOSED` 才返回 `dual_prepared_closed`。
- C84 准备及开放前的固定镜像测量同时检查运行身份的执行权限。Center、processor 和附件 namespace 初始化使用 UID10001:GID10001，authority 使用 UID10002:GID10002 并属于 GID10001。管理程序必须可由两个身份执行；任一所需权限不符时，拒绝推进 APP 或开放 launch。
- C84 source 分支保持与普通投影隔离。旧 V1 心跳不能续 epoch 2；V2 只可由原受限 authority 通过真实 W2 检查，并在匹配新 source transition、manifest 和 OPEN 文件/registry 后原子续租两名成员。仍 `CLOSED`、混合或外来成员、错身份、缺失收据和漂移保持拒绝；逾期成员在续租前不能产生运行时效果。不自动 OPEN、恢复网络、启动服务或配置运行时 W2 路径。
- `source-authority activate-compose-launch --request-file <原请求> --target-image-id <原封存 C84 镜像 ID>` 是单独的开放与复服授权。现有 root Compose 操作者调用一次；命令自动以 UID10002 使用原私有请求、source 配置和 guard。root 负责本机 Compose、Docker 网络和入口，不放宽 `.env` 或原请求的所有权/权限。使用已封存的工作负载镜像，不重跑 C84 投影、重写 launch 文件、轮换凭据或经普通 init、冷切换、managed boot 接管 source。
- 在原 APP 隔离并且已知 writer 停止时，核对精确 C84 manifest、source/W2、两个 pending 成员、两份 launch 字节和固定 Compose 部署目标；在首个效果前持久化绑定原证据、目标和恢复拓扑的 activation intent。原 EX 下由现有 direct migrator 按相同 revision、manifest、角色和两份登记作 `CLOSED`→`OPEN` CAS，提交先达到本地 WAL，再持久读回；不递增 revision。控制器串行锁留到命令结束；释放 EX 后才等待受限 authority 自取 SH。没有匹配 intent 的 `OPEN`、不明提交或未知观测不能放行 writer。
- 先在确切维护网桥上由实际 C84 authority 取得并推进两份同到期的实时租约，按 APP 时钟观察；此时 APP 不接业务网络。只恢复原封存的 DB 网络及别名，再从正式运行路径验证 authority 的后续双续租，验证现有凭据和附件 namespace，先启动 processor、最后启动带既定入口的 Center。不改 proxy 配置，不开新的 DB 端口或网络。两个正式业务容器通过既有只读维护挂载取得自动发布的 reader-only 投影；不挂载私有 source 控制文件，不借用 W2 producer、birth 或 APP owner 身份。既有 W2 endpoint 必须从容器实际可达，不能换库或绕过验证。永久删除 HTTP 保持 `CLOSED`。
- `restored` 表示同一 RID/revision 的确切网络、正式进程、launch 和续租均已读回；不是 Records 读写或附件任务的验收回执。中断后以原请求和同一镜像重放，按实际 SQL、文件和 Docker 状态判断余步；完整、匹配的复服重放不重启进程。若可能已有 writer 接入，先关入口、禁止重启、停止并等待已识别 writer 退出，隔离 APP 并结算旧 DB 会话，才继续。等待租约过期或重新关闭 launch 不会撤销已提交业务效果；无法证明归属或排空则拒绝推进。
- 复服后维护网桥保留原 ID 且没有端点。APP 只使用其原业务网络；保留的空网桥让中断重放可按原围栏重新隔离 APP。操作者无需另行创建或配置网络。
- v1.40.0 已发行的受保护 source 备份和恢复资格限于经证明 fresh 的 C83→C84、本地附件、birth never-installed 且可证明未使用历史 V1 删除 ledger；历史不明或有使用记录均拒绝。带历史 V1 删除 ledger 的受保护 source 备份与恢复永久不支持；原有 C83/V1 成员登记合同不等于证明删除 ledger 未使用。已安装或曾停用的 sticky birth 正向连续性恢复永久不支持，birth 状态无法证明时仍拒绝；S3 不在该发行范围。历史 V1 continuation/replay/cursor 和 source `0086` 独立保留。隔离验收不代表生产受保护恢复验收或 K/J/G2 整体闭合。
- 最终移交须在原 guard 内停止 writer 和旧数据库，以本地 socket 固定快照；归档持久读回后，独立 W2 才能锁定当前 generation 唯一最终切点及密文和 manifest 摘要。相同请求只可重放确切持久记录；身份漂移拒绝。普通备份完成后恢复原服务。
- `final_transfer` 在临时 fencing 前检查原附件清理义务，writer 排空后以停止快照复核。最终停机意图前确认阻塞时，在同次开机以原请求及 W2 范围结算临时围栏并恢复原服务；已有最终停机意图或 W2 写入结果不明时保持围栏。宿主机重启后可核对原围栏及 APP/W2 身份并启动确切原数据库，但原 C84 应用的附件 namespace 绑定原开机 UUID；中断 transfer 后原受保护 C84 应用跨开机复服永久不支持。该排除不改变同次开机的原请求恢复、完成交接后的原来源围栏或恢复目标的重启准入。延迟迁移仍须持久读回匹配的最终归档并由 W2 登记唯一最终切点；不以普通备份或未知 W2 写入结果代替。
- 目标经 C84 APP、文件和独立 W2 的同 RID 完成证据封存为 `sealed_closed`；显式开放前核对真实目标、签名 launch、W2、完成收据和新 namespace，按同一 revision 开放 namespace 与 launch。受限 authority 先在隔离网络、再经正式路径验证双成员续租，之后才启动 processor 和 Center。恢复目标重启后的同 RID 显式开放须在原 guard 内重验物理身份并登记当前开机；单独启动容器不能颁发准入。隔离环境已验收该范围，不代替生产受保护恢复验收。
- 新建的受保护 Btrfs 恢复目标在 W2 换代前绑定文件系统 UUID、子卷树 ID、子卷 UUID 和开机身份。重启后即使内核重新分配设备号，也必须证明是原卷、原子卷和原目录。设备号未变时也要核对已有绑定。同次开机内设备号漂移、目录替换、快照替代或稳定身份无法核验时拒绝准入。旧回执缺少稳定身份时沿用原设备号及 inode 校验，不能用当前观测补签。
- PostgreSQL 目录、封存清单、维护锁、备份写入围栏及附件 namespace 保留原登记身份。重启后的核验只在已证明对应关系的范围内按原登记设备号核对持久记录；当前文件描述符、路径、容器挂载及硬链接仍按实际设备号与 inode 核对。Center 和处理器加入备份围栏时必须核对原锁文件与目录，不重建或转换已有锁。重放不改写封存摘要、旧交接或清理义务，也不以磁盘匹配代替新开机的显式准入。
- source activation 对包含 deletion worker 的已封存 Compose base，先核对原文件身份与摘要，再从原 YAML 派生 root-private 临时 base：移除 worker service、storage/secrets/Center 的 worker wiring，以及 Center 的两份精确 deletion bind。渲染、服务 hash、启动和重放均使用该派生 base、原 project directory、原 proxy 和原 override；执行前后重验原始输入。历史无 worker recipe 继续使用原文件与原 override 字节。两种路径均不要求升级 Compose；observer 仍拒绝意外 worker、wiring 或挂载。临时文件不改变封存输入或持久 intent。
- 受保护 source maintenance 配置持久保存 `birth_installed`、稳定 lineage、协议版本和独立 birth reader 连接。已安装后停用不清除此要求。普通 init/heartbeat 核 protected expectation、当前 signed activation、实际 Center/processor 二进制、当前 APP/source binding；已安装时先在 APP 事务外读取真实 W2 anchor，再核 APP canonical checkpoint ancestry。never-installed 必须明确发布 ordinary-only launch，不依赖 birth W2。
- APP owner-only `record_birth_launch_stage` 按 revision CAS 同时登记两份规范 launch bytes，先保持 closed；文件持久发布并读回后才可 `record_birth_launch_open`。exact replay 不产生新 revision；不同 build、generation、binding 或已安装却缺失/关闭的登记要求受控恢复，普通 initializer 不自行替换或重开。`source_application_admit()` 对登记的 runtime/worker 每次核当前 launch digest、open 状态、source/witness、birth 和 activation；写事务持锁至结束，close 等待已准入事务退出。无 launch 的已安装 runtime 拒绝。
- processor 的 claim、renew、complete 等 record job 效果必须在同一事务先调用 `record_processor_worker_admit(deployment, project, instance, capability)`；该 owner-owned SECURITY DEFINER 只授 runtime EXECUTE，先执行 source admission，再核对 OPEN/current manifest 的 processor launch digest，拒绝 center digest 和缺省 launch。它以当前 contract 的 active identity epoch 动态比较 exact worker tuple、capability、queue admission、未过期 lease 与 `fence_contract_version >= minimum_fence_contract_version`，相关 launch/manifest/contract/membership 锁持有至事务结束。不能用 runtime 原始 membership UPDATE 或启动时一次检查替代效果时检查；authority 续租也不证明 processor 存活。
- 既有记录的直接 DML、evidence/comparison 命令，以及 outbox、外部投递插入、导入和 processor 的手工 source 准入入口，也必须调用相同 launch 检查；不能依赖新版 Go 调用前缀。缺失/过期 digest、closed 登记、activation 或 manifest 漂移返回 `42501`。可能已持较晚内容锁的入口，对 launch 表和行都只做 NOWAIT 获取，竞争返回 `40001` 并重启整个事务；已取得的共享锁仍保持到事务结束，使 close 排空既有 writer。
- 独立草稿及其 checkpoint 的直接写入由表 trigger 执行相同检查，覆盖只使用旧 membership gate、从不触及 record root 的旧草稿调用者。该检查不把受限 core/recovery 的精确事务删除 scope 当作普通 writer 准入，也不授权其修改或新增草稿。
- launch digest 由已验证的新进程仅注入自己的 APP 连接，不写入角色/数据库默认值或持久环境，不注入 W2 连接。它是可信程序的启动声明，不是远程证明，也不防御主动伪造当前声明的已攻陷 runtime。旧文件和未修改的旧程序不能借默认连接配置取得当前准入。
- 已安装运行时使用独立 continuity reader；W2 的 `record_birth_continuity(bytea)` 在实际调用内要求当前 reader purpose，并拒绝具有 reserve/prepare/confirm EXECUTE 的主体。producer 缺省或运行时认证/网络不可用而 reader/source 正常时，新请求可用 ordinary，既有 certified pending 不降域；不完整配置、不安全或不可读的 credential file 是明确配置错误。reader 或 source 不可用时暂停新效果，停用后仍保留 reader 要求；source heartbeat 继续 30 秒更新、90 秒租约。
- ordinary cold upgrade 仅适用于 source-absent、birth-never-installed 的已知 predecessor；持久 intent 必须绑定原身份、目标签名状态、真实 executable/image、launch bytes、目标 source 与原网络/restart 状态。跨 C81→C82 时另绑定实际验证的 C81 前驱 manifest。外部 stop/join/isolate 和 launch close/drain 后才允许转换；文件发布遇 partial 状态继续保持 CLOSED，仅接受 exact predecessor 或 exact target。恢复必须还原原数据库网络并由受控重建后的真实应用证明读写；已提交的待重启状态不是运行验收。未绑定 BlobRoot 仅允许指定 owner/mode、只含空 `sha256` 目录且数据库无现存本地 blob 引用的 released skeleton；有内容的旧目录在任何变更前拒绝。跨 boot/物理 identity 漂移和复制身份不自动收养。
- cold preflight 在任何变更前核 `.env` 的 `COMPOSE_FILE`：必须恰好选择 `compose.yaml` 与一个已发布 proxy overlay，并 pin 所选文件；其他选择以及 wrong-checksum 或不受支持的 C81 predecessor 均拒绝。未绑定的 released skeleton 必须实际存在且精确匹配；缺失或空 BlobRoot 在 cold upgrade 拒绝，fresh 初始化合同不变。namespace marker 原子发布。
- source-enrolled stack 的 namespace one-shot 只验证已有且匹配的 binding，绝不 provision；这不增加 source adoption 或 V2 source upgrade 支持。
- cold controller 首先取得永久 controller-only lock，再取得 ordinary EX。破坏性效果前先持久化并 fsync immutable intent 和 ACTIVE disposition。普通 SH 管理者在持锁后核 disposition，ACTIVE 或已建立记录缺失、损坏时关闭准入。父子进程死亡和 flock 释放不能自动恢复 CLEAN。child 必须是固定 target image 中实际提取并核对的 static admin，绑定 Center/processor binary 与目标内嵌 source。child 以受限 UID/GID 启动，无 Docker socket 或凭据，完成身份、guard 和持久记录握手后才能执行效果。
- 每个 secret 的 commitment 保存在 root-private record，shared intent 只绑定该 record 的 nonce-bound digest；不能在 shared intent 放可供 UID10001 读取的逐项 secret verifier。
- native helper 与 controller 共享 host mount namespace；受信任 UID10002 能访问的文件仍可被 helper 访问，此方案不提供 Landlock、chroot 或独立 mount namespace，也不声称隔离同 UID 的恶意进程。整个操作信任 root、UID10002 和 root 选定的目标代码；约束来自固定目标和受保护根路径、类型/路径核验、最小 credential pipe、zero capabilities、no-new-privileges、无 Docker socket/凭据、race-free FD 关闭，以及 guard/SQL 准入。公开 cold route 的接线本身不构成端到端验收或 READY。
- DB 隔离后先确认旧 endpoint writer backend 已退出。每个 effect-capable child PostgreSQL backend 在执行前持久登记其真实身份；恢复时须在任何新数据库或文件效果前 join 已记录 child 并确认所有已登记旧 backend 和未解 pre-fence sessions 真正消失。flock、进程死亡、socket close、context cancellation 或仅取得 schema lock 均不证明外部 PostgreSQL 命令已经结算；未知结果保留 ACTIVE。完成后先结算 child/DB、读回目标、恢复网络并持久化待重启状态，受控重建和实际读写证明仍在其后。
- ordinary 管理共享单一受保护 flock domain：共享 guard 覆盖 init、namespace initialization、secret staging 和 authority，cold controller 持独占 guard；目录、anchor、owner/mode/link/ancestor 和 inode/nonce 漂移一律拒绝。G2 仍为 NOT_READY；符合条件的普通 local C90 按现行合同有限开放永久删除，其他不支持的部署保持关闭。本 ordinary workline 不包含 01–09、新 VM/source 场景或部署授权。


### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| fresh ordinary DB + absent authority state | create verified genesis/successor, converge current ACL, commit activation+rotation+pending pair, persist receipts, open matching launch, atomically heartbeat both before effects |
| active ordinary V1 DB + exact V1 state | normal initializer returns cold-upgrade-required; explicit fenced cold path must preserve genesis and perform the exact transition |
| exact V2 repeat, matching OPEN or CLOSED launch | verify committed receipt/anchor, current head and exact pair; no durable mutation or lease reset, including after unknown COMMIT resolution |
| active DB + absent/corrupt/foreign state, malformed successor or conflicting receipt | fail before application startup; zero replacement state/contract/membership mutation |
| inactive DB + valid state | use verified existing genesis and intended successor; never mint a second identity |
| partial pair, mixed flags, stale head, wrong role or invalid heartbeat wire/time | reject with zero partial membership mutation |
| authority tries table DML/projector or runtime/admin/worker/PUBLIC tries heartbeat | PostgreSQL permission denied; V2 also requires the fixed direct authority session |
| processor lacks exact OPEN processor launch, current worker tuple, queue admission, adequate fence or fresh lease | reject claim/renew/complete; hold valid admission locks through effect transaction |
| authority state changes while process runs | re-verification fails before next heartbeat; health becomes unavailable/stale |
| membership expires | Records effect-time membership admission fails closed; catalog admission alone does not prove a live lease |
| DB-only or state-only restore | unsupported split recovery; restore PostgreSQL and authority state together |
| source-enrolled + missing/foreign guard config, W2 unavailable, generation/RID mismatch, incomplete handoff or enrollment not activated | normal init/staging/heartbeat fail closed; do not infer readiness from W2 active |
| expired V1 + explicit same-RID offline continuation | exact completed enrollment and sealed predecessor may prepare and read back the CLOSED successor; ordinary enrollment or missing, partial, drifted or ambiguous evidence fails closed |
| exact same-RID dual preparation + separate activation invocation | open the same revision durably, prove isolated and restored-path dual renewal, restore only bound networking and workloads, then report `restored` |
| interrupted activation, foreign `OPEN`, wrong target, or possible writer exposure | reconcile only the matching durable intent; stop, join, isolate and drain known writers after possible exposure; unknown identity or topology fails closed |
| new guard published while old unguarded callback or endpoint may still run | no safe cutover proof; externally stop, isolate, join and prevent restart before offline enrollment |

### 5. Good / Base / Bad Cases

- Good：fresh ordinary init preserves the V1 genesis, publishes the authenticated V2 successor, commits exact activation/rotation and two pending rows, persists both receipts, opens the matching launch and admits both memberships through one V2 heartbeat before Records effects.
- Good：authority restart reverifies the same key/credential, successor, receipts and database head; exact replay preserves renewed expiry and never reruns genesis CAS. An active ordinary V1 instead requires the explicitly fenced cold path.
- Base：brief authority outage leaves existing membership usable only until its DB-bounded expiry; afterward Records transactions fail closed until verified renewal returns.
- Bad：db-init writes membership rows, derives trust only from current DB rows, accepts caller-provided witness digests, rotates to new local state over an active DB, or gives authority/privileged credentials to Center.

### 6. Tests Required

```bash
go test ./internal/center/recordauthority ./internal/center/deploy \
  ./internal/center/store/migrate ./cmd/houfeng-record-platform-admin -count=1

scripts/test-record-platform-integration.sh postgres -- \
  go test ./internal/center/deploy -run '^TestPostgresIntegrationComposeInitialize$|^TestPostgresIntegrationSourceMaintenanceInterlock$' -count=1 -v

HOUFENG_RECORD_PLATFORM_POSTGRES_IMAGE=postgres:16.12 \
  scripts/test-record-platform-integration.sh pg16-catalog -- \
  go test ./internal/center/store/migrate -run '^TestPostgresIntegrationAppACLCurrent/ordinary_membership' -count=1 -v
```

- Unit tests cover authentic captured V1, read-only Preview, deterministic successor/rotation, malformed-present successor refusal, unchanged genesis, receipt verification and closed V1/V2 heartbeat codecs.
- Current-ACL and strict PostgreSQL 16 tests independently check exact function identities, owner/search path/PUBLIC revocation, runtime-only processor EXECUTE and no raw table/projector privilege expansion. They exercise fresh and supported C80→C81, exact pending/active replay with OPEN/CLOSED launch, unexpired V1 center, atomic pair renewal, source/birth/role/stale/mixed rejection, rollback and competing locks. Existing source-enrolled direct signed heartbeat closure regression remains required.
- Processor consumer tests exercise real claim, renewal and completion with current worker identity, higher-than-minimum fence, stale epoch/queue/lease and launch refusal; changing or expiring a lease must not allow a partial effect. PostgreSQL evidence is distinct from actual Compose/Docker acceptance.
- Source V1 到期续接使用真实隔离 Compose、独立 APP/W2 和固定 Houfeng 镜像，验证自然到期的原请求仍拒绝、显式续接仅到 `prepared_closed`、错误 RID/凭据/部分登记及镜像或发布漂移拒绝，并在数据库 staging 提交和第一份 launch 文件替换后各中断一次。重放保持原 seal、正常运行时门和旧租约，最终同一 revision 不重复写入。
- C84 双成员验收分别核对 C83 已准备的真实同构前驱、APP-only 迁移与 CLOSED 双 pending 精确重放，以及另行授权的隔离 OPEN 后真实受限 authority 双续租和两个效果准入。保留 W2/source 代次和 C83 seal；拒绝旧 V1、普通跨 source、未开放、单边或过期成员。普通支持的迁移边与 PG16 ACL/manifest 检查另作回归。
- 显式开放与复服使用独立 APP/W2 和真实 Compose 服务，验证 OPEN 提交、部分接网及启动 writer 后各中断时的同 RID 重放，并拒绝外来网络、错误镜像/W2 和非有效双续租。以真实 Center 认证读写、processor 领取/续约/完成附件任务与永久删除 HTTP 仍关闭作为隔离验收，不用进程健康或 SQL 探针代替业务效果。
- source recipe fixture 的 Go 测试覆盖原 override 精确字节、长短格式派生与错误输入拒绝。离线渲染使用 `HOUFENG_TEST_COMPOSE_BINARY` 指向 standalone Compose 并运行 `TestSourceActivationWorkerRenderedFixture`。以 Compose 2.24.3 运行 `compose.proxy-network.yaml` 子项，以支持已发布端口 `name` 字段的 Compose 运行 `compose.proxy-host.yaml` 子项。夹具在独立目录读回服务、环境与挂载并重复计算 hash，无需 Docker daemon。实际 source activation 单独验收。
- Real isolated Compose acceptance separately proves authentic supported predecessor migration and actual two-build cold stop/replace/network restoration/restart with old content read and new write on an already admitted same-physical namespace. Exercise crash recovery and verify permanent-delete HTTP against the tested deployment's admission contract. Historical closed configurations must still reject issuance. Eligible ordinary local C90 deployments require separate verification of authorized issuance. A local fixture, release or successful migration alone is not deployment or G2 readiness evidence.
- 历史 cold acceptance 在 owned nested Docker host 运行，当时 permanent-delete HTTP CLOSED，候选未部署到实际宿主。arm64 只有 cross-build，lost-commit 和 pre-lock backend 只有 component coverage。G2 NOT_READY，修复合同本身不代替相应回归证据。

### 7. Wrong vs Correct

```sql
-- Wrong: db-init fabricates authority rows or grants runtime a writer.
insert into public.deployment_membership (...) values (...);
grant update on public.deployment_membership to houfeng_runtime;

-- Correct: the direct authority renews both V2 members atomically.
select public.record_platform_compose_membership_heartbeat_v2($1::bytea);
```

```go
// Wrong: trust caller digests or DB rows alone.
command := recordplatform.ContractActivationProjectionCommandV1{ActivationBundleDigest: callerDigest}

// Correct: LoadComposeState verifies the complete external ledger and returns
// the already-derived command capability used by the existing projector.
state, err := recordauthority.LoadComposeState(root)
command := state.ActivationCommand
```

---

# 候风项目开发入口

本文件是 Houfeng 的项目权威入口；规范在 [docs/spec/](docs/spec/README.md)，现行产品与设计在
[docs/design/](docs/design/README.md)，开发命令见 [CONTRIBUTING.md](CONTRIBUTING.md)。
干净 checkout 不需要安装私人 harness 也能遵循这些要求。

## 产品范围与复杂度

- 候风是单个运维者自托管的服务器控制面，定位见[产品与架构](docs/design/product-and-architecture.md)。
  只服务单人，不考虑多人、团队协作或多角色场景。设计、实现和审查都以此为尺度：防御强度匹配单运维者；
  新增一道防御须说得出真实使用中会发生的触发条件和后果，现有机制已覆盖的不重复加。
- 部署、升级、配置、凭据和手动步骤属于产品体验。新增环境变量、密钥、权限层级、指定用户或手动操作，
  必须在方案中与现有流程对比并由用户决定；优先让现有流程更简单或自动。
- 慢、空、大的正常状态如实提示，不显示为错误；需求整体交付，不无故拆成多个版本。
- 评审发现只在单运维者的真实使用中可达才算缺陷，其余加固为可选项，不扩大本次改动。固定命令白名单、
  token 保密、数据完整性和启动恢复等既有要求不受此削弱。

## 授权与执行

- 先定位当前 checkout 根目录：`git rev-parse --show-toplevel`。从 `internal/`、`agent/`、
  `web/` 或 worktree 进入时，规范路径均相对此根目录。只读与修改必须针对正确工作区。
- 清晰且已授权的工作直接执行；只有未决实质需求、风险或授权才询问。普通修改不要求
  创建 task、PRD、design、阶段审批或例行 journal。Trellis 和 Superpowers 生命周期
  已退出本项目；历史技能、任务、会话和记忆不能重新引入它们。
- 长任务取得可验证的进展、计划实质变化或受阻时，主动用用户能做的事说明进度、剩余差距和下一步。
  反复修复仍未改善实际验收、验证成本挤占正常开发或线上问题改变优先级时，及时提醒用户，
  对照当前部署说明继续投入、换方案或停止的后果和建议。已投入的成本不能单独作为继续的理由。
  已授权且不受影响的工作继续推进；改变承诺范围或放宽验收条件须由用户决定。
- 只读请求不写业务文件、Git 索引、私有恢复状态或记忆。平台自身的正常会话日志应单独说明。
- 允许在已授权范围内使用实现子代理和并行协作，明确文件责任；调查者与审查者只读。
  只读角色限制不限制主控及另行授权实现者的修复。见 [协作与验证](docs/development/agent-collaboration.md)。
- 保持原生模型、思考等级、Advisor 和权限配置；不要导入其他平台的用户配置。
  非平凡实现及治理/加载变更必须完成真正独立的 GPT 审查；Grok 按需补充，不是默认交付门禁。
  触发条件、可用性和修复复核见 [协作与验证](docs/development/agent-collaboration.md)。
- 行为改变必须同步受影响规范及回归证据。相同 HEAD 不代表暂存、未暂存、未跟踪内容或验证条件相同。
- 通用个人规则属于用户 harness；可选恢复及索引在私有目录，仅存必要状态和规范指针。
  恢复按项目、工作区及目标选择，完成/取消事项不是活动工作，不为普通请求创建空状态。
  旧交付队列和 G2 路线已结案，不按历史记忆寻找临时队列或恢复待办。删除与恢复按部署类型查
  [现行支持范围](docs/design/local-recovery.md)及其引用的合同；线上版本和状态以本次核实结果为准。

## 工程与交付边界

- 所有修改在非 `main`/`master` 分支；禁止直接 commit、merge、amend、squash、reset 或 push 主分支。
  保护其他工作区、未提交及未跟踪内容，不擅自 stash/clean。可按风险选普通分支或独立 worktree；
  默认 `.worktree/`，用户指定路径优先。worktree 不隔离用户配置、记忆、数据库及共享 Git 配置。
- 修改前运行 `sh scripts/setup-git-hooks.sh`，保留 `.githooks/` 安全保护，不绕过 hooks。
  提交前与推送前核对实际候选、规范同步、独立审查及适用检查，见 [分支与交付](docs/development/branch-workflow-governance.md)。
- PR 交付包含持续监控 required CI，失败在同一分支修复。合并、发布、部署分别受用户授权约束；
  有合并授权也必须等 required CI 通过。适用时跟进 main CI、Release Please、镜像和签名发行资产。
  文档/流程变更不要求发布；绿色 release PR 本身不是发布授权。
- 本地测试、CI、签名发行物、真实安装及生产验收是不同证据层。不得用前者宣称后者通过。
  不擅自改变生产；遵循 [部署文档](docs/deploy/local-and-systemd.md) 和相关 [运维文档](docs/README.md)。

## 按范围阅读与验证

| 范围 | 权威与入口 |
| --- | --- |
| Go center、agent、PostgreSQL | [后端规范](docs/spec/backend/README.md)，根目录 `make verify-go` |
| React SPA | [Web 规范](docs/spec/web/README.md)，根目录 `make verify-web` |
| 跨层、分支、协作 | [通用指南](docs/development/README.md)，根目录 `make verify` |
| 产品、架构与 UI | [现行设计](docs/design/README.md)；历史版本通过 Git 追溯 |

后端 Go module 在仓库根，**没有 `backend/` 工作目录**。Makefile 和 `scripts/` 命令在根运行；
子目录可用 `make -C "$(git rev-parse --show-toplevel)" <target>`。工具链来自 `go.mod`、`.node-version`
和 `web/package.json`。前端保持暗色优先、中文为主，真实浏览器验收不能由 build 替代。

VPS 是业务状态主体，Subscription 是账单事实，MonitoringInstance 是运行观测；维护不等于健康。
保持 outbound thin-agent、固定命令白名单、token 保密、回填不追发通知和 Records 权限/证据边界。
部署、数据库及附件/authority 协调恢复要求以相关后端规范和当前部署文档为准。

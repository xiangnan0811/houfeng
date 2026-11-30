# 状态与数据

> **项目依据**：通用工程约定见 [规范入口](/docs/spec/README.md)，领域行为见 [领域合同](/docs/spec/contracts/README.md)，产品理由见 [设计](/docs/design/README.md)。

---

## Overview

候风前端**当前没有引入任何第三方状态管理库**（无 Redux / Zustand / Jotai / Recoil / React Query / SWR）。`web/package.json` `dependencies` 现为 React/router 加上 Records 的 route-lazy Markdown 栈（`react-markdown`/`remark-gfm`/`rehype-sanitize`、`diff`）。源文编辑器是 textarea；CodeMirror 因 CSP `style-src 'self'` 不可用。整体策略：

- **数据获取**集中在 `web/src/lib/`：`apiRequest.ts` 拥有 transport/error/401/JSON/query primitives，`api.ts` 拥有启动路径与通用业务 endpoint façade；只有在 production bundle 证据要求保持 route-lazy 边界时，才使用同目录的 domain façade（当前为 `observabilityApi.ts`，以及只被 lazy record routes 消费的 `recordsApi.ts`）。`auth-client.ts` 复用同一 transport，返回类型从 `types.ts` 引用。
- **本地组件状态**使用 React 内建 hooks（主用 `useState` + `useEffect`，少量 `useRef`；当前未发现 `useReducer`）。
- **跨组件 / 跨页状态**由三个 React Context 承担：根级 `AuthProvider`、`ThemeProvider`，以及 authenticated `AppShell` 内按 `user.user_id` 隔离的 `VPSWriteRegistryProvider`。后者只保存 VPS write owner/attempt metadata，不缓存服务端业务列表或原始表单正文。
- **URL 状态**走 `react-router-dom@7` 的路由参数（`useParams`、`useNavigate`），不另起 store。

> **未来留余地**：如果出现需要全局缓存的服务端状态（请求去重、stale-while-revalidate、跨页共享列表）或复杂客户端状态（多步表单、协作 / 撤销），可以考虑引入 React Query / Zustand。**当前不引入**——任何引入需要独立技术决策。

---

## 数据获取（`web/src/lib/`）

### API client

- **业务 `/api/*` 调用一律由 `web/src/lib/` 下的 façade 暴露**。默认 owner 是 `api.ts`；只有全部 production consumer 都位于 lazy route、且 fresh build 证明入口预算需要隔离时，才按领域拆出 façade。当前 `observabilityApi.ts` 拥有 observability helpers；`recordsApi.ts` 拥有 Records/draft/permanent-deletion transport，只允许被 `/records/new`、`/records/:recordId` 及其 edit/revision lazy pages 和同目录 draft controller 消费，不得进入 AppShell / `api.ts` / eager router graph。`accessApi.ts` 拥有用户与权限管理目录和 `GET /api/record-access-groups/mine`，只被 lazy 设置页和记录编辑器消费，不进入 eager graph，也不 import `recordsApi.ts`。业务函数使用动词 + 资源命名并返回 `Promise<T>`，T 来自 `lib/types.ts`。
- **transport 唯一 owner 是 `web/src/lib/apiRequest.ts`**：默认 `credentials: 'include'`、`Accept: application/json`、`cache: 'no-store'`；401 触发共享 unauthorized handler 并抛 `ApiError(401)`；非 2xx 默认只从 `error/message` 生成 legacy `status/message`，领域 façade 可通过显式 `ApiErrorDecoder` seam追加 allowlisted metadata。lazy `recordsApi.ts` 静态组合 `apiError.ts` decoder，生成 `code/field_errors/recovery`。lazy `accessApi.ts` 也组合该 decoder，但只借用 `code/field_errors` 再映射成固定中文，不把原始错误或密码回显到页面。两者都不把 decoder 带入 eager graph。`apiRequest.ts` 同时拥有 `withQuery`；`api.ts` 只为兼容现有调用 re-export transport/query primitives。domain façade 复用这些 primitives，不得复制 fetch wrapper。
- **`/api/auth/*` 走 `web/src/lib/auth-client.ts`**，并复用 `apiRequest.ts` 的 primitives 与 401 hook。不要新增第二套 fetch 包装。
- **登录确认不是身份**：`POST /api/auth/login` 只确认会话（响应仅保证 `user_id`），`login()` 必须随后读取 `GET /api/auth/me` 并只发布完整身份；`/me` 返回 401、非认证错误或不完整身份时，先尽力调用 logout 撤销刚建立的会话，再把错误交给登录页，不得以空用户名/角色进入受保护路由。
- **运行能力由身份接口统一发现**：`GET /api/auth/me` 必须返回 `runtime_capabilities: {records:boolean, comparison:boolean, portability:boolean}`，取自 bootstrap 注册路由的同一组有效开关；后两项必须与 records 相与，不读取另一套环境变量。同一份身份还必须返回独立的 `management_capabilities: {access:boolean}`。`access` 缺失或不是布尔值与运行能力读取失败相同，固定文案“能力读取失败”，不得默认允许，也不得从 `role === 'admin'` 推断。`access: false` 仍是完整就绪会话。管理开关不改变三项运行能力的含义：`records=false` 时比较和导入导出仍然关闭，但已经为 true 的 `access` 保持 true。首次读取期间不默认启用。已有会话重新读取遇非 401 错误时保留上次已验证身份，状态为错误，页面只显示固定文案“能力读取失败”与重试，不转发底层异常，也不误报已退出或权限撤销；在刷新成功前不进入业务子树。只有完整身份、三项布尔运行能力和布尔 `access` 都验证后才能进入业务子树。
- `/me` 会话不存在、过期或用户不存在返回 401；身份依赖故障返回脱敏 503，不清除会话 cookie，也不返回底层错误内容。
- `If-Match` 乐观锁仍由业务 façade 的 `patchJSONBody(path, body, { ifMatch })` 表达，传入上一次拿到的 `updated_at`；transport seam 不改变 method/header/body/wire shape。
- **不要在 page / component 里直接 `fetch()`**。业务请求必须进入 `web/src/lib/` façade 再由 page / component 调用；`MonitoringPage` 的历史直连 `fetch('/api/monitoring-instances')` 已偿还为 `createMonitoringInstance` API helper，新代码不要恢复这条路径。

### 类型对齐

- 与 center 响应 / 请求体一一对应的类型集中在 `web/src/lib/types.ts`：`MonitoringInstanceRecord`、`TargetRecord`、`ProbeItemRecord`、`StateChangeEventRecord`、`DashboardOverview`、`SettingsRecord` 等；命名遵循 `<Aggregate>Record`（响应行）/ `<Aggregate>Input` / `<Aggregate>Override` 后缀。
- 字段名**完全镜像 center JSON**（snake_case，如 `monitoring_instance_id` / `current_health_status` / `last_heartbeat_at`）。**不要在前端再驼峰化一遍**——保持 grep 友好，便于和 Go 侧 `internal/center/http/handlers/*` 对齐。
- 中文枚举（如 `IncidentSeverity = '正常' | '关注' | '告警' | '严重'`、`OnboardingPhase` 等）来自 center，前端原样保留中文字面量；展示标签通过 `STATE_CHANGE_EVENT_TYPE_LABELS` (`web/src/lib/types.ts:202-221`) 这种 const map 二次映射，**不要散落到组件文件**。
- **当前类型是手写**，与 Go contract 没有自动生成机制。新增字段时按以下顺序：1) center handler / contract 改完；2) 在 `lib/types.ts` 加字段（保持 snake_case、保持可选性与后端一致）；3) 在 owning `lib/*Api.ts` façade 引用；4) page / component 消费。

### Scenario: route-lazy API façade 与 bundle 边界

#### 1. Scope / Trigger

- Trigger: 新增只被 lazy route 使用的 API helper、`bundle:check` 报告 entry JS 回退，或准备把 endpoint 从 `api.ts` 移到 domain façade。
- 目标：保持业务请求、认证和错误边界统一，同时避免单体 `api.ts` 把 route-private endpoint 实现强制打进入口 chunk。

#### 2. Signatures

- Transport: `apiRequest.ts` 的 `requestJSON/requestEmpty/postJSON/postJSONBody`。
- Query/error: `apiRequest.ts` 的 `withQuery(path, filter)`、`ApiError<TRecovery = unknown>` 与可选 `ApiErrorDecoder` seam；`apiError.ts` 是 Records allowlist decoder；`api.ts` 保留兼容 re-export。
- Shared/eager façade: `api.ts`；lazy observability façade: `observabilityApi.ts`；lazy-only Records transport: `recordsApi.ts`。
- `observabilityApi.ts` exports: `listEvents`、`listIncidents`、`listHistoricalIncidents`、`listCommandAudits`。
- `recordsApi.ts` exports: record list/read/revision/lifecycle、draft CRUD（含 cursor 分页）、`searchRecords`、permanent-delete preview/execute/status helpers、`resolveComparisonCandidates` / `evaluateFixedComparison` / `saveComparisonRecord` / `saveComparisonRevision`；canonical DTO 位于 `types.ts`。`/records/compare` 与三个入口可静态导入该 façade，仍不得进入 AppShell。

#### 3. Contracts

- domain façade 必须位于 `web/src/lib/`，只组合 `apiRequest.ts` primitives/query helper 和 `types.ts` type-only imports；需要领域 recovery metadata 时可静态组合一个纯 allowlist decoder，并通过 transport 的 `ApiErrorDecoder` seam 注入。既有 façade 可经 `api.ts` compatibility re-export 逐步迁移，但新 façade 不得反向依赖 eager `api.ts`。不得拥有第二套 `fetch`、401 hook、response reader、credentials 默认值或绕过 decoder seam 的错误路径。
- **设计决策**：domain-only decoder 不得从 shared eager transport 动态导入；即使 decoder 实现位于 async chunk，dynamic-import loader 与 hashed chunk name 仍会进入 entry。由 lazy façade 静态拥有 decoder、再显式注入 shared transport，才能让当前无 consumer 的整个领域 transport 从 production graph 消失，并避免依赖 hash 压缩波动碰 bundle ratchet。
- `withQuery` 按对象插入顺序编码；string 先 trim，省略空 string、`null`、`undefined` 和 `false`，保留 `true`、数字与 `0`。移动 owner 或新增 façade 不得改变该规则。
- `ApiError` 始终保留 `status/message`；默认 transport 不把业务 metadata带入 eager path。显式 decoder 中 `code` 只接受 string，`field_errors` 只复制 string `field/message` 项，`recovery` 默认类型为 `unknown`，领域消费者需要时使用对应 DTO 泛型/收窄。未知 JSON 顶层字段不得通过对象 spread 进入错误实例。
- 只有所有 production consumer 都位于 lazy route 时才允许拆分。AppShell、auth、router bootstrap 等启动路径使用的 helper 留在 `api.ts`，不能为了数字好看制造首屏 waterfall。
- helper 移动不得改变 method、path、query 顺序/省略规则、body 或 response 解包；原有 API/page tests 必须继续覆盖 wire shape。
- 每次拆分先 fresh production build，再运行 `bundle:check`。数值预算依 [质量规范](quality-guidelines.md) 的 advisory 策略报告；不得以 warning 放宽 lazy ownership、CSP 或错误隔离合同。Records MarkdownPreview 使用 route-lazy Markdown 栈；编辑器保持 textarea，CodeMirror 的 inline style 与 CSP 不兼容。
- page/component 只能 import façade，禁止直接 import `apiRequest.ts` 或调用 `fetch`。

#### 4. Validation & Error Matrix

| Condition | Expected behavior |
| --- | --- |
| route-private helper 加入 eager façade | 检查 lazy ownership 和构建图；数值超限按 advisory 报告，不能掩盖架构回退 |
| helper 仍被 AppShell/启动路径使用 | 保留在 `api.ts`，不引入启动期动态请求 |
| domain façade 复制 fetch/response reader 或绕过 decoder seam | review/source gate 阻断，改为复用 transport primitive与显式 decoder |
| `api.ts`/AppShell/TopBar/Sidebar/eager router graph **静态**导入 `recordsApi.ts` | AST contract 阻断；production consumer 必须停在 lazy record route / shared record workspace chunk，不得进入 entry |
| AppShell 需要 records 数据（global search） | 只允许 `import()` 动态到达，且必须经 `pages/records/globalRecordSearch.ts` 这类领域模块，不得在 shell 里静态 import transport |
| entry 降低但 max async 超数值预算 | 报告 advisory warning 并评估原因；结构、lazy/CSP 合同仍必须通过 |

#### 5. Good/Base/Bad Cases

- Good: command audit、events 与 incident helper 进入 `observabilityApi.ts`，三个既有 lazy detail/events route 和新 audit route 共享一个小 async chunk，entry 与 max async 均通过。
- Good: `recordsApi.ts` 直接 type-import canonical DTO、复用 `apiRequest.ts` 并显式组合 `apiError.ts`；Records lazy record routes 可把它放进 shared async `RecordWorkspace` chunk，但 entry 仍不得包含该模块。synthetic lazy consumer 继续证明 dynamic-only 边界。
- Base: 同时被 AppShell 和 DashboardPage 使用的 `getDashboard` 留在 `api.ts`。
- Bad: 页面为了懒加载直接 `fetch('/api/command-audits')`，复制 credentials/error 处理。
- Bad: 从 `api.ts` re-export `recordsApi.ts` helpers，导致无页面的 transport 先进入 eager graph。
- Bad: 把所有 endpoint 机械拆成几十个文件，却没有 consumer/bundle 证据。

#### 6. Tests Required

- API wire tests继续断言 default、filters、cursor、incident/event query 与错误 transport 行为。
- `apiRequest.test.ts` 断言 query normalization、JSON body init、legacy status/message 默认路径，以及显式 decoder 的 allowlisted structured error / unknown recovery。
- `recordsApi.test.ts` 固定所有 Records URLs/methods、cursor/query、新/已有记录草稿 routing body、exact `If-Match`、普通/deletion idempotency header、body allowlist、comparison-candidates / comparisons / comparison-save 路径，以及 404/409/503 shape。
- `recordsTransportArchitectureContract.test.ts` 使用 TypeScript AST 和静态依赖图固定唯一 runtime dependencies `apiRequest.ts|apiError.ts`，禁止 raw fetch/UI/import drift 与 eager Records edge；negative fixture 必须证明可捕获 direct re-export 和 transitive import。
- `bundleBudgetContract.test.ts` 必须 fresh-build当前真实 app，证明 `recordsApi.ts` 已被 lazy record routes 消费且 `isEntry=false`；`apiError.ts` 同样不得进入 entry。另用 synthetic dynamic import 证明单独 lazy consumer 仍把两者放在同一个 dynamic chunk。
- 受影响 page tests继续覆盖 loading/error/data 与请求 inventory。
- `NODE_ENV=production npm --prefix web run build` 后运行 `npm --prefix web run bundle:check`，记录 entry/max async 实测值。

#### 7. Wrong vs Correct

```ts
// 错误：route-private helper 进入 eager façade，且通过抬预算掩盖入口增长。
// api.ts
export function listCommandAudits(...) { ... }
```

```ts
// 正确：新的 lazy domain façade直接复用唯一 transport/query owner并显式注入领域 decoder。
// recordsApi.ts
import allowlistedApiError from './apiError'
import { requestJSON as transportRequestJSON, withQuery } from './apiRequest'
import type { RecordListFilter, RecordListResponse } from './types'
function requestJSON<T>(path: string, init?: RequestInit) {
  return transportRequestJSON<T>(path, init, allowlistedApiError)
}
export function listRecords(filter?: RecordListFilter) {
  return requestJSON<RecordListResponse>(withQuery('/api/records', filter ? {
    q: filter.q,
    lifecycle: filter.lifecycle,
    cursor: filter.cursor,
  } : undefined))
}
```


### 数据格式化

- **所有面向用户的展示格式化都集中在 `web/src/lib/format.ts`**：时间 (`formatDateTime`)、百分比 (`formatPercent`)、数值 (`formatNumber`)、字节 (`formatBytes` / `formatBytesPerSecond`)、延迟 (`formatLatency`)、运行时长 (`formatUptime`)、标签拼接 (`formatLabelList`)。
- 缺失值统一返回 `'—'`（`format.ts` 内多处约定），日期缺失返回 `'尚无'`。
- **不要在组件文件里手写 `Intl.DateTimeFormat` / `toFixed`**；如果需要新格式化，加到 `format.ts` + 在 `format.test.ts` 增用例。

---

## Page 内数据流：loading / error / empty 三态


标准模式（参考 `web/src/pages/EventsPage.tsx:63-108`）：

1. 页面用 `useState` 维护一个 state object，至少含 `loading: boolean`、`error: string | null`、`data` 字段。

   ```ts
   type State = {
     loading: boolean
     error: string | null
     events: Awaited<ReturnType<typeof listEvents>>
   }
   ```

2. `useEffect` 内拉取，**必须用 `cancelled` 旗标防止 unmount 后写 state**：

   ```ts
   useEffect(() => {
     let cancelled = false
     listEvents(query)
       .then((events) => { if (!cancelled) setState({ loading: false, error: null, events }) })
       .catch((error: unknown) => {
         if (cancelled) return
         const message = error instanceof ApiError ? error.message : '加载事件失败'
         setState({ loading: false, error: message, events: [] })
       })
     return () => { cancelled = true }
   }, [appliedFilters])
   ```

3. **错误判定优先 `instanceof ApiError`**，能拿到带 `status` 的结构化错误；其他错误降级为中文兜底文案。
4. 渲染分支：先 `state.loading` → loading 文案；再 `state.error` → 错误面板（用 `page-panel` 样式）；最后正常渲染。
5. **页面判定业务空态，展示骨架复用 `PageState`**：用 `kind="empty"`，需要空态装饰和 CTA 时使用 `surface="empty"`，通过 `description` / `action` 传入页面语义；不要在各 page 重复手写空态结构。

> 该模式**当前由各 page 手抄**，未抽公共 hook。等到 ≥ 5 个 page 重复且能稳定下来时，再考虑提取 `useResource(loader, deps)`——目前不抽。

---

## 本地组件状态

- **`useState` 是默认选择**。同一 page 内多块独立 state 倾向于多个 `useState`，不强行合并（参考 `web/src/pages/MonitoringPage.tsx:144-163` 内 ~14 个 `useState`，各自语义清晰）。
- **`useRef` 用于不触发 render 的可变值**（DOM 引用、focus 还原 token、回调最新值）。典型例子：`web/src/pages/MonitoringPage.tsx:162-163` 的 `actionButtonRefs` / `pendingFocusRestoreRef`。
- **`useReducer` 当前未使用**。如某个 page 状态机分支 ≥ 4 个动作 + state 之间相互依赖，可以考虑引入；目前的页面用多个 `useState` + 描述性的 update 函数已经够。
- **派生状态不要存 state**：能用 `monitoringInstances.filter(isBindingConflictMonitoringInstance)` 现算的就别 `useEffect` 同步进 state（参考 `MonitoringPage.tsx`）。
- **丢弃 draft 必须同步重置依赖该 draft 的派生 UI state**。如果表单草稿会驱动可见集合、展开项、选中项或 pending target，`不保存` / 取消 / Esc / overlay 关闭不能只把 `form` 重置为已保存值，还要把这些派生 state 重建或裁剪到已保存数据范围。否则用户选择丢弃后，页面会继续显示未保存的通道、分组或展开面板。

```tsx
// 错误：只重置 form，activeChannels 仍保留未保存新增的 Telegram。
setState((current) => ({ ...current, form: buildFormState(settings) }))

// 正确：用已保存 settings 重建 form，并同步重置由 form/settings 派生的可见集合。
const resetForm = buildFormState(settings)
const resetChannels = deriveActiveChannels(settings, resetForm)
setState((current) => ({ ...current, form: resetForm }))
setActiveChannels(resetChannels)
setExpandedChannels((prev) => new Set(Array.from(prev).filter((channel) => resetChannels.has(channel))))
```

---

## 跨组件 / 跨页状态

当前有四条 Context：

| Context | 文件 | 提供值 | 消费方式 |
|---------|------|--------|----------|
| Auth | `web/src/lib/auth-context.tsx` | `{ user, loading, status, error, login, logout, refresh, retry }` | `useAuth()`，必须在 `<AuthProvider>` 内调用，否则抛错；能力未知不能默认启用 |
| Theme | `web/src/lib/theme-context.tsx` | `{ preset, mode, setPreset, setMode }` | `useTheme()`（必须在 Provider 内）/ `useThemeOptional()`（测试便利） |
| VPS write registry | `web/src/lib/vpsWriteRegistry-context.tsx` | user-scoped `VPSWriteOwnerStore` | `useVPSWriteRegistry()`；direct page/component tests 可使用 optional hook + injected/local fallback |
| Dashboard summary | `web/src/lib/dashboardSummary-context.tsx`（状态与读取在 `web/src/lib/dashboardSummary.ts`） | `{ summary, loadedAt, retryOverview }`（`DashboardSummarySource`） | `useDashboardSummaryOptional()`；`AuthenticatedAppShell` 调用 `useDashboardSummarySource(user.user_id)` 后经 Provider 下发，与顶栏 `SyncStatus` 共享唯一 `/api/dashboard` 流，避免 `/` 双重轮询 |

Auth/Theme 在 `web/src/main.tsx` 根链挂载；Dashboard summary 与 VPS registry 在 `AuthenticatedAppShell key={user.user_id}` 内包住受保护内容，保证跨受保护路由延续、用户切换销毁；独立渲染 `<DashboardPage />` 的组件测试在无 Provider 时回退到本地 `useVisibleRefresh`。`DashboardSummaryState`、`INITIAL_DASHBOARD_SUMMARY` 与读取 hook 归 `lib/dashboardSummary.ts`；`app/layout/shellSummaryModel.ts` 只把它投影为顶栏五态与 nav 计数。依赖方向固定为 `app → pages → lib`：`lib` 与 `pages` 不得 import `app/layout/*`。

会话外壳状态同样归 app 层而不是各入口自管：

- `RequireAuth` 在会话读取（`loading` 或 `status === 'loading'`）期间渲染可见的 `PageState` loading（“正在确认登录状态…”），不挂 AppShell，也不启动任何 lazy 页面模块；读取失败为可重试 `CapabilityReadError`，确认匿名才跳 `/login`。
- 侧栏用户菜单与顶栏账户菜单共用 `AuthenticatedAppShell` 的同一个退出命令：菜单命令先把焦点交回各自触发按钮再关闭；请求期间显示“正在退出登录…”并忽略重复触发；`logout()` 拒绝时会话保持，主内容顶部以 `role="alert"` 显示失败原因与“重试退出”，焦点若已落到 body 则还给发起处。成功时身份清空，外壳随之卸载。

**新增第五个 Context 的判断标准**：

1. 数据真的需要被树形多个子树消费（如多 page、多 layout 子树）。
2. 不是纯服务端数据缓存（那种应在引入 React Query 之类时再统一）。
3. 写入路径有限且语义清晰（如全局开关、当前组织 ID）。

满足后落到 `web/src/lib/<name>-context.tsx`，导出 `<Name>Provider` + `use<Name>`；按真实生命周期显式挂在根 Provider 链或 authenticated AppShell，禁止在会被业务 route/gate 重挂载的 page 内偷偷挂。

---

## 数据拉取时机（实读约束）

- 当前 page 数据拉取以 **mount 时拉一次** + **用户操作触发重拉** 为主。`useEffect` 触发条件主要是 page 入参（`useParams` 拿到的 `monitoringInstanceId` / `targetId`）或筛选条件（如 `EventsPage` 的 `appliedFilters`）。`AuthenticatedAppShell` 内的 `GET /api/dashboard`（通过 `DashboardSummaryProvider` 复用给 `SyncStatus` 与 `/`）以及观测列表页的 `useVisibleRefresh` 是明确例外：页面可见时按 30 秒间隔与可见/focus 唤醒刷新并做 in-flight 去重，页面隐藏时暂停计时并取消非必要唤醒。

- **没有跨 page 的请求缓存**：从 `/monitoring` 进 `/monitoring/:id` 会再发一次 `getMonitoringInstance`。当前体量可以接受；如果未来要去抖 / 缓存，再考虑 React Query。

---

## 反模式

> 这些是当前代码已经回避（或承认偿还）的写法，**新代码不要做**。

- ❌ **page / component 里直接 `fetch()`**：业务请求必须走 `web/src/lib/` 的 owning façade，认证请求走 `web/src/lib/auth-client.ts`。
- ❌ **手抄后端字段名 / 自己拼 URL 格式化**：从 `lib/types.ts` import 类型 + 在 owning façade 复用 `api.ts` 的 `withQuery` 模式构造查询参数。
- ❌ **驼峰化后端字段**：保持 snake_case（`monitoring_instance_id`、`current_health_status`），便于和 center 端 grep 对齐。
- ❌ **跨 page 共享 mutable 全局变量**：不要用模块级 `let` / Map 缓存业务数据或 plaintext token；监控实例安装命令只从 center 生成并在当前 onboarding page 状态中展示。
- ❌ **绕过 ApiError 直接 throw 字符串**：`lib/api.ts` 已统一错 `ApiError(status, message)`，page 用 `instanceof ApiError` 判别后挑 `.message` 展示。
- ❌ **在 `useEffect` 里写 state 不带 `cancelled` 旗标**：StrictMode 下 effect 会触发两次，不防护会出现 setState on unmounted。
- ❌ **把派生数据存 `useState`**：能现算就不要二次同步。
- ❌ **预先引入 React Query / Zustand / Redux**：当前没有任何 page 真的需要它们；引入新依赖需独立技术决策。
- ❌ **在 component / page 写 inline `Intl.*` / `toFixed`**：交给 `lib/format.ts`。

---

## 当前约定与已知 gap

> 用于后续代码评审；若形成可复用规则，更新 `docs/spec/` 或 `docs/design/`。

1. **认证请求与业务请求共享 `apiRequest.ts` 的 transport primitives、`withQuery` 和 401 hook**；`api.ts` 拥有 eager/shared endpoint façade与兼容 re-export，bundle-evidenced domain façade只做 endpoint/显式 decoder 组合，新代码不要再加第二套 fetch 包装。
2. **类型与 Go contract 全靠手维护**——没有 codegen。前后端字段如有漂移，依赖测试 + 运行期 `unknown` 解析报错暴露。
3. **当前没有任何状态库 / 数据缓存层**：本 spec 把"暂不引入"作为现行约束；引入新依赖需有实际需求和独立技术决策。

---

## Examples

仓库内"数据获取写得好"的真实参考点：

- **标准 page 数据流（loading / error / data 三态 + cancelled 旗标）**：`web/src/pages/EventsPage.tsx`，配合 `web/src/lib/observabilityApi.ts` 的 `listEvents(filter)`。
- **乐观锁更新**：`web/src/pages/MonitoringPage.tsx:283-325` 的 `handleSaveLabels` → `updateMonitoringInstanceMetadata(monitoringInstanceId, input, { expectedUpdatedAt })`，其内部由 `web/src/lib/api.ts:145-153` 走 `If-Match` 头实现。
- **Provider + Hook 配对**：`web/src/lib/auth-context.tsx`（`AuthProvider` 内 `useEffect` 挂 401 钩子；`useAuth()` 暴露身份、能力读取状态与重试，`useCapabilityFlags()` 只在就绪后返回有效能力）。
- **类型驱动的 API 函数集**：`web/src/lib/api.ts` / `observabilityApi.ts` 从 `./types` 引入领域类型并复用唯一 transport/query primitives；transport 分支由 `apiRequest.test.ts` 的 >=90% branch ratchet 保护。


## 领域状态合同

页面行为请按 [领域合同索引](../contracts/README.md) 选择；VPS 写入归属见 [异步所有权](../contracts/assets-async-ownership.md)，订阅请求协议见 [订阅合同](../contracts/subscriptions.md)。

## 不存在页面与诊断呈现

- 受保护路由的未知地址保留完整 pathname、query 与 hash，显示中立“没有这一页”，不重定向工作台，也不复用模块加载失败的错误语义。提供工作台链接和返回按钮；只有 Router 站内历史索引大于零才后退，否则替换到工作台。
- 主界面使用已知中文产品标签；Target 类型 `service` / `china_reference` 显示“服务”/“国内参考”，ProbeItem 显示“探测项”，wire 值不变。未知类型、来源状态、异常详情和提供方错误使用安全主摘要，原始值仅放在默认关闭的诊断详情；不能因为含中文就直接提升原始诊断为主文案。
- 汇率补取状态由共享呈现组件显示中文状态与受影响币种，原始失败摘要仅在“补取诊断”中展开。证据的已知生成标题与比较 kind/metric 标签仅在展示层映射，不改写冻结证据、用户标题或比较请求标识。

## 设置覆盖规则

- `SettingsPage` 拥有唯一结构化草稿、脏状态、保存和分区切换保护。“外观”是即时生效的本地偏好：该分区说明无需保存，只有其他分区存在未保存修改，或刚完成一次保存需要显示结果时，才显示底部保存栏。IP 质量采集周期与过期窗口仍按秒保存，输入框旁显示换算后的天/小时/分钟。监控标签、目标类型、目标标签规则均支持新增、删除和按数组顺序移动；标签建议不限制未来标签，类型中文显示但保存既有 wire 值。
- “用户与权限”是独立分区（`/settings?tab=access`），只在会话就绪且 `management_capabilities.access === true` 时出现。它不读取、也不进入系统设置保存表单。直接打开该地址但没有管理能力时显示“无权管理用户与权限”，不请求管理目录，也不改到其他分区。能力尚未确认时不打开目录；读取失败仍是“能力读取失败”。系统设置有未保存修改时，切到这个分区仍要先确认。
- 管理请求走 `accessApi.ts`。密码只留在提交前的表单内存：失败保留非敏感草稿和密码输入，成功或关闭立即清空。确认文案、URL、本地草稿和返回 DTO 都不包含密码。客户端只显示已允许的中文错误，不回显服务端原始错误。账号、权限组和成员列表各自加载、失败和重试；切换组会丢弃迟到的成员响应。成员行按 `missing === true` 判别：正常行是扁平的完整账号摘要，必须带上 `is_supervisor`（包括 false）和 `disabled_at`（包括 null），`missing` 缺省或为 false；悬空行恰好是 `{user_id, missing:true}`，多出来的账号字段视为不可用响应。只有悬空行显示“账号不可用”。
- 全部 26 个覆盖叶字段均可编辑。频率只能是 `5s/1m/5m/15m/6h`；每字段区分继承与覆盖，布尔为继承/开启/关闭，显式 `false` 不得丢失，空数值不得转换为零。保留原始规则，只对 touched 路径深合并；明确继承删除叶字段，删除最后一个子字段时移除空对象。排序必须带着原始值和编辑一起移动。
- UI 校验去空白后的重复/空 selector、空覆盖、范围、整数精度及按当前全局阈值逐规则叠加后的严格递增关系；Go 为最终权威。失败保留原草稿和顺序。高级 JSON 仅从同一草稿派生为只读查看，不建立第二份可编辑状态。折叠字段不得保持可见或可聚焦。
- 主机预览取全局频率，再取首个匹配且含主机频率的监控标签规则。探测预览显式输入探测项已存频率，依次取匹配类型的当前 kind、首个匹配且含当前 kind 的目标标签规则；缺该字段不能阻断后续标签规则。显示当前值、来源规则号和回退值。全局探测默认仅用于假设新探测项的初始预览，不声称会改写已有探测项。
- 事件判定覆盖、监控标签内的探测覆盖、目标类型/标签内的主机覆盖目前仅存储与校验，必须显示“当前运行链路未应用”，不得以预览暗示已启用运行策略。实际优先级见 [Agent 同步合同](../contracts/agent-sync.md#设置快照与覆盖优先级)。

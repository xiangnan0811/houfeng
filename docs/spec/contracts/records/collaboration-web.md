# Records 协作 Web Surface 合同

> 本文维护协作 API façade、受控组件、Inbox lazy route 与 unread eager seam。`RecordWorkspace` 已挂载协作控件；workspace/controller 拥有状态与请求，组件保持受控。

## 1. Scope / Trigger

修改以下文件或合同前必须加载本文：

- `web/src/lib/recordCollaborationApi.ts`、`recordCollaborationDto.ts`、
  `recordInboxUnreadApi.ts`；
- `RecordRevisionCollaborationControls`、`RecordActionPanel`、
  `RecordCommentThread`、`RecordWatchControl`、`RecordCommentMarkdown`；
- `web/src/pages/RecordInboxPage.tsx`、`app/router.tsx` 或 RailTools unread badge；
- collaboration 的 loading/empty/error/revoked/deleted、modal/focus、390px、Axe、
  bundle/CSS budget 行为。

边界是“纯受控组件 + lazy Inbox route + narrow eager unread count”。组件不 fetch、
不读 route、不拥有 server cache；Records workspace/page 负责组合和挂载。

## 2. Signatures

API façade 必须经过共享 `apiRequest` transport，并在返回前执行 exact runtime decode：

```ts
listRecordActions(recordId: string, limit?: number): Promise<RecordActionListResponse>
createRecordAction(recordId: string, input: RecordActionInput, idempotencyKey: string): Promise<RecordActionMutation>
updateRecordAction(recordId: string, actionId: string, input: RecordActionInput, version: number, idempotencyKey: string): Promise<RecordActionMutation>
transitionRecordAction(recordId: string, actionId: string, transition: RecordActionTransition, version: number, idempotencyKey: string): Promise<RecordActionMutation>
listRecordComments(recordId: string, limit?: number): Promise<RecordCommentListResponse>
createRecordComment(recordId: string, input: RecordCommentInput, idempotencyKey: string): Promise<RecordCommentMutation>
editRecordComment(recordId: string, commentId: string, input: Omit<RecordCommentInput, 'reply_to_comment_id'>, version: number, idempotencyKey: string): Promise<RecordCommentMutation>
redactRecordComment(recordId: string, commentId: string, version: number, idempotencyKey: string): Promise<RecordCommentMutation>
getRecordWatch(recordId: string): Promise<RecordWatch>
setRecordWatch(recordId: string, preference: RecordFollowerPreference, version: number, idempotencyKey: string): Promise<RecordWatch>
listRecordNotifications(limit?: number): Promise<RecordNotificationListResponse>
getRecordNotification(notificationId: string): Promise<RecordNotification>
getRecordNotificationTarget(notificationId: string): Promise<RecordNotificationTarget>
markRecordNotificationRead(notificationId: string): Promise<RecordNotification>
markRecordNotificationUnread(notificationId: string): Promise<RecordNotification>
dismissRecordNotification(notificationId: string): Promise<RecordNotification>
getRecordNotificationUnreadCount(): Promise<RecordNotificationUnreadResponse>
```

Mutations 必须由 caller 传入 fresh ETag version 与 idempotency key；facade 只发送
allowlisted JSON/header。action update payload 必须保留 server-authorized `details`，不能
因为 list/read UI 隐藏字段而用空串覆盖。

组件 contract：

```text
RecordRevisionCollaborationControls  完整 revision draft owner/participants/follow_up
RecordActionPanel                     current action + onCreate/onUpdate/onTransition
RecordCommentThread                   fresh comments + create/edit/reply/redact commands
RecordWatchControl                    current watch + onSetPreference
RecordCommentMarkdown                 untrusted render_model -> React-only DOM
RecordInboxPage                       route-owned list/target/transition orchestration
```

## 3. Contracts

### 3.1 DTO / transport

- decoder 必须 exact-key、closed enum、stable ID、signed-bigint-safe version、canonical
  UTC timestamp、relation/state consistent；unknown/missing/null-wrong 字段立即 throw。
- action list 最多 100；comment list 最多 200；inbox list 最多 100。合法 comment
  101..200 不能被客户端误判 malformed。
- Go 的空 slice 必须在线上编码为 `[]`；Web 不把 `null` 当空数组。
- redacted comment 的 `body_markdown` / `render_model` 必须是 `null`，mentions 是 `[]`；
  active comment 必须有 validated `comment_markdown/v1` model。
- watch version `0` 只允许 `preference=default`、所有 source false、`updated_at=null`。
- unread endpoint 不接受 query；失败保持 unknown/error，不能伪造成 0。
- list query 必须 canonical 单值 `limit`；不要用 `URLSearchParams` 把 caller 的非法
  value 静默规范化成另一请求。

### 3.2 Lazy / eager ownership

- `/record-inbox` 在 `web/src/app/router.tsx` 使用 `React.lazy` + 现有 route fallback。
- Inbox page、collaboration façade、comments/actions/Markdown renderer 不得进入 eager
  entry graph。
- RailTools 只可 import `recordInboxUnreadApi.ts` 的 narrow unread-count seam；不得 import
  `recordCollaborationApi.ts`、Records transport façade 或 route page。
- 四个 collaboration component 保持跨页纯受控；route-private controller/state 留在
  `RecordInboxPage`，Records workspace composition 由 `RecordWorkspace` 拥有。

- 侧栏的记录通知入口展示未读数。协作通知页每次最多读取 100 项，列表与选中通知详情联动。记录标题按权限独立读取，失去权限时撤下原题名，通知仍能标记和移除。查看对象需显式触发，不能仅靠列表数据推断目标。
- 阅读页在正文旁提供行动、材料与关注区，窄屏排在正文后。行动徽标优先展示未完成数量，全部完成时展示总数。编辑页在光标或选区包含任务行时提供提升入口，确认后保留正文和原勾选状态。

### 3.3 State / races

- async settle 必须同时检查 mounted lifecycle、request generation 与同 item operation
  token。旧 list/target/transition 不得覆盖较新选择或 mutation。`/record-inbox` 点击手动「刷新」时不提前销毁在途写操作 token，而在下一轮 `listRecordNotifications` 前等待在途服务端写请求完成并保留未读角标失效；只读的目标查询 token 在刷新时立即作废并解除对应行的忙碌态，刷新后返回的同一行可立即再次查看、标记或移除，过期查询的结果与错误都不得提交或 fail closed。移除最后一条可见通知触发后续批量读取期间，页面切入显式 loading 状态（不展示零行 ready 空列表），同时保留「刷新」按钮可被人工重刷覆盖。
- `RecordCommentThread` 编辑既有评论时保留原文 `body_markdown` 与既有 `mention_user_ids` 预填。已保存但不在当前可提及成员中的 mention 以其已保存 ID 渲染为可取消的选项（不额外解析或暴露其他身份信息），作者可移除后再保存。编辑/发布被 `422`（如 `comment_invalid`）拒绝时保持协作面 ready，草稿与提及选择留在 composer 中并给出本地 `role="alert"` 提示以便修正重试；403/404/410 等拒绝或消失仍按下文 fail closed 清理。
- 已有记录编辑态的「提升勾选为行动」允许在协作数据加载期间选择、预览，确认须等协作就绪。提交期间显示进度、保留弹窗内的键盘焦点并阻止重复提交。结果未确认时，弹窗显示原提交条目，当前工作区内的「重试确认」沿用原请求与原幂等键。收到创建回执后独立显示创建结果，行动列表读取失败时仅重试读取，读回成功即恢复行动面板。正文与原勾选状态保持原样。工作区退出或协作权限失效时清除操作意图并丢弃迟到的响应。
- `RecordDraftsPage` 丢弃草稿前使用 `alertdialog` 确认框保护。确认后触发按钮被禁用，焦点移到稳定的草稿结果区（`tabIndex=-1`）；成功删除后焦点保持在结果区，可恢复的失败把焦点还给该行重新可用的「丢弃」，取消/Escape 由弹窗归还给原触发按钮。
- same-item read/dismiss 会 supersede pending target 并清理 cache；unrelated item B 的
  mutation不能 suppress item A target 的 404/503 authority loss。
- revoked/deleted/opaque 404 必须 fail closed：清 list、target、draft、edit/redaction 与
  optimistic state，不保留 server body 或完整 comment object 的本地副本。
- ready → loading/error/revoked/deleted → ready 必须 remount/reset editor，不能恢复旧
  action draft、comment body 或 modal intent。
- loading/empty/error/revoked/deleted 是显式 presentation state；empty 不能伪装 loading，
  request failure 不能伪装 empty/unread=0。

### 3.4 Safe rendering / accessibility

- `RecordCommentMarkdown` 自己 decode untrusted model，只能创建 React
  `p/span/br/em/strong/s/code/pre/ol/ul/li/a`；禁止 `dangerouslySetInnerHTML`、HTML/
  JSON/Markdown fallback。
- comment redaction 使用现有 portal `Modal`，role 为 `alertdialog`；复用 modal stack /
  focus hook，覆盖 initial focus、Tab、Escape、close 后 focus restore。不得复制 ad-hoc
  focus trap。
- 390px 保持 tap target、无 viewport overflow、明确 keyboard focus；桌面/移动都要 Axe。
- 协作组件样式与记录工作区同属路由 CSS `web/src/pages/records/RecordWorkspace.css`（由记录路由懒加载，test-only harness 同样导入）；不得为组件单独新建 CSS 或抬 budget。
- 行动项新增表单默认收起，由"新增行动"展开，编辑已有行动时同一表单带入字段；标题计数为零时中性。评论的回复 / 编辑 / 遮盖是紧凑按钮（可访问名称仍为"回复该评论 / 编辑该评论 / 请求遮盖该评论"），提及成员为 chip 复选框。关注偏好是 pressed 按钮组，"必要通知仍会送达"的说明只在静默时显示。

## 4. Validation & Error Matrix

| 输入/状态 | Web 行为 |
|---|---|
| unknown DTO key、非法 ID/version/time/enum/relation | decoder throw，进入 closed error state |
| API 400/409/422 | 保留可操作上下文，只显示 allowlisted错误文案，不展示 raw body |
| API opaque 404 | revoked/deleted；清 protected state/cache/draft |
| API 503 / network failure | unavailable/error；不伪造 empty 或 unread=0 |
| stale list/target success | generation/token 不匹配，忽略 |
| stale same-item target failure after mutation | mutation token supersedes，忽略 |
| target A failure after unrelated B mutation | A 仍 fail closed，不被 B suppress |
| redacted comment | 只呈现 tombstone state，无 body/model fallback |
| malformed render model | renderer fail closed，不渲染任意 DOM |

## 5. Good / Base / Bad Cases

- Good：Inbox A target pending，用户 dismiss B；A 随后 404，页面仍移除/关闭 A，不能
  因 B 的 mutation generation 忽略 authority loss。
- Good：action edit 使用 decoder 返回的完整 authorized fields，提交时保留非空
  `details`，只替换用户实际编辑的字段。
- Good：comment redaction modal Escape 关闭并把焦点还给原 trigger。

  component，且不进入 production router/bundle。
- Bad：component 内直接 fetch，或把整个 comment object/body 放进异步 closure/cache。
- Bad：RailTools import collaboration façade，导致 comment/action renderer 进入 entry chunk。
- Bad：用 innerHTML 渲染 server Markdown，或用 JSON stringify 作为 fallback。
- Bad：为通过视觉测试新增生产 demo route、复制 DOM，或抬高 bundle/CSS budget。

## 6. Tests Required

- Vitest：API URL/header/body、exact DTO decoders、100/101/200 comment boundary、non-nil
  arrays、hostile render model、component commands/state reset、Inbox deferred interleavings。
- Shared corpus：Go 与 Web 都读取
  `internal/center/recordcollaboration/testdata/comment_markdown_v1.json`。
- 记录编辑页 Chromium：延迟协作读取后仍可预览，数据就绪后按原选择确认。覆盖创建回执成功但列表读取失败、只重读列表后看到新项，以及正文不变和弹窗焦点归还。
- Component browser：test-only Vite harness 渲染真实四组件，desktop/390px、keyboard/tap、
  alertdialog focus/Escape/restore、loading/empty/error/revoked/deleted、Axe。
- Primary Playwright：`/record-inbox` desktop/1024/390、keyboard/touch/Axe、RailTools unread。
- Node 必须是 22；运行 `make verify-web`、primary Playwright、component browser。
- Fresh build 后运行 bundle/CSS budgets；entry、max async、CSS source/production 都不得
  抬 ratchet。检查 production router/bundle 不含 test harness。

## 7. Wrong vs Correct

### Wrong

```tsx
function RecordComment({ comment }: { comment: unknown }) {
  return <div dangerouslySetInnerHTML={{ __html: String(comment) }} />
}

// unrelated B mutation increments one global generation and suppresses A failure.
const generation = ++targetGeneration
await dismiss(b)
if (generation !== targetGeneration) return
```

### Correct

```tsx
function RecordComment({ model }: { model: unknown }) {
  return <RecordCommentMarkdown model={model} />
}

// Success obeys latest selection; failure additionally binds A's own operation token.
const operationToken = itemOperations.get(a.notification_id) ?? 0
const target = await getRecordNotificationTarget(a.notification_id)
if (!mounted || operationToken !== (itemOperations.get(a.notification_id) ?? 0)) return
applyTargetResult(a.notification_id, target)
```

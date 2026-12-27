# 事件 Web 合同

具体页面、状态、请求与回归要求在本文件维护；通用组件与数据层约定见 [Web 规范](../web/README.md)。

### Scenario: Events include backfilled filter

#### 1. Scope / Trigger

- Trigger: 修改 `web/src/pages/EventsPage.tsx` 的筛选状态、`web/src/lib/types.ts` 的 `EventListFilter`、或 `web/src/lib/observabilityApi.ts` 的 `listEvents` query 序列化。

#### 2. Signatures

- URL-state: `/events?include_backfilled=1`。
- 异常视图保留 `/events?view=anomaly`，重开链接或返回时恢复。切回全部、仅恢复或仅维护时移除该参数。此参数只控制页面视图，不传入事件 API。
- Frontend filter type: `EventListFilter.include_backfilled?: boolean`。
- API client: `listEvents({ include_backfilled: true })` -> `/api/events?...&include_backfilled=true`，读取 `{"items":[]}` 并向 page 返回 `StateChangeEventRecord[]`。
- Backend contract: `/api/events?include_backfilled=true` 解除默认 backfilled event exclusion，成功响应为 `{"items":[...]}`。

#### 3. Contracts

- `include_backfilled` 是显式 opt-in；默认 `false` 时不写 URL，也不写 API query。
- URL 只接受 `include_backfilled=1` 为 active；`yes`、`true`、`0` 等 URL 值在 EventsPage canonicalize 时被移除。
- API query 用 `include_backfilled=true`，复用 `withQuery` 的 boolean 序列化和 false omission。
- `listEvents(...)` 是唯一解包点：page / component 继续消费数组，不在 UI 层重复判断 `{items}` envelope。
- EventsPage 必须把该维度纳入 parse -> normalize -> URL serialize -> `buildFilterQuery` -> chip -> reset/remove 全链路。
- “包含补传事件” toggle 不得禁用或显示“待后端支持”；如果后端 contract 未来撤销，必须同时更新 handler/store/spec/tests，而不是只改 UI 文案。
- EventsPage 的高级筛选采用 applied/draft 分离：URL 与 `appliedFilters` 是请求真相；Drawer 打开时 draft 必须从当前 applied filters 初始化；只有点击 `应用筛选` 或 `重置筛选` 才能改 URL 和触发 `/api/events` 请求。Esc、overlay、头部关闭与 Drawer 内 `关闭` 必须丢弃 draft，不能提交筛选或发请求。
- 自定义时间区间表单使用 `datetime-local` 输入框（`step="0.001"` 以保留秒与毫秒精度）；应用筛选时将无时区偏移的本地日期时间以四位补零年份及非零毫秒序列化为 RFC3339 时间戳写入 URL（若历史本地时区偏移包含非整分钟秒数而无法用 `±HH:MM` 无损表示，则回退为精确的 UTC `Z` 时间戳；历史裸日期 `YYYY-MM-DD` 参数继续按 UTC 零点口径保留，避免跨时区切换偏移），编辑与重新打开抽屉时格式化为四位年份且保留秒与非零毫秒的浏览器本地输入值。
- 夏令时回拨导致本地时间重复时，开始和结束时间各自提供带 UTC 偏移的较早/较晚时刻选择；编辑或重新打开已指定时刻须保留对应时刻（包括原值为 `Z`），提交 URL 与 API 必须保留所选的精确时间。无重复时间不显示选择器。
- 工具栏行内关键词搜索使用独立草稿状态，保留用户输入的尾随空格，仅在筛选 key 变化或重置时同步；当本地类别/关键词过滤将当前结果过滤为 0 条但服务端尚未耗尽（`!exhausted`）时，仍保留“当前已加载区间暂无匹配项”说明与「加载后续」按钮。
- 事件列表按事件发生时间降序、相同时间按 event ID 降序，确保同时间事件的顺序确定。本地筛选后零匹配时加载更多，若新数据超过一页，必须停留在第 1 页；已有匹配时，仅将原始末尾边界之后且具有此前未加载 ID 的匹配项视为新增，跳到首个此类匹配项在完整筛选结果中的实际页码。重新排序的已加载行和无 ID 行不能触发翻页；边界 ID 缺失或已不在响应中时保守保留当前页。
- CSV 导出对其全部表头与数据列统一转义引号/逗号/换行，并对前导（含前导空白后）的 `=`, `+`, `-`, `@`, `\t`, `\r` 公式前缀追加单引号中和后再包引号。

#### 4. Validation & Error Matrix

| 条件 | 预期行为 |
| --- | --- |
| 首次进入 `/events?include_backfilled=1` | 初始请求包含 `include_backfilled=true`，页面显示“包含补传事件” chip |
| 点击 toggle 后应用 | URL 写 `include_backfilled=1`，API 请求写 `include_backfilled=true` |
| 移除 chip | URL 和 API query 都清除 backfill 维度 |
| 重置筛选 | 回到 `/events`，请求 `/api/events?limit=200` |
| URL `include_backfilled=yes` | canonicalize 掉，不请求 backfill 维度 |
| Drawer 内修改草稿后关闭 / Esc | URL 不变，不发新请求；下次打开恢复当前 applied filters |

#### 5. Good/Base/Bad Cases

- Good: 用户从 Dashboard 或手写 URL 进入 `/events?include_backfilled=1`，页面首个请求已经包含该维度。
- Base: 默认 `/events` 不显示 backfill chip，仍请求 `/api/events?limit=200`。
- Bad: toggle 改变本地 UI 但 `listEvents` 未带 query，导致 inert filter。
- Bad: 只在 URL 写 `include_backfilled=1`，但 active chip/remove/reset 没有纳入同一状态机。
- Bad: Drawer 草稿通过 `onChange` 直接写 URL 或请求 API，导致关闭抽屉也会提交用户尚未确认的筛选。

#### 6. Tests Required

- `web/src/lib/api.test.ts`: `listEvents({ include_backfilled: true })` 序列化为 `include_backfilled=true`，false 被省略，并从 `{"items":[...]}` envelope 解包为数组。
- `web/src/pages/EventsPage.test.tsx`: 初始 URL、Drawer apply、Drawer close / Esc discard、toggle apply、chip remove、reset、invalid URL canonicalization 全部覆盖。
- 使用固定时区或确定性的本地时间模型覆盖回拨时段两次时刻、编辑后保留较晚时刻、选择较早时刻及 API 精确请求；覆盖零匹配后加载 21 条以上匹配并仍显示第一页、同时间已加载匹配行越过边界及无 ID 行不触发翻页、真正新增匹配之前存在重排的已加载匹配行时跳转到实际页；store 查询测试覆盖发生时间与 event ID 的降序排序。

#### 7. Wrong vs Correct

```tsx
// 错误：UI 状态有字段，但 normalize 永远清成 false。
include_backfilled: false

// 正确：parse / normalize / build query 都保留用户选择。
include_backfilled: filters.include_backfilled
```

```tsx
// 错误：后端已支持后仍禁用控件。
<FilterToggle label="包含补传事件" checked={false} disabled onChange={() => {}} />

// 正确：toggle 进入同一套筛选状态机。
<FilterToggle
  label="包含补传事件"
  checked={filters.include_backfilled}
  onChange={(checked) => updateDraftFilter('include_backfilled', checked)}
/>
```

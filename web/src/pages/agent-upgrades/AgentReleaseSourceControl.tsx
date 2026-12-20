import { useEffect, useId, useRef, useState } from 'react'

import { Button, Input, MonoDigits, Timestamp } from '../../components/atoms'
import {
  classifyAgentReleaseSourceError,
  getAgentReleaseSource,
  saveAgentReleaseSource,
  type AgentReleaseSource,
  type AgentReleaseSourceMode,
  type AgentReleaseSourceObserved,
  type AgentReleaseSourceState,
  type AgentUpgradeFailure,
} from '../../lib/agentUpgradeApi'
import { formatBytes } from '../../lib/format'
import './AgentUpgrade.css'

/**
 * `page`: the global policy and Center cache. `setup` / `install`: one host's override,
 * shown beside the command that will carry the saved policy.
 */
export type AgentReleaseSourceContext = 'page' | 'setup' | 'install'

/** `dirty`: an unsaved edit blocks issuing commands. `saving`: a write is in flight and the dialog must stay open. */
export type AgentReleaseSourcePending = 'idle' | 'dirty' | 'saving'

export type AgentReleaseSourceControlProps = {
  context: AgentReleaseSourceContext
  /** Required for `setup` and `install`. */
  instanceId?: string
  /** Locks editing while the parent issues a command, so the command and the saved policy cannot race. */
  disabled?: boolean
  /** Whether an unsaved edit currently blocks a command beside this control. */
  blocksCommand?: boolean
  /** Revision of the command currently shown by the parent, so an older read here is flagged. */
  commandRevision?: number | null
  onPendingChange?: (pending: AgentReleaseSourcePending) => void
  /** Every policy Center confirmed, from a read or a save. */
  onPolicy?: (state: AgentReleaseSourceState, cause: 'read' | 'save') => void
}

type Choice = 'inherit' | AgentReleaseSourceMode
type Draft = { choice: Choice; proxy: string }

const MODE_COPY: Record<AgentReleaseSourceMode, { label: string; detail: string }> = {
  direct: { label: '直连 GitHub', detail: '明确保存直连，可替换此前的代理或主机本地选择' },
  center: { label: '经 Center 缓存', detail: 'Center 下载并校验后缓存，主机只连 Center' },
  proxy: { label: '经 HTTPS 代理', detail: '通过镜像前缀转发 GitHub 下载，主机仍校验签名与摘要' },
}

const CACHE_ERRORS: Record<string, string> = {
  storage_unavailable: '缓存存储不可用',
  verification_failed: '上游资产校验失败，未缓存',
  upstream_unavailable: '上游 GitHub 不可用',
  timeout: '上游下载超时',
}

const OBSERVED_LABELS: Record<AgentReleaseSourceObserved, string> = {
  '': '尚无主机回报',
  direct: '直连 GitHub',
  center: '经 Center 缓存',
  proxy: '经代理（回报不含地址）',
  local: '本地回滚镜像（已验证）',
}

const LOCAL_SELECTION = '主机本地选择（未选择时直连 GitHub）'
const PROXY_PATTERN = /^https:\/\/[^\s?#%\\]+$/

function sourceLabel(source: AgentReleaseSource): string {
  return source.mode === 'proxy' ? `经代理 ${source.proxy}` : MODE_COPY[source.mode].label
}

function proxyError(value: string): string | undefined {
  if (!value) return '请填写代理地址'
  if (value.length > 1024 || !PROXY_PATTERN.test(value)) return '须为 https:// 开头、不含空格、查询参数或片段的地址'
  return undefined
}

function capabilityCopy(context: AgentReleaseSourceContext, state: AgentReleaseSourceState) {
  if (state.capability === 'supported') return { label: '支持 Center 与代理', notice: null }
  if (state.capability === 'unknown') {
    return {
      label: '未知（尚无回报）',
      notice: context === 'setup'
        ? '尚未收到该主机的能力回报，无法确认策略能否应用；执行准备命令后主机会回报。'
        : '尚未收到该主机的能力回报，无法确认在线升级能否应用策略；本窗口的命令仍按已保存的来源下载。',
    }
  }
  const migration = context === 'setup'
    ? '在该主机执行一次本窗口生成的准备命令即可升级助手。'
    : '如需在线升级改用 Center 或代理，请在实例管理菜单执行一次“准备在线升级…”。'
  return {
    label: '仅直连（旧版升级助手）',
    notice: state.revision === 0 || state.effective.mode === 'direct'
      ? `该主机的升级助手为旧版，只能直连 GitHub。${migration}`
      : `该主机的升级助手为旧版，只能直连 GitHub，在线升级不会应用“${sourceLabel(state.effective)}”。${migration}`,
  }
}

export function AgentReleaseSourceControl({
  context,
  instanceId,
  disabled = false,
  blocksCommand = context !== 'page',
  commandRevision = null,
  onPendingChange,
  onPolicy,
}: AgentReleaseSourceControlProps) {
  const host = context !== 'page'
  const scope = host ? 'host' : 'global'
  const ids = useId()
  const [open, setOpen] = useState(false)
  const [state, setState] = useState<AgentReleaseSourceState | null>(null)
  const [loading, setLoading] = useState(false)
  const [readFailure, setReadFailure] = useState<AgentUpgradeFailure | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [proxyTouched, setProxyTouched] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saveFailure, setSaveFailure] = useState<AgentUpgradeFailure | null>(null)
  const [savedRevision, setSavedRevision] = useState<number | null>(null)
  const generationRef = useRef(0)
  const savedNoticeRef = useRef<HTMLParagraphElement>(null)
  const fieldsetRef = useRef<HTMLFieldSetElement>(null)
  const focusAfterRef = useRef<'saved' | 'choice' | null>(null)

  // Revision 0: Center has no policy event, so hosts keep their local selection. No choice is
  // preselected there, which keeps an explicit inheritance reset distinct from the compatibility path.
  const compat = state?.revision === 0
  const savedChoice: Choice | null = state && !compat ? state.policy?.mode ?? 'inherit' : null
  const savedProxy = state?.policy?.mode === 'proxy' ? state.policy.proxy : ''
  const choice = draft?.choice ?? savedChoice
  const proxy = draft?.proxy ?? savedProxy
  const trimmedProxy = proxy.trim()
  const dirty = draft !== null && (draft.choice !== savedChoice || (draft.choice === 'proxy' && trimmedProxy !== savedProxy))
  const invalidProxy = choice === 'proxy' ? proxyError(trimmedProxy) : undefined
  const pending: AgentReleaseSourcePending = saving ? 'saving' : dirty ? 'dirty' : 'idle'

  useEffect(() => {
    onPendingChange?.(pending)
  }, [pending, onPendingChange])

  // Unmounting drops any unsaved edit, so the parent may issue commands again.
  useEffect(() => () => onPendingChange?.('idle'), [onPendingChange])

  useEffect(() => () => {
    generationRef.current += 1
  }, [])

  useEffect(() => {
    const target = focusAfterRef.current
    if (!target) return
    focusAfterRef.current = null
    if (target === 'saved') savedNoticeRef.current?.focus()
    else {
      const fieldset = fieldsetRef.current
      ;(fieldset?.querySelector<HTMLInputElement>('input[type="radio"]:checked') ?? fieldset?.querySelector<HTMLInputElement>('input[type="radio"]'))?.focus()
    }
  })

  function resetEditor() {
    setDraft(null)
    setProxyTouched(false)
    setSaveFailure(null)
  }

  function load() {
    const generation = ++generationRef.current
    setLoading(true)
    setReadFailure(null)
    getAgentReleaseSource(host ? instanceId : undefined)
      .then((next) => {
        if (generation !== generationRef.current) return
        setState(next)
        resetEditor()
        setSavedRevision(null)
        onPolicy?.(next, 'read')
      })
      .catch((error: unknown) => {
        if (generation === generationRef.current) setReadFailure(classifyAgentReleaseSourceError(error, scope))
      })
      .finally(() => {
        if (generation === generationRef.current) setLoading(false)
      })
  }

  function toggle() {
    // Reading happens only on demand: a collapsed control makes no request, and none starts while
    // the parent is issuing a command (the trigger is disabled until the first read is allowed).
    if (!open && state === null && !loading && !disabled) load()
    setOpen(!open)
  }

  function edit(next: Draft) {
    setDraft(next)
    setSavedRevision(null)
    setSaveFailure(null)
  }

  function revert() {
    focusAfterRef.current = 'choice'
    resetEditor()
  }

  async function save() {
    if (!state || !dirty || invalidProxy || saving || disabled || choice === null) return
    const policy: AgentReleaseSource | null = choice === 'inherit'
      ? null
      : choice === 'proxy' ? { mode: 'proxy', proxy: trimmedProxy } : { mode: choice }
    const generation = ++generationRef.current
    setSaving(true)
    setSaveFailure(null)
    try {
      const next = await saveAgentReleaseSource(host ? instanceId : undefined, state.revision, policy)
      if (generation !== generationRef.current) return
      focusAfterRef.current = 'saved'
      setSaving(false)
      setState(next)
      resetEditor()
      setSavedRevision(next.revision)
      onPolicy?.(next, 'save')
    } catch (error: unknown) {
      if (generation === generationRef.current) {
        setSaving(false)
        setSaveFailure(classifyAgentReleaseSourceError(error, scope, choice))
      }
    }
  }

  const title = host ? '下载来源' : '下载来源与 Center 缓存'
  const summary = state
    ? `${compat
      ? '未配置 · 沿用主机本地选择'
      : `${host ? (state.policy ? '节点覆盖' : '继承全局') : '已保存'} · ${sourceLabel(state.effective)}`}${dirty ? ' · 有未保存修改' : ''}`
    : loading ? '正在读取…' : '展开后读取'
  const capability = host && state ? capabilityCopy(context, state) : null
  const observed = state?.observed_source ?? ''
  // A proxy report carries only the mode, never the endpoint, so it cannot prove the current proxy is in use;
  // on the compatibility path there is no Center policy to match at all.
  const applied = state !== null && !compat && (observed === 'direct' || observed === 'center') && observed === state.effective.mode
  const proxyObserved = state !== null && !compat && observed === 'proxy' && state.effective.mode === 'proxy'
  const staleRead = state !== null && commandRevision !== null && state.revision < commandRevision
  const cacheUnavailable = state?.cache.available === false
  const cacheError = state?.cache.last_error ?? ''
  const cacheRequests = state ? state.cache.hits + state.cache.misses : 0
  const choices: Choice[] = host ? ['inherit', 'direct', 'center', 'proxy'] : ['direct', 'center', 'proxy']
  const locked = disabled || saving || loading
  const proxyFieldError = proxyTouched ? invalidProxy : undefined

  return (
    <section className={`collapsible-section agent-source${open ? ' is-open' : ''}`} aria-labelledby={`${ids}-trigger`}>
      <button
        id={`${ids}-trigger`}
        type="button"
        className="collapsible-section__trigger agent-source__trigger"
        aria-expanded={open}
        aria-controls={open ? `${ids}-body` : undefined}
        disabled={disabled && state === null && !open}
        onClick={toggle}
      >
        <span className="collapsible-section__caret" aria-hidden />
        <span className="collapsible-section__title">{title}</span>
        <span className="agent-source__summary">{summary}</span>
      </button>
      {open ? (
        <div id={`${ids}-body`} className="agent-source__body">
          {state === null ? (
            readFailure ? (
              <div className="agent-source__row">
                <p className="watchtower-runtime-error" role="alert">{readFailure.message}</p>
                {readFailure.kind === 'forbidden' || readFailure.kind === 'unavailable'
                  ? null
                  : <Button variant="ghost" size="sm" disabled={disabled} onClick={load}>重试</Button>}
              </div>
            ) : (
              <p className="agent-upgrade-quiet" role="status">正在读取下载来源…</p>
            )
          ) : (
            <>
              <dl className="agent-source__facts">
                <div>
                  <dt>已保存</dt>
                  <dd>
                    {compat
                      ? '无（Center 未保存任何策略）'
                      : state.policy
                        ? `${host ? '节点覆盖 · ' : ''}${sourceLabel(state.policy)}`
                        : '继承全局'}
                    {compat ? null : <span className="agent-upgrade-quiet"> · 修订 <MonoDigits>{state.revision}</MonoDigits></span>}
                  </dd>
                </div>
                <div>
                  <dt>生效</dt>
                  <dd>
                    {compat ? LOCAL_SELECTION : sourceLabel(state.effective)}
                    {host && !compat && !state.policy ? <span className="agent-upgrade-quiet">（来自全局，全局未保存时直连）</span> : null}
                  </dd>
                </div>
                {host ? (
                  <>
                    <div>
                      <dt>实际使用</dt>
                      <dd>
                        {OBSERVED_LABELS[observed]}
                        {observed === '' ? null : (
                          <span className="agent-upgrade-quiet">
                            {' · '}
                            {state.observed_at ? <Timestamp value={state.observed_at} mode="both" /> : '时间未知'}
                          </span>
                        )}
                      </dd>
                    </div>
                    <div>
                      <dt>主机能力</dt>
                      <dd>{capability?.label}</dd>
                    </div>
                  </>
                ) : null}
              </dl>

              {staleRead ? (
                <p className="agent-source__notice agent-source__notice--alert" role="alert">
                  当前命令按 Center 修订 <MonoDigits>{commandRevision}</MonoDigits> 生成，比此处显示的修订更新，请重新读取。
                </p>
              ) : null}

              {capability?.notice ? (
                <p className={`agent-source__notice${state.capability === 'direct_only' && !compat && state.effective.mode !== 'direct' ? ' agent-source__notice--alert' : ''}`}>
                  {capability.notice}
                </p>
              ) : null}

              {compat ? (
                <p className="agent-upgrade-hint">
                  {host
                    ? 'Center 尚未保存全局或节点策略：在线升级沿用主机本地选择，新命令不附加来源参数（直连）。选择“继承全局”并保存会改为跟随全局（全局未保存时直连），不再沿用本地选择。'
                    : '尚未保存全局策略（与明确选择“直连 GitHub”不同）：新命令不附加来源参数（直连），已有主机继续使用其本地选择。'}
                </p>
              ) : host ? (
                applied ? (
                  <p className="agent-upgrade-quiet">主机最近一次下载与生效策略一致。</p>
                ) : proxyObserved ? (
                  <p className="agent-upgrade-hint">主机最近一次经代理下载，但回报不含代理地址，无法确认用的是当前保存的代理。</p>
                ) : (
                  <p className="agent-upgrade-hint">保存不等于已应用：主机在下一次在线升级或执行命令时读取策略，以“实际使用”为准。</p>
                )
              ) : (
                <p className="agent-upgrade-hint">未设置节点覆盖的主机继承此策略。</p>
              )}

              {host ? null : (
                <>
                  <p className="agent-upgrade-hint">
                    保存不会立即改变主机：各主机在下一次在线升级时读取，实际使用的来源见实例的“准备在线升级…”。旧版升级助手只能直连，需在实例管理菜单执行一次“准备在线升级…”。
                  </p>
                  <dl className="agent-source__facts agent-source__cache" aria-label="Center 缓存">
                    <div>
                      <dt>缓存占用</dt>
                      {cacheUnavailable ? (
                        <dd className="agent-upgrade-ineligible">
                          缓存存储不可用（无法读取占用）
                          <span className="agent-upgrade-quiet"> · 上限 <MonoDigits>{formatBytes(state.cache.limit_bytes)}</MonoDigits></span>
                        </dd>
                      ) : (
                        <dd>
                          <MonoDigits>{formatBytes(state.cache.bytes)}</MonoDigits> / <MonoDigits>{formatBytes(state.cache.limit_bytes)}</MonoDigits>
                        </dd>
                      )}
                    </div>
                    <div>
                      <dt>命中 / 未命中</dt>
                      <dd>
                        <MonoDigits>{state.cache.hits}</MonoDigits> / <MonoDigits>{state.cache.misses}</MonoDigits>
                        {cacheRequests > 0
                          ? <span className="agent-upgrade-quiet"> · 命中率 <MonoDigits>{Math.round((state.cache.hits / cacheRequests) * 100)}%</MonoDigits></span>
                          : <span className="agent-upgrade-quiet"> · 尚无请求</span>}
                      </dd>
                    </div>
                    <div>
                      <dt>最近错误</dt>
                      <dd className={cacheError ? 'agent-upgrade-ineligible' : undefined}>
                        {cacheError ? CACHE_ERRORS[cacheError] ?? `未识别错误（${cacheError}）` : '无'}
                      </dd>
                    </div>
                  </dl>
                </>
              )}

              {state.history.length > 0 ? (
                <details className="agent-source__history">
                  <summary>最近变更（<MonoDigits>{state.history.length}</MonoDigits>）</summary>
                  <ol>
                    {state.history.map((entry) => (
                      <li key={`${entry.revision}-${entry.at}`}>
                        <span className="agent-upgrade-quiet">修订 <MonoDigits>{entry.revision}</MonoDigits></span>
                        <span>{entry.policy ? sourceLabel(entry.policy) : '清除节点覆盖（继承全局）'}</span>
                        <span className="agent-upgrade-quiet">
                          {entry.actor || '未知操作者'} · <Timestamp value={entry.at} mode="absolute" />
                        </span>
                      </li>
                    ))}
                  </ol>
                </details>
              ) : null}

              <fieldset ref={fieldsetRef} className="agent-source__choices" disabled={locked}>
                <legend className="agent-source__legend">{host ? '该主机的下载来源' : '全局下载来源'}</legend>
                {choices.map((item) => (
                  <label key={item} className="agent-source__choice">
                    <input
                      type="radio"
                      name={`${ids}-choice`}
                      value={item}
                      checked={choice === item}
                      onChange={() => edit({ choice: item, proxy })}
                    />
                    <span className="agent-source__choice-label">{item === 'inherit' ? '继承全局' : MODE_COPY[item].label}</span>
                    <span className="agent-source__choice-detail">
                      {item !== 'inherit'
                        ? MODE_COPY[item].detail
                        : compat ? '明确跟随全局；全局未保存时直连，不再沿用主机本地选择' : '清除节点覆盖，跟随全局策略'}
                    </span>
                  </label>
                ))}
                {choice === 'proxy' ? (
                  <Input
                    label="代理地址"
                    className="mono"
                    inputMode="url"
                    autoComplete="off"
                    spellCheck={false}
                    placeholder="https://mirror.example.com/github"
                    value={proxy}
                    {...(proxyFieldError ? { error: proxyFieldError } : { hint: 'https:// 开头的镜像前缀，不含查询参数或片段' })}
                    onBlur={() => setProxyTouched(true)}
                    onChange={(event) => edit({ choice: 'proxy', proxy: event.target.value })}
                  />
                ) : null}
              </fieldset>

              {dirty ? (
                <p className="agent-upgrade-quiet" role="status">
                  {blocksCommand ? '修改尚未保存；保存或撤销后才能生成命令。' : '修改尚未保存。'}
                </p>
              ) : savedRevision !== null ? (
                <p ref={savedNoticeRef} tabIndex={-1} className="agent-source__saved" role="status">
                  已保存（修订 <MonoDigits>{savedRevision}</MonoDigits>）。保存不等于已应用，请以主机回报的实际使用来源为准。
                </p>
              ) : null}
              {saveFailure ? <p className="watchtower-runtime-error" role="alert">{saveFailure.message}</p> : null}
              {readFailure ? <p className="watchtower-runtime-error" role="alert">读取失败，仍显示上次结果。{readFailure.message}</p> : null}

              <div className="agent-source__actions">
                <Button size="sm" disabled={!dirty || Boolean(invalidProxy) || locked} onClick={() => void save()}>
                  {saving ? '正在保存…' : '保存下载来源'}
                </Button>
                {dirty ? <Button variant="ghost" size="sm" disabled={locked} onClick={revert}>撤销修改</Button> : null}
                <Button variant="ghost" size="sm" disabled={locked} onClick={load}>
                  {loading ? '正在读取…' : dirty ? '读取最新并放弃修改' : '重新读取'}
                </Button>
              </div>
            </>
          )}
        </div>
      ) : null}
    </section>
  )
}

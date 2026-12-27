import { useEffect, useId, useRef, useState } from 'react'

import { Button, Input, MonoDigits } from '../../components/atoms'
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
import { cx, Facts, Icon, Meter, Notice } from '../../ui'
import { formatFullTime, formatShortTime } from './waveTrackModel'
import './agent-upgrades.css'

export type AgentReleaseSourceContext = 'page' | 'setup' | 'install'
export type AgentReleaseSourcePending = 'idle' | 'dirty' | 'saving'

export type AgentReleaseSourceControlProps = {
  context: AgentReleaseSourceContext
  instanceId?: string
  disabled?: boolean
  blocksCommand?: boolean
  commandRevision?: number | null
  /** Render expanded directly inside a sheet drawer without an outer accordion toggle. */
  embedded?: boolean
  onPendingChange?: (pending: AgentReleaseSourcePending) => void
  onPolicy?: (state: AgentReleaseSourceState, cause: 'read' | 'save') => void
}

type Choice = 'inherit' | AgentReleaseSourceMode
type Draft = { choice: Choice; proxy: string }

const MODE_COPY: Record<AgentReleaseSourceMode, { label: string; detail: string }> = {
  direct: { label: '直连 GitHub', detail: '明确保存直连，替换此前的代理或本地选择' },
  center: { label: '经 Center 缓存', detail: 'Center 下载并校验后缓存，主机只连 Center' },
  proxy: { label: '经 HTTPS 代理', detail: '经镜像前缀转发下载，主机仍校验签名与摘要' },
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
  if (value.length > 1024 || !PROXY_PATTERN.test(value)) {
    return '须为 https:// 开头、不含空格、查询参数或片段的地址'
  }
  return undefined
}

function capabilityCopy(context: AgentReleaseSourceContext, state: AgentReleaseSourceState) {
  if (state.capability === 'supported') return { label: '支持 Center 与代理', notice: null }
  if (state.capability === 'unknown') {
    return {
      label: '状态未知（尚无回报）',
      notice: context === 'setup'
        ? '尚未收到该主机的能力回报；执行准备命令后主机会回报。'
        : '尚未收到该主机的能力回报，无法确认在线升级能否应用策略。',
    }
  }
  const migration = context === 'setup'
    ? '在该主机执行一次本窗口生成的准备命令即可升级助手。'
    : '如需改用 Center 或代理，请在实例管理菜单执行一次“准备在线升级…”。'
  return {
    label: '仅直连（旧版升级助手）',
    notice: state.revision === 0 || state.effective.mode === 'direct'
      ? `该主机升级助手为旧版，只能直连 GitHub。${migration}`
      : `该主机升级助手为旧版，只能直连 GitHub，不会应用“${sourceLabel(state.effective)}”。${migration}`,
  }
}

export function AgentReleaseSourceControl({
  context,
  instanceId,
  disabled = false,
  blocksCommand = context !== 'page',
  commandRevision = null,
  embedded = false,
  onPendingChange,
  onPolicy,
}: AgentReleaseSourceControlProps) {
  const host = context !== 'page'
  const scope = host ? 'host' : 'global'
  const ids = useId()
  const [open, setOpen] = useState(embedded)
  const [state, setState] = useState<AgentReleaseSourceState | null>(null)
  const [loading, setLoading] = useState(embedded)
  const [readFailure, setReadFailure] = useState<AgentUpgradeFailure | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [proxyTouched, setProxyTouched] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saveFailure, setSaveFailure] = useState<AgentUpgradeFailure | null>(null)
  const [savedRevision, setSavedRevision] = useState<number | null>(null)

  const generationRef = useRef(0)
  const savedNoticeRef = useRef<HTMLSpanElement>(null)
  const fieldsetRef = useRef<HTMLFieldSetElement>(null)
  const focusAfterRef = useRef<'saved' | 'choice' | null>(null)
  const onPolicyRef = useRef(onPolicy)
  const onPendingRef = useRef(onPendingChange)
  useEffect(() => {
    onPolicyRef.current = onPolicy
    onPendingRef.current = onPendingChange
  })

  const compat = state !== null && state.revision === 0
  const savedChoice: Choice | null = state === null || compat
    ? null
    : state.policy
      ? state.policy.mode
      : host
        ? 'inherit'
        : null
  const savedProxy = state?.policy?.mode === 'proxy' ? state.policy.proxy ?? '' : ''

  const choice: Choice | null = draft ? draft.choice : savedChoice
  const proxy = draft ? draft.proxy : savedProxy
  const trimmedProxy = proxy.trim()
  const invalidProxy = choice === 'proxy' ? proxyError(trimmedProxy) : undefined
  const dirty = state !== null && draft !== null && (
    choice !== savedChoice || (choice === 'proxy' && trimmedProxy !== savedProxy)
  )

  useEffect(() => {
    const pending: AgentReleaseSourcePending = saving ? 'saving' : dirty ? 'dirty' : 'idle'
    onPendingRef.current?.(pending)
  }, [saving, dirty])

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

  useEffect(() => {
    return () => {
      generationRef.current += 1
      onPendingRef.current?.('idle')
    }
  }, [])

  function load() {
    const generation = ++generationRef.current
    setLoading(true)
    setReadFailure(null)
    getAgentReleaseSource(host ? instanceId : undefined)
      .then((next) => {
        if (generation !== generationRef.current) return
        setState(next)
        setDraft(null)
        setProxyTouched(false)
        setSaveFailure(null)
        setSavedRevision(null)
        onPolicyRef.current?.(next, 'read')
      })
      .catch((error: unknown) => {
        if (generation !== generationRef.current) return
        setReadFailure(classifyAgentReleaseSourceError(error, scope))
      })
      .finally(() => {
        if (generation === generationRef.current) setLoading(false)
      })
  }

  useEffect(() => {
    if (!embedded) return
    const generation = ++generationRef.current
    getAgentReleaseSource(host ? instanceId : undefined)
      .then((next) => {
        if (generation !== generationRef.current) return
        setState(next)
        setDraft(null)
        setProxyTouched(false)
        setSaveFailure(null)
        setSavedRevision(null)
        onPolicyRef.current?.(next, 'read')
      })
      .catch((error: unknown) => {
        if (generation !== generationRef.current) return
        setReadFailure(classifyAgentReleaseSourceError(error, scope))
      })
      .finally(() => {
        if (generation === generationRef.current) setLoading(false)
      })
  }, [embedded, host, instanceId, scope])

  function toggle() {
    const next = !open
    setOpen(next)
    if (next && state === null && !loading) load()
  }

  function edit(next: Draft) {
    setDraft(next)
    setSavedRevision(null)
    setSaveFailure(null)
  }

  function revert() {
    focusAfterRef.current = 'choice'
    setDraft(null)
    setProxyTouched(false)
    setSaveFailure(null)
    setSavedRevision(null)
  }

  async function save() {
    if (!state || !dirty || invalidProxy || saving || disabled || choice === null) return
    const policy: AgentReleaseSource | null = choice === 'inherit'
      ? null
      : choice === 'proxy'
        ? { mode: 'proxy', proxy: trimmedProxy }
        : { mode: choice }
    const generation = ++generationRef.current
    setSaving(true)
    setSaveFailure(null)
    try {
      const next = await saveAgentReleaseSource(host ? instanceId : undefined, state.revision, policy)
      if (generation !== generationRef.current) return
      focusAfterRef.current = 'saved'
      setSaving(false)
      setState(next)
      setDraft(null)
      setProxyTouched(false)
      setSavedRevision(next.revision)
      onPolicyRef.current?.(next, 'save')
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
      ? '未配置 · 沿用本地选择'
      : `${host ? (state.policy ? '节点覆盖' : '继承全局') : '已保存'} · ${sourceLabel(state.effective)}`}${dirty ? ' · 未保存' : ''}`
    : loading ? '正在读取…' : '点击配置'

  const capability = host && state ? capabilityCopy(context, state) : null
  const observed = state?.observed_source ?? ''
  const applied = state !== null && !compat && (observed === 'direct' || observed === 'center') && observed === state.effective.mode
  const proxyObserved = state !== null && !compat && observed === 'proxy' && state.effective.mode === 'proxy'
  const staleRead = state !== null && commandRevision !== null && state.revision < commandRevision
  const cacheUnavailable = state?.cache.available === false
  const cacheError = state?.cache.last_error ?? ''
  const cacheRequests = state ? state.cache.hits + state.cache.misses : 0
  const choices: Choice[] = host ? ['inherit', 'direct', 'center', 'proxy'] : ['direct', 'center', 'proxy']
  const locked = disabled || saving || loading
  const proxyFieldError = proxyTouched ? invalidProxy : undefined

  const body = (
    <div id={`${ids}-body`} className="up-source__body">
      {state === null ? (
        readFailure ? (
          <Notice
            tone="critical"
            action={readFailure.kind === 'forbidden' || readFailure.kind === 'unavailable'
              ? null
              : <Button variant="ghost" size="sm" disabled={disabled} onClick={load}>重试</Button>}
          >
            {readFailure.message}
          </Notice>
        ) : (
          <p className="hf-dim" role="status">正在读取下载来源…</p>
        )
      ) : (
        <>
          <Facts
            columns={2}
            items={[
              {
                label: '已保存策略',
                value: (
                  <>
                    {compat
                      ? '未保存策略'
                      : state.policy
                        ? `${host ? '节点覆盖 · ' : ''}${sourceLabel(state.policy)}`
                        : '继承全局'}
                    {compat ? null : <span className="hf-dim"> · 修订 <MonoDigits>{state.revision}</MonoDigits></span>}
                  </>
                ),
              },
              {
                label: '生效来源',
                value: compat ? LOCAL_SELECTION : sourceLabel(state.effective),
              },
              host && {
                label: '主机实际使用',
                value: (
                  <>
                    {OBSERVED_LABELS[observed]}
                    {observed ? (
                      <span className="hf-dim" title={formatFullTime(state.observed_at)}>
                        {' · '}{state.observed_at ? formatShortTime(state.observed_at) : '时间未知'}
                      </span>
                    ) : null}
                  </>
                ),
              },
              host && capability && {
                label: '主机能力',
                value: capability.label,
              },
            ]}
          />

          {staleRead ? (
            <Notice tone="alert">
              当前命令按修订 <MonoDigits>{commandRevision}</MonoDigits> 生成，比此处显示的修订更新，请重新读取。
            </Notice>
          ) : null}

          {capability?.notice ? (
            <Notice tone={state.capability === 'direct_only' && !compat && state.effective.mode !== 'direct' ? 'alert' : 'stale'}>
              {capability.notice}
            </Notice>
          ) : null}

          {compat ? (
            <p className="hf-note">
              {host
                ? 'Center 尚未保存策略，在线升级沿用主机本地选择；选择“继承全局”并保存将改为跟随全局。'
                : '尚未保存全局策略：新命令默认直连，已有主机继续使用本地选择。'}
            </p>
          ) : host ? (
            <p className="hf-note">
              {applied
                ? '主机最近一次下载与生效策略一致。'
                : proxyObserved
                  ? '主机最近一次经代理下载，但回报不含代理地址，无法确认所用镜像。'
                  : '保存不等于已应用：主机在下一次在线升级或执行命令时读取，以“实际使用”为准。'}
            </p>
          ) : null}

          {!host ? (
            <section className="up-cache" aria-label="Center 缓存">
              <div className="up-cache__head">
                <span className="up-cache__title">Center 缓存</span>
                {cacheUnavailable ? (
                  <span className="up-cache__err">
                    <span>缓存存储不可用</span>
                    <span className="hf-dim"> · 上限 <MonoDigits>{formatBytes(state.cache.limit_bytes)}</MonoDigits></span>
                  </span>
                ) : (
                  <span className="mono up-cache__val">
                    {formatBytes(state.cache.bytes)} / {formatBytes(state.cache.limit_bytes)}
                  </span>
                )}
              </div>
              {!cacheUnavailable ? (
                <Meter
                  value={state.cache.limit_bytes > 0 ? (state.cache.bytes / state.cache.limit_bytes) * 100 : 0}
                  max={100}
                  tone={state.cache.limit_bytes > 0 && state.cache.bytes / state.cache.limit_bytes > 0.85 ? 'alert' : undefined}
                />
              ) : null}
              <div className="up-cache__meta">
                <span>
                  命中 / 未命中 <MonoDigits>{state.cache.hits}</MonoDigits> / <MonoDigits>{state.cache.misses}</MonoDigits>
                  {cacheRequests > 0 ? <>（<MonoDigits>{Math.round((state.cache.hits / cacheRequests) * 100)}%</MonoDigits>）</> : ' · 尚无请求'}
                </span>
                <span className={cacheError ? 'up-cache__err' : undefined}>
                  最近错误：{cacheError ? CACHE_ERRORS[cacheError] ?? `未识别错误（${cacheError}）` : '无'}
                </span>
              </div>
            </section>
          ) : null}

          <fieldset ref={fieldsetRef} className="up-source__choices" disabled={locked}>
            <legend className="up-source__legend">{host ? '该主机的下载来源' : '全局下载来源'}</legend>
            {choices.map((item) => (
              <label key={item} className={cx('up-source__choice', choice === item && 'is-checked')}>
                <input
                  type="radio"
                  name={`${ids}-choice`}
                  value={item}
                  checked={choice === item}
                  onChange={() => edit({ choice: item, proxy })}
                />
                <span className="up-source__choice-copy">
                  <strong>{item === 'inherit' ? '继承全局' : MODE_COPY[item].label}</strong>
                  <span>
                    {item !== 'inherit'
                      ? MODE_COPY[item].detail
                      : compat
                        ? '明确跟随全局（全局未保存时直连）'
                        : '清除节点覆盖，跟随全局策略'}
                  </span>
                </span>
              </label>
            ))}
            {choice === 'proxy' ? (
              <div className="up-source__proxy">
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
              </div>
            ) : null}
          </fieldset>

          {dirty ? (
            <p className="hf-note" role="status">
              {blocksCommand ? '修改尚未保存；保存或撤销后才能生成命令。' : '修改尚未保存。'}
            </p>
          ) : savedRevision !== null ? (
            <Notice tone="ok">
              <span ref={savedNoticeRef} tabIndex={-1}>已保存（修订 <MonoDigits>{savedRevision}</MonoDigits>）。保存不等于已应用，主机在下一次升级时按新策略下载。</span>
            </Notice>
          ) : null}

          {saveFailure ? <Notice tone="critical">{saveFailure.message}</Notice> : null}
          {readFailure ? <Notice tone="alert">读取失败，仍显示上次结果。{readFailure.message}</Notice> : null}

          <div className="up-source__actions">
            <Button variant="primary" size="sm" disabled={!dirty || Boolean(invalidProxy) || locked} onClick={() => void save()}>
              {saving ? '正在保存…' : '保存下载来源'}
            </Button>
            {dirty ? <Button variant="ghost" size="sm" disabled={locked} onClick={revert}>撤销修改</Button> : null}
            <Button variant="ghost" size="sm" disabled={locked} onClick={load}>
              {loading ? '正在读取…' : dirty ? '重新读取并放弃修改' : '重新读取'}
            </Button>
          </div>

          {state.history.length > 0 ? (
            <details className="up-source__history">
              <summary>最近变更（<MonoDigits>{state.history.length}</MonoDigits>）</summary>
              <ol>
                {state.history.map((entry) => (
                  <li key={`${entry.revision}-${entry.at}`}>
                    <span className="mono hf-dim">#{entry.revision}</span>
                    <span>{entry.policy ? sourceLabel(entry.policy) : '清除节点覆盖（继承全局）'}</span>
                    <span className="hf-dim" title={formatFullTime(entry.at)}>
                      {entry.actor || '未知操作者'} · {formatShortTime(entry.at)}
                    </span>
                  </li>
                ))}
              </ol>
            </details>
          ) : null}
        </>
      )}
    </div>
  )

  if (embedded) {
    return <div className="up-source up-source--embedded">{body}</div>
  }

  return (
    <section className={cx('collapsible-section up-source', open && 'is-open')} aria-labelledby={`${ids}-trigger`}>
      <button
        id={`${ids}-trigger`}
        type="button"
        className="collapsible-section__trigger up-source__trigger"
        aria-expanded={open}
        aria-controls={open ? `${ids}-body` : undefined}
        disabled={disabled && state === null && !open}
        onClick={toggle}
      >
        <Icon name={open ? 'down' : 'right'} size={13} />
        <span className="up-source__title">{title}</span>
        <span className="up-source__summary hf-clip">{summary}</span>
      </button>
      {open ? body : null}
    </section>
  )
}

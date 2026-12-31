import { visualAttrs } from '../ui/visualAttrs'
import { type FormEvent, type KeyboardEvent, lazy, Suspense, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'

import { Icon, type IconName, PageHead, Panel } from '../ui'
import { Button, Modal, TabPanel, Toggle } from '../components/atoms'
import { tabId, tabPanelId } from '../components/atoms/tabIds'
import { PageState } from '../components/PageState'
import { getSettings, updateSettings } from '../lib/api'
import { capabilityFlagsForSession, managementAccessForSession, permanentDeleteSupportedForSession } from '../lib/auth-client'
import { useAuth } from '../lib/auth-context'
import type { SettingsRecord, SettingsUpdateInput } from '../lib/types'
import { AccessManagementSection } from './settings/AccessManagementSection'
import { BackupSettingsSection } from './settings/BackupSettingsSection'
import { DeploymentSettingsSection } from './settings/DeploymentSettingsSection'
import { FeishuFields } from './settings/FeishuSettingsSection'
import { Forbidden, type RestrictedKind } from './settings/Forbidden'
import { FrequencyDefaultsSection } from './settings/FrequencyDefaultsSection'
import { OutageSection, ThresholdSection } from './settings/IncidentDefaultsSection'
import { triggerNumber } from './settings/incidentTriggersModel'
import { IncidentTriggersSection } from './settings/IncidentTriggersSection'
import { IPQualitySettingsSection } from './settings/IPQualitySettingsSection'
import { NotificationSection } from './settings/NotificationSection'
import { comparableSettingsForm } from './settings/overrideRulesModel'
import { OverrideRulesSection } from './settings/OverrideRulesSection'
import { Message } from './settings/parts'
import { RecordTrashSettingsSection } from './settings/RecordTrashSettingsSection'
import { RetentionPolicySection } from './settings/RetentionPolicySection'
import {
  buildFormState,
  buildUpdateInput,
  deploymentSweepSeconds,
  deriveActiveChannels,
  describeError,
  type NotificationChannel,
  readGlobalIncident,
  rebaseSettingsForm,
} from './settings/settingsForm'
import { SubscriptionSettingsSection } from './settings/SubscriptionSettingsSection'
import { TelegramFields } from './settings/TelegramSettingsSection'
import { ThemeSettingsSection } from './settings/ThemeSettingsSection'
import type { SettingsFormState, SettingsIncidentDefaultsForm } from './settings/types'
import './settings/settings.css'

const CenterDiagnosticsSection = lazy(() => import('./settings/CenterDiagnosticsSection').catch(() => ({
  default: () => <PageState kind="error" title="运行诊断组件加载失败" description="请检查网络后重新载入页面，其他设置仍可使用。" action={<Button onClick={() => window.location.reload()}>重新载入</Button>} surface="empty" />,
})))

const ID_BASE = 'settings-sections'
const SETTINGS_TABS = [
  { value: 'appearance', label: '外观', icon: 'sun', starts: false },
  { value: 'notification', label: '通知', icon: 'bell', starts: true },
  { value: 'monitoring', label: '监控策略', icon: 'activity', starts: false },
  { value: 'advanced', label: '覆盖规则', icon: 'filter', starts: false },
  { value: 'subscriptions', label: '订阅', icon: 'card', starts: false },
  { value: 'diagnostics', label: '运行诊断', icon: 'activity', starts: true },
  { value: 'deployment', label: '部署配置', icon: 'server', starts: false },
  { value: 'backup', label: '备份与恢复', icon: 'history', starts: false },
  { value: 'access', label: '用户与权限', icon: 'user', starts: false },
  { value: 'record-trash', label: '回收站', icon: 'trash', starts: false },
] as const satisfies readonly { value: string; label: string; icon: IconName; starts: boolean }[]

const RESTRICTED_TABS: Record<RestrictedKind, true> = { access: true, diagnostics: true, deployment: true, backup: true, 'record-trash': true }
const PENDING_NAMES: Record<RestrictedKind, string> = { access: '用户与权限目录', diagnostics: '运行诊断', deployment: '部署配置', backup: '备份管理', 'record-trash': '回收站策略' }
const MONITORING_PARTS = [['st-outage', '失联判定'], ['st-thresholds', '资源阈值'], ['st-triggers', '触发条件'], ['st-frequency', '采样频率'], ['st-ip-quality', 'IP 质量采集'], ['st-retention', '数据保留']] as const

type SettingsTab = (typeof SETTINGS_TABS)[number]['value']
const SETTINGS_TAB_VALUES = new Set<string>(SETTINGS_TABS.map((tab) => tab.value))

type State = {
  loading: boolean; saving: boolean; error: string | null
  saveError: string | null; saveSuccess: string | null
  settings: SettingsRecord | null; form: SettingsFormState | null
}

function SectionNav({ items, value, onChange }: { items: readonly (typeof SETTINGS_TABS)[number][]; value: SettingsTab; onChange: (tab: SettingsTab) => void }) {
  const listRef = useRef<HTMLDivElement>(null)
  const at = items.findIndex((item) => item.value === value)

  // 切换分区后从新分区的开头看起；窄屏的横向导航只滚动自身，把选中项带入视野。
  const shown = useRef(value)
  useLayoutEffect(() => {
    const nav = listRef.current?.parentElement
    const tab = document.getElementById(tabId(ID_BASE, value))
    if (!nav) return
    if (shown.current !== value) {
      shown.current = value
      const scroller = nav.closest('.hf-scroll')
      if (scroller) scroller.scrollTop = 0
    }
    if (!tab || nav.scrollWidth <= nav.clientWidth) return
    const navBox = nav.getBoundingClientRect(), box = tab.getBoundingClientRect()
    if (box.left < navBox.left) nav.scrollLeft -= navBox.left - box.left
    else if (box.right > navBox.right) nav.scrollLeft += box.right - navBox.right
  }, [value])

  function keys(event: KeyboardEvent, index: number) {
    const next = { ArrowDown: index + 1, ArrowRight: index + 1, ArrowUp: index - 1, ArrowLeft: index - 1, Home: 0, End: items.length - 1 }[event.key]
    if (next === undefined) return
    event.preventDefault()
    const item = items[(next + items.length) % items.length]!
    listRef.current?.querySelector<HTMLElement>(`#${CSS.escape(tabId(ID_BASE, item.value))}`)?.focus()
    onChange(item.value)
  }

  return (
    <div className="st-nav">
      <div ref={listRef} className="st-nav__tabs" role="tablist" aria-label="系统设置分区" aria-orientation="vertical">
        {items.map((item, index) => (
          <button
            key={item.value}
            id={tabId(ID_BASE, item.value)}
            type="button"
            role="tab"
            className={item.starts ? 'st-nav__tab starts' : 'st-nav__tab'}
            {...visualAttrs({ order: index * 2 })}
            aria-controls={tabPanelId(ID_BASE, item.value)}
            aria-selected={index === at}
            tabIndex={index === Math.max(at, 0) ? 0 : -1}
            onClick={() => onChange(item.value)}
            onKeyDown={(event) => keys(event, index)}
          >
            <Icon name={item.icon} size={16} />{item.label}
          </button>
        ))}
      </div>
      {value === 'monitoring' ? <MonitoringIndex order={at * 2 + 1} /> : null}
    </div>
  )
}

function scrollBehavior(): ScrollBehavior {
  return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth'
}

/** 保存被校验拦下时，把第一处有问题的输入带到眼前并聚焦，便于直接改正。 */
function revealInvalid() {
  const field = document.querySelector<HTMLElement>('.st-content [aria-invalid=true], .st-content .st-rule.is-invalid .st-rule__open')
  field?.scrollIntoView?.({ block: 'center', behavior: scrollBehavior() })
  field?.focus({ preventScroll: true })
}

/** 监控策略较长：在导航里列出各块，并随滚动标出当前位置。 */
function MonitoringIndex({ order }: { order: number }) {
  const [current, setCurrent] = useState<string>(MONITORING_PARTS[0][0])
  const ref = useRef<HTMLElement>(null)
  useEffect(() => {
    const scroller = ref.current?.closest('.hf-scroll')
    if (!scroller) return
    const update = () => {
      const top = scroller.getBoundingClientRect().top + 140
      const ended = scroller.scrollTop > 0 && scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 4
      const passed = MONITORING_PARTS.filter(([id]) => (document.getElementById(id)?.getBoundingClientRect().top ?? Infinity) <= top)
      setCurrent((ended ? MONITORING_PARTS.at(-1)! : passed.at(-1) ?? MONITORING_PARTS[0])[0])
    }
    scroller.addEventListener('scroll', update, { passive: true })
    return () => scroller.removeEventListener('scroll', update)
  }, [])
  return (
    <nav ref={ref} className="st-nav__parts" {...visualAttrs({ order })} aria-label="监控策略分块">
      {MONITORING_PARTS.map(([id, label]) => (
        <button key={id} type="button" aria-current={id === current ? 'location' : undefined} onClick={() => document.getElementById(id)?.scrollIntoView({ block: 'start', behavior: scrollBehavior() })}>{label}</button>
      ))}
    </nav>
  )
}

export function SettingsPage() {
  const auth = useAuth()
  const canManage = managementAccessForSession(auth)
  const recordsEnabled = capabilityFlagsForSession(auth).records
  const capabilityPending = auth.loading || auth.status === 'loading'
  const [searchParams, setSearchParams] = useSearchParams()
  const [state, setState] = useState<State>({
    loading: true, saving: false, error: null, saveError: null, saveSuccess: null, settings: null, form: null,
  })
  const rawTab = searchParams.get('tab')
  const activeTab: SettingsTab = rawTab && SETTINGS_TAB_VALUES.has(rawTab) ? (rawTab as SettingsTab) : 'appearance'
  // 回收站策略只给可管理账号，并随记录功能开关一起隐藏。
  const visibleTabs = SETTINGS_TABS.filter((tab) => (
    tab.value === 'record-trash' ? canManage && recordsEnabled : canManage || !Object.hasOwn(RESTRICTED_TABS, tab.value)
  ))
  const [modalState, setModalState] = useState<'closed' | 'select' | 'configure-telegram' | 'configure-feishu'>('closed')
  const [channelDraft, setChannelDraft] = useState<SettingsFormState | null>(null)
  const [activeChannels, setActiveChannels] = useState<Set<NotificationChannel>>(new Set())
  const [unsavedOpen, setUnsavedOpen] = useState(false)
  const [restoreOpen, setRestoreOpen] = useState(false)
  const [reloadSeq, setReloadSeq] = useState(0)
  const [rejectedSaves, setRejectedSaves] = useState(0)
  const pendingTabRef = useRef<SettingsTab | null>(null)
  const draftVersionRef = useRef(0)
  const saveRequestRef = useRef(0)
  // 当前有效的 GET /api/settings 读取。依赖它的分区之间切换复用同一次读取；只有显式重试（reloadSeq）或卸载才作废它。
  const settingsReadRef = useRef<{ seq: number } | null>(null)
  const formRef = useRef<SettingsFormState | null>(null)
  const saveButtonRef = useRef<HTMLButtonElement>(null)
  formRef.current = state.form
  const systemSettingsLoaded = state.settings !== null
  const persisted = !state.settings || state.settings.settings_source === 'database'
  const systemTabActive = activeTab !== 'subscriptions' && !Object.hasOwn(RESTRICTED_TABS, activeTab)
  const persistedSystemTab = activeTab === 'notification' || activeTab === 'monitoring' || activeTab === 'advanced'
  const unpersistedDefaults = persistedSystemTab && !persisted

  const isDirty =
    !!state.settings &&
    !!state.form &&
    JSON.stringify(comparableSettingsForm(buildFormState(state.settings))) !== JSON.stringify(comparableSettingsForm(state.form))

  const canSave = isDirty || unpersistedDefaults

  useEffect(() => () => { settingsReadRef.current = null }, [])

  useEffect(() => {
    if (!systemTabActive || systemSettingsLoaded || settingsReadRef.current?.seq === reloadSeq) return
    const read = { seq: reloadSeq }
    settingsReadRef.current = read
    setState((current) => ({ ...current, loading: true, error: null }))
    getSettings()
      .then((settings) => {
        if (settingsReadRef.current !== read) return
        const form = buildFormState(settings)
        setState({ loading: false, saving: false, error: null, saveError: null, saveSuccess: null, settings, form })
        setActiveChannels(deriveActiveChannels(settings, form))
      })
      .catch((err: unknown) => {
        if (settingsReadRef.current !== read) return
        setState({ loading: false, saving: false, error: describeError(err, '加载设置失败'), saveError: null, saveSuccess: null, settings: null, form: null })
      })
  }, [systemTabActive, systemSettingsLoaded, reloadSeq])

  useEffect(() => () => { saveRequestRef.current += 1 }, [])

  const systemSettings = state.settings
  const systemForm = state.form
  const restrictedTab = Object.hasOwn(RESTRICTED_TABS, activeTab) ? activeTab as RestrictedKind : null

  function retrySettings() {
    setReloadSeq((seq) => seq + 1)
  }

  function applyLoadedChannels(settings: SettingsRecord, form: SettingsFormState) {
    setActiveChannels(deriveActiveChannels(settings, form))
  }
  function patchForm(updater: (f: SettingsFormState) => SettingsFormState) {
    draftVersionRef.current += 1
    setState((c) => ({ ...c, form: c.form ? updater(c.form) : c.form, saveError: null, saveSuccess: null }))
  }
  function patchIncident(patch: Partial<SettingsIncidentDefaultsForm>) {
    patchForm((form) => ({ ...form, incidentDefaults: { ...form.incidentDefaults, ...patch } }))
  }
  function closeModal() { setChannelDraft(null); setModalState('closed') }
  function backToSelect() { setChannelDraft(null); setModalState('select') }
  function openChannelConfig(ch: NotificationChannel) {
    if (!state.form || !state.settings) return
    const base = ch === 'telegram'
      ? { ...state.form, telegramMode: 'override' as const, telegramBotToken: '', telegramChatId: state.settings.telegram.chat_id }
      : state.form
    setChannelDraft(base)
    setModalState(ch === 'telegram' ? 'configure-telegram' : 'configure-feishu')
  }
  function patchDraft(updater: (f: SettingsFormState) => SettingsFormState) {
    setChannelDraft((draft) => {
      const base = draft ?? state.form
      return base ? updater(base) : draft
    })
  }
  function confirmChannel(ch: NotificationChannel) {
    draftVersionRef.current += 1
    setState((c) => ({ ...c, form: channelDraft ?? c.form, saveError: null, saveSuccess: null }))
    setActiveChannels((p) => new Set(p).add(ch)); closeModal()
  }
  function applyTab(tab: SettingsTab) {
    const next = new URLSearchParams(searchParams)
    if (tab === 'appearance') next.delete('tab')
    else next.set('tab', tab)
    setSearchParams(next, { replace: true })
  }
  function restoreTelegramDraft(form: SettingsFormState): SettingsFormState {
    return {
      ...form,
      telegramMode: 'inherit',
      telegramBotToken: '',
      telegramChatId: state.settings?.telegram.deployment.chat_id ?? '',
    }
  }
  function confirmTelegramRestore() {
    if (modalState !== 'closed') setChannelDraft((draft) => (draft ? restoreTelegramDraft(draft) : draft))
    else patchForm(restoreTelegramDraft)
    setRestoreOpen(false)
  }
  function setSweepMode(mode: SettingsFormState['incidentSweepMode']) {
    if (!state.settings || state.form?.incidentSweepMode === mode) return
    // Inherit already renders deployment seconds read-only. Keep the override draft so switching back restores it.
    patchForm((form) => ({ ...form, incidentSweepMode: mode }))
  }

  async function saveSettings(): Promise<boolean> {
    if (!state.settings || !state.form) {
      setState((c) => ({ ...c, saveError: '系统设置尚未加载完成', saveSuccess: null }))
      return false
    }
    let payload: SettingsUpdateInput
    try { payload = buildUpdateInput(state.form, state.settings) }
    catch (err) {
      setState((c) => ({ ...c, saveError: describeError(err, '校验失败'), saveSuccess: null }))
      setRejectedSaves((count) => count + 1)
      return false
    }
    const submittedForm = structuredClone(state.form)
    const version = draftVersionRef.current
    const request = ++saveRequestRef.current
    setState((c) => ({ ...c, saving: true, saveError: null, saveSuccess: null }))
    try {
      const updated = await updateSettings(payload)
      if (request !== saveRequestRef.current) return false
      if (draftVersionRef.current !== version) {
        const responseForm = buildFormState(updated)
        const form = rebaseSettingsForm(submittedForm, formRef.current ?? submittedForm, responseForm)
        setState((c) => ({ ...c, saving: false, settings: updated, form, saveError: null, saveSuccess: null }))
        applyLoadedChannels(updated, form)
        return false
      }
      const form = buildFormState(updated)
      setState((c) => ({ ...c, saving: false, settings: updated, form, saveError: null, saveSuccess: '设置已保存' }))
      applyLoadedChannels(updated, form)
      return true
    } catch (err) {
      if (request !== saveRequestRef.current) return false
      setState((c) => ({ ...c, saving: false, saveError: describeError(err, '保存失败'), saveSuccess: null }))
      return false
    }
  }

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    // 没有改动时按 Enter 不重复提交。
    if (canSave) void saveSettings()
  }

  function requestTab(tab: SettingsTab) {
    if (tab === activeTab) return
    if (systemTabActive && isDirty) {
      pendingTabRef.current = tab
      setUnsavedOpen(true)
      return
    }
    applyTab(tab)
  }

  async function confirmSaveAndLeave() {
    const target = pendingTabRef.current
    setUnsavedOpen(false)
    pendingTabRef.current = null
    const ok = await saveSettings()
    if (ok && target) applyTab(target)
  }

  function discardChanges() {
    if (!state.settings) return
    draftVersionRef.current += 1
    const form = buildFormState(state.settings)
    setState((c) => ({ ...c, form, saveError: null, saveSuccess: null }))
    setActiveChannels(deriveActiveChannels(state.settings, form))
  }

  function discardAndLeave() {
    const target = pendingTabRef.current
    setUnsavedOpen(false)
    pendingTabRef.current = null
    discardChanges()
    if (target) applyTab(target)
  }

  // 放在 effect 里：从“保存并切换”弹窗触发时，先等弹窗归还焦点。
  useEffect(() => {
    if (rejectedSaves > 0) revealInvalid()
  }, [rejectedSaves])

  // 提交期间保存按钮被禁用，焦点会落到 body；请求失败后还给按钮。
  useEffect(() => {
    if (state.saveError && document.activeElement === document.body) saveButtonRef.current?.focus()
  }, [state.saveError])

  const kind = restrictedTab && !canManage ? restrictedTab : null
  return (
    <div className="hf-page st-page">
      <PageHead title="系统设置" meta={unpersistedDefaults ? <span>尚未写入数据库，当前显示程序默认值</span> : null} />
      <SectionNav items={visibleTabs} value={activeTab} onChange={requestTab} />
      <div className="st-content">
        {kind ? (
          capabilityPending ? <PageState kind="loading" title="正在确认管理能力…" surface="empty" compact />
            : auth.status === 'error' ? (
              <PageState
                kind="error"
                title="能力读取失败"
                description={`暂时无法确认管理能力，不会打开${PENDING_NAMES[kind]}。`}
                action={<button type="button" className="btn sm secondary" onClick={() => void auth.retry()}>重试</button>}
                surface="empty"
                compact
              />
            ) : <Forbidden kind={kind} />
        ) : (
          <TabPanel idBase={ID_BASE} value={activeTab} key={activeTab} className="st-section">
            {activeTab === 'access' ? <AccessManagementSection />
              : activeTab === 'diagnostics' ? (
                <Suspense fallback={<PageState kind="loading" title="正在加载诊断…" compact />}>
                  <CenterDiagnosticsSection />
                </Suspense>
              )
              : activeTab === 'deployment' ? <DeploymentSettingsSection />
                : activeTab === 'backup' ? <BackupSettingsSection />
                  : activeTab === 'subscriptions' ? <SubscriptionSettingsSection />
                    : activeTab === 'appearance' ? <ThemeSettingsSection />
                      : activeTab === 'record-trash' ? (
                        recordsEnabled ? <RecordTrashSettingsSection permanentDeleteSupported={permanentDeleteSupportedForSession(auth)} />
                          : <Panel title="记录功能未启用"><p className="st-foot">当前部署未启用运维记录，回收站策略不会打开。</p></Panel>
                      ) : state.loading ? <PageState kind="loading" title="正在加载设置…" surface="empty" />
                        : state.error || !systemSettings || !systemForm ? (
                          <PageState kind="error" title="设置不可用" description={state.error ?? '未获取到设置数据'} action={<Button size="sm" onClick={retrySettings}>重试</Button>} surface="empty" />
                        ) : (
                          <form id="st-system-form" className="st-stack" onSubmit={handleSubmit} noValidate>
                            {activeTab === 'notification' ? (
                              <NotificationSection
                                settings={systemSettings}
                                form={systemForm}
                                channels={activeChannels}
                                onChange={(patch) => patchForm((form) => ({ ...form, ...patch }))}
                                onIncident={patchIncident}
                                onRequestRestore={() => setRestoreOpen(true)}
                                onAdd={() => { setChannelDraft(null); setModalState('select') }}
                              />
                            ) : activeTab === 'monitoring' ? (
                              <>
                                <OutageSection
                                  value={systemForm.incidentDefaults}
                                  sweepMode={systemForm.incidentSweepMode}
                                  sweepSource={systemSettings.incident_sweep.source}
                                  deploymentSeconds={deploymentSweepSeconds(systemSettings)}
                                  onChange={patchIncident}
                                  onSweepModeChange={setSweepMode}
                                />
                                <ThresholdSection
                                  value={systemForm.incidentDefaults}
                                  iowaitFloor={systemForm.triggers && triggerNumber(systemForm.triggers, 'resource.iowait_notice_floor_pct')}
                                  onChange={patchIncident}
                                />
                                <IncidentTriggersSection
                                  value={systemForm.triggers}
                                  iowaitWarning={systemForm.incidentDefaults.iowaitWarningPct}
                                  onChange={(patch) => patchForm((f) => ({ ...f, triggers: f.triggers && { ...f.triggers, ...patch } }))}
                                />
                                <FrequencyDefaultsSection
                                  hostSampleFrequencyTier={systemForm.hostSampleFrequencyTier}
                                  probeFrequencyDefaults={systemForm.probeFrequencyDefaults}
                                  onHostSampleFrequencyChange={(v) => patchForm((f) => ({ ...f, hostSampleFrequencyTier: v }))}
                                  onProbeFrequencyDefaultsChange={(patch) => patchForm((f) => ({ ...f, probeFrequencyDefaults: { ...f.probeFrequencyDefaults, ...patch } }))}
                                />
                                <IPQualitySettingsSection
                                  value={systemForm.ipQuality}
                                  sources={systemSettings.ip_quality_settings.sources}
                                  onChange={(patch) => patchForm((f) => ({ ...f, ipQuality: { ...f.ipQuality, ...patch } }))}
                                />
                                <RetentionPolicySection
                                  value={systemForm.retentionPolicy}
                                  saved={systemSettings.retention_policy.aggregate_layer_days}
                                  onChange={(patch) => patchForm((f) => ({ ...f, retentionPolicy: { ...f.retentionPolicy, ...patch } }))}
                                />
                              </>
                            ) : (
                              <OverrideRulesSection
                                monitoringInstanceLabelOverrides={systemForm.monitoringInstanceLabelOverrides}
                                targetTypeOverrides={systemForm.targetTypeOverrides}
                                targetLabelOverrides={systemForm.targetLabelOverrides}
                                globalHostFrequency={systemForm.hostSampleFrequencyTier}
                                globalProbeDefaults={systemForm.probeFrequencyDefaults}
                                globalIncident={readGlobalIncident(systemForm, deploymentSweepSeconds(systemSettings))}
                                onChange={(patch) => patchForm((f) => ({ ...f, ...patch }))}
                              />
                            )}
                          </form>
                        )}
          </TabPanel>
        )}
        {systemTabActive && systemForm && (canSave || state.saving || state.saveError || state.saveSuccess) ? (
          <div className="st-savebar">
            {state.saveError ? <Message tone="error">{state.saveError}</Message>
              : state.saveSuccess ? <Message tone="success">{state.saveSuccess}</Message>
                : isDirty ? <span>有未保存的修改</span>
                  : unpersistedDefaults ? <span>当前为程序默认值，尚未写入数据库</span>
                    : <span>正在保存设置…</span>}
            {isDirty ? (
              <button type="button" className="btn ghost" disabled={state.saving} onClick={discardChanges}>放弃</button>
            ) : null}
            {canSave || state.saving ? (
              <button
                ref={saveButtonRef}
                className="btn primary"
                disabled={state.saving}
                {...(persistedSystemTab ? { type: 'submit', form: 'st-system-form' } : { type: 'button', onClick: () => void saveSettings() })}
              >
                {state.saving ? '保存中…' : '保存设置'}
              </button>
            ) : null}
          </div>
        ) : null}
      </div>

      {systemSettings && systemForm ? (
        <Modal
          open={modalState !== 'closed'}
          onClose={closeModal}
          title={modalState === 'configure-telegram' ? '配置 Telegram' : modalState === 'configure-feishu' ? '配置飞书' : '新增通知渠道'}
          footer={modalState === 'configure-telegram' || modalState === 'configure-feishu' ? (
            <>
              <button type="button" className="btn ghost" onClick={backToSelect}>返回</button>
              <button type="button" className="btn primary" onClick={() => confirmChannel(modalState === 'configure-telegram' ? 'telegram' : 'feishu')}>添加并编辑</button>
            </>
          ) : null}
        >
          {modalState === 'select' ? (
            <div className="st-choices">
              <button type="button" className="st-choice" aria-label="Telegram" disabled={activeChannels.has('telegram')} onClick={() => openChannelConfig('telegram')}>
                <b>Telegram</b><small>{activeChannels.has('telegram') ? '已添加' : '通过 Telegram Bot 推送异常事件与订阅提醒'}</small>
              </button>
              <button type="button" className="st-choice" aria-label="飞书 (Feishu)" disabled={activeChannels.has('feishu')} onClick={() => openChannelConfig('feishu')}>
                <b>飞书</b><small>{activeChannels.has('feishu') ? '已添加' : '通过飞书群 Webhook 推送异常事件与订阅提醒'}</small>
              </button>
            </div>
          ) : (
            <div className="st-form">
              {modalState === 'configure-telegram' ? (
                <TelegramFields settings={systemSettings.telegram} form={channelDraft ?? systemForm} onRequestRestore={() => setRestoreOpen(true)} onChange={(patch) => patchDraft((form) => ({ ...form, ...patch }))} />
              ) : (
                <>
                  <div className="st-switch"><b>启用飞书通知</b><Toggle label="启用飞书通知" checked={(channelDraft ?? systemForm).feishuEnabled} onChange={(feishuEnabled) => patchDraft((form) => ({ ...form, feishuEnabled }))} /></div>
                  <FeishuFields settings={systemSettings.feishu} form={channelDraft ?? systemForm} onChange={(patch) => patchDraft((form) => ({ ...form, ...patch }))} />
                </>
              )}
            </div>
          )}
        </Modal>
      ) : null}

      <Modal
        open={restoreOpen}
        onClose={() => setRestoreOpen(false)}
        title="恢复部署配置"
        size="sm"
        dialogRole="alertdialog"
        footer={(
          <>
            <button type="button" className="btn ghost" onClick={() => setRestoreOpen(false)}>取消</button>
            <button type="button" className="btn primary" onClick={confirmTelegramRestore}>确认恢复</button>
          </>
        )}
      >
        <p>保存后清除页面覆盖，重新使用部署配置。</p>
      </Modal>

      <Modal
        open={unsavedOpen}
        onClose={() => setUnsavedOpen(false)}
        title="未保存的修改"
        size="sm"
        footer={(
          <>
            <button type="button" className="btn ghost st-push" onClick={discardAndLeave}>不保存</button>
            <button type="button" className="btn ghost" onClick={() => setUnsavedOpen(false)}>取消</button>
            <button type="button" className="btn primary" onClick={() => void confirmSaveAndLeave()} disabled={state.saving}>{state.saving ? '保存中…' : '保存并切换'}</button>
          </>
        )}
      >
        <p>当前分区有未保存的修改，切换后将丢失。</p>
      </Modal>
    </div>
  )
}

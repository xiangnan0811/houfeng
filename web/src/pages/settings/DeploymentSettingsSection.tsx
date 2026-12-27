import { Fragment, useEffect, useState } from 'react'

import { Icon, Panel, SearchField, Views } from '../../ui'
import { PageState } from '../../components/PageState'
import { Forbidden } from './Forbidden'
import { ApiError, getDeploymentSettings } from '../../lib/api'
import type {
  DeploymentSettingGroup,
  DeploymentSettingItem,
} from '../../lib/types'

type LoadState = {
  loading: boolean
  error: string | null
  forbidden: boolean
  items: DeploymentSettingItem[] | null
}

const INITIAL_STATE: LoadState = {
  loading: true,
  error: null,
  forbidden: false,
  items: null,
}

const GROUP_ORDER: readonly DeploymentSettingGroup[] = [
  'process',
  'database',
  'notifications',
  'monitoring',
  'authentication',
  'records',
  'storage',
]

const GROUP_LABELS: Record<DeploymentSettingGroup, string> = {
  process: '进程',
  database: '数据库',
  notifications: '通知',
  monitoring: '监控',
  authentication: '认证',
  records: '记录',
  storage: '存储',
}

const KEY_LABELS: Record<string, string> = {
  HOUFENG_HTTP_ADDR: '监听地址',
  HOUFENG_WEB_DIST_DIR: '前端静态目录',
  HOUFENG_PUBLIC_BASE_URL: '公开访问地址',
  HOUFENG_LOG_FILE: '日志文件',
  HOUFENG_TRUSTED_PROXIES: '受信任代理',
  HOUFENG_DATABASE_URL: '数据库连接',
  HOUFENG_DATABASE_REQUIRE_TLS: '数据库要求 TLS',
  HOUFENG_TELEGRAM_BOT_TOKEN: 'Telegram Bot Token',
  HOUFENG_TELEGRAM_CHAT_ID: 'Telegram Chat ID',
  HOUFENG_INCIDENT_SWEEP_INTERVAL: '异常扫描间隔',
  HOUFENG_INITIAL_USERNAME: '初始用户名',
  HOUFENG_INITIAL_DISPLAY_NAME: '初始显示名',
  HOUFENG_INITIAL_PASSWORD: '初始密码',
  HOUFENG_SESSION_TTL: '会话有效期',
  HOUFENG_SESSION_HMAC_KEY: '会话签名密钥',
  HOUFENG_PASSWORD_BCRYPT_COST: '密码哈希成本',
  HOUFENG_RECORDS_ENABLED: '记录功能',
  HOUFENG_RECORD_PERMANENT_DELETE_ENABLED: '永久删除',
  HOUFENG_RECORD_INSTANCE_ID: '记录实例 ID',
  HOUFENG_RECORD_DEPLOYMENT_ID: '记录部署 ID',
  HOUFENG_RECORD_INSTANCE_KIND: '记录实例类型',
  HOUFENG_RECORD_INSTANCE_CAPABILITY: '记录实例能力',
  HOUFENG_PORTABILITY_ENABLED: '导入导出',
  HOUFENG_COMPARISON_ENABLED: '横向比较',
  HOUFENG_COMPARISON_INTENT_KEY_ID: '比较意图密钥 ID',
  HOUFENG_COMPARISON_ADMISSION_BUDGET_BYTES: '比较准入预算',
  HOUFENG_COMPARISON_INTENT_KEYRING: '比较意图密钥环',
  HOUFENG_ATTACHMENT_BLOB_BACKEND: '附件存储后端',
  HOUFENG_ATTACHMENT_BLOB_ROOT: '附件本地目录',
  HOUFENG_ATTACHMENT_S3_ENDPOINT: '附件 S3 端点',
  HOUFENG_ATTACHMENT_S3_BUCKET: '附件 S3 存储桶',
  HOUFENG_ATTACHMENT_S3_SECURE: '附件 S3 使用 TLS',
  HOUFENG_ATTACHMENT_S3_ACCESS_KEY: '附件 S3 访问密钥',
  HOUFENG_ATTACHMENT_S3_SECRET_KEY: '附件 S3 秘密密钥',
  HOUFENG_CLAMAV_NETWORK: 'ClamAV 网络',
  HOUFENG_CLAMAV_ADDRESS: 'ClamAV 地址',
  HOUFENG_CLAMAV_DIAL_TIMEOUT: 'ClamAV 连接超时',
  HOUFENG_CLAMAV_OPERATION_TIMEOUT: 'ClamAV 操作超时',
  HOUFENG_CLAMAV_CHUNK_SIZE: 'ClamAV 分块大小',
  HOUFENG_CLAMAV_RESPONSE_LIMIT: 'ClamAV 响应上限',
  HOUFENG_CONTENT_PROCESSOR_MAX_ATTEMPTS: '内容处理最大尝试',
  HOUFENG_DELETION_WITNESS_DATABASE_URL: '删除见证数据库',
  HOUFENG_RECORD_DELETION_KEY_FILE: '记录删除密钥文件',
  HOUFENG_BACKUP_HMAC_KEY_FILE: '备份校验密钥文件',
}

function sourceLabel(source: string): string {
  if (source === 'environment') return '环境变量'
  if (source === 'file') return '文件'
  if (source === 'default') return '程序默认'
  if (source === 'unset') return '未设置'
  return source
}

function applicationLabel(application: string): string {
  if (application === 'startup') return '启动时生效'
  if (application === 'bootstrap_only') return '仅初始化'
  if (application === 'fallback') return '部署回退'
  if (application === 'inactive') return '当前未生效'
  if (application === 'reservation_only') return '仅保留'
  return application
}

function applicationNote(application: string): string | null {
  if (application === 'bootstrap_only') return '仅在用户库为空时初始化，不代表当前账号或密码。'
  if (application === 'fallback') return '这是启动时的部署回退值。页面覆盖或停用后，以通知和监控策略中的有效设置为准。'
  if (application === 'inactive') return '当前未加载，这里的值不代表正在生效。'
  if (application === 'reservation_only') return '仅标记保留路径，运行组件尚未加载这项密钥。'
  return null
}

function valueText(item: DeploymentSettingItem): string {
  if (item.sensitive || item.value == null || item.value.trim() === '') {
    return item.configured ? '已配置' : '未配置'
  }
  if (item.value === 'true') return '是'
  if (item.value === 'false') return '否'
  return item.value
}

function groupedItems(items: readonly DeploymentSettingItem[]): Array<{ group: string; label: string; items: DeploymentSettingItem[] }> {
  const known = new Set<string>(GROUP_ORDER)
  const groups: Array<{ group: string; label: string; items: DeploymentSettingItem[] }> = GROUP_ORDER.map((group) => ({
    group,
    label: GROUP_LABELS[group],
    items: items.filter((item) => item.group === group),
  })).filter((group) => group.items.length > 0)
  const extras = new Map<string, DeploymentSettingItem[]>()
  for (const item of items) {
    if (known.has(item.group)) continue
    const current = extras.get(item.group) ?? []
    current.push(item)
    extras.set(item.group, current)
  }
  for (const [group, groupItems] of extras) {
    groups.push({ group, label: group, items: groupItems })
  }
  return groups
}

export function DeploymentSettingsSection() {
  const [reloadKey, setReloadKey] = useState(0)
  const [state, setState] = useState<LoadState>(INITIAL_STATE)
  const [group, setGroup] = useState('all')
  const [query, setQuery] = useState('')
  const [onlySet, setOnlySet] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    let cancelled = false
    getDeploymentSettings(controller.signal)
      .then((snapshot) => {
        if (cancelled) return
        setState({ loading: false, error: null, forbidden: false, items: snapshot.items })
      })
      .catch((error: unknown) => {
        if (cancelled || controller.signal.aborted) return
        if (error instanceof ApiError && error.status === 403) {
          setState({ loading: false, error: null, forbidden: true, items: null })
          return
        }
        setState({ loading: false, error: '部署配置暂时无法读取。', forbidden: false, items: null })
      })
    return () => {
      cancelled = true
      controller.abort()
    }
  }, [reloadKey])

  if (state.loading) {
    return <PageState kind="loading" title="正在加载部署配置…" surface="empty" compact />
  }
  if (state.forbidden) return <Forbidden kind="deployment" />
  if (state.error || !state.items) {
    return (
      <PageState
        kind="error"
        title="部署配置不可用"
        description={state.error ?? '部署配置暂时无法读取。'}
        action={<button type="button" className="btn sm secondary" onClick={() => {
          setState(INITIAL_STATE)
          setReloadKey((key) => key + 1)
        }}>重试</button>}
        surface="empty"
        compact
      />
    )
  }

  const groups = groupedItems(state.items)
  const words = query.trim().toLowerCase()
  const shown = groups
    .filter((entry) => group === 'all' || entry.group === group)
    .map((entry) => ({ ...entry, items: entry.items.filter((item) => (!onlySet || item.configured)
      && (words === '' || `${KEY_LABELS[item.key] ?? ''} ${item.key} ${valueText(item)}`.toLowerCase().includes(words))) }))
    .filter((entry) => entry.items.length > 0)
  const notes = [...new Set(state.items.map((item) => item.application))].filter((application) => applicationNote(application) !== null)

  return (
    <Panel flush title="部署输入" count={state.items.length} meta="本次进程启动时读到的值，修改后需要重启才会反映到这里" action={<SearchField label="搜索部署配置" placeholder="名称、变量或值" value={query} onChange={setQuery} />}>
      {groups.length === 0 ? <PageState kind="empty" title="没有可展示的部署输入" surface="empty" compact /> : (
        <>
          <div className="hf-toolbar">
            <Views label="配置分组" value={group} onChange={setGroup} items={[{ value: 'all', label: '全部' }, ...groups.map((entry) => ({ value: entry.group, label: entry.label, count: entry.items.length }))]} />
            <label className="st-check"><input type="checkbox" checked={onlySet} onChange={(event) => setOnlySet(event.target.checked)} />只看已配置</label>
          </div>
          {shown.length === 0 ? (
            <PageState kind="empty" title="没有匹配的配置" action={<button type="button" className="btn sm secondary" onClick={() => { setQuery(''); setGroup('all'); setOnlySet(false) }}>清除条件</button>} surface="empty" compact />
          ) : (
            <table className="st-deploy">
              <colgroup><col width={'39%'} /><col /><col width={104} /><col width={116} /></colgroup>
              <thead><tr>{['名称', '值', '来源', '生效方式'].map((name) => <th key={name} scope="col"><span className="visually-hidden">{name}</span></th>)}</tr></thead>
              <tbody>
                {shown.map((entry) => (
                  <Fragment key={entry.group}>
                    <tr className="st-deploy__group"><th colSpan={4} scope="colgroup"><h3>{entry.label}</h3></th></tr>
                    {entry.items.map((item) => {
                      const plain = !item.sensitive && item.value != null && item.value.trim() !== ''
                      return (
                        <tr key={item.key} className={item.configured || plain ? undefined : 'is-unset'}>
                          <th scope="row">
                            {KEY_LABELS[item.key]
                              ? <>{KEY_LABELS[item.key]}<code title={item.key}>{item.key}</code></>
                              : <code className="st-deploy__key-only" title={item.key}>{item.key}</code>}
                          </th>
                          <td className={plain ? 'st-deploy__value' : undefined}>{item.sensitive && item.configured ? <span className="st-secret"><Icon name="lock" size={12} />{valueText(item)}</span> : valueText(item)}</td>
                          <td>{sourceLabel(item.source)}</td>
                          <td title={applicationNote(item.application) ?? undefined}>{applicationLabel(item.application)}</td>
                        </tr>
                      )
                    })}
                  </Fragment>
                ))}
              </tbody>
            </table>
          )}
          <dl className="st-legend">
            {notes.map((application) => <div key={application}><dt>{applicationLabel(application)}</dt><dd>{applicationNote(application)}</dd></div>)}
            <div><dt>编排参数</dt><dd>部署编排参数请在部署文件查看。</dd></div>
          </dl>
        </>
      )}
    </Panel>
  )
}

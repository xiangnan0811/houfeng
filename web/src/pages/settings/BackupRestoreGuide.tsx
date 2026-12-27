import { type ReactNode, useId, useState } from 'react'
import { Modal, SegmentedControl } from '../../components/atoms'
import { type BackupArchive, backupDownloadPath } from '../../lib/backupApi'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { BACKUP_KIND_LABELS, formatBeijingTime } from './backupPresentation'
import { Message } from './parts'

export type RestoreSource = 'local' | 'imported'

const SOURCE_ITEMS = [
  { value: 'local', label: '本机备份记录' },
  { value: 'imported', label: '导入的备份文件' },
] as const

/** 只接受规范的绝对路径：不含 . / .. 段、重复或结尾斜杠和控制字符，且不是根目录。 */
function pathError(value: string, label: string): string | null {
  if (value === '') return null
  if (!value.startsWith('/')) return `${label}须为绝对路径。`
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f]/.test(value)) return `${label}不能包含控制字符。`
  const segments = value.slice(1).split('/')
  if (value === '/' || segments.some((segment) => segment === '' || segment === '.' || segment === '..')) {
    return `${label}须为规范路径，不能是根目录或包含空段、.、..。`
  }
  return null
}

function shellQuote(value: string): string {
  return /^[A-Za-z0-9_./@%+=:,-]+$/.test(value) ? value : `'${value.replaceAll("'", `'\\''`)}'`
}

function CommandBlock({ label, command }: { label: string; command: string }) {
  const { copy, copied } = useCopyToClipboard()
  return (
    <div className="st-command">
      <pre className="st-code" tabIndex={0} aria-label={label}>{command}</pre>
      <button type="button" className="btn sm secondary" aria-label={`复制${label}`} onClick={() => void copy(command)}>
        {copied ? '已复制' : '复制'}
      </button>
    </div>
  )
}

/** 镜像清单中 build 字段即创建备份时运行的 Houfeng 镜像 ID。 */
function inventoryCommand(directory: string, name?: string): string {
  const files = name ? shellQuote(`${directory}/${name}.images`) : `${shellQuote(directory)}/*.age.images`
  return [
    `for file in ${files}; do`,
    `  ref=$(grep -Ex '[0-9a-f]{64}' "$file") || continue`,
    `  printf '%s  ' "\${file%.images}"`,
    `  grep -Eo '"build":"sha256:[0-9a-f]{64}"' ${shellQuote(directory + '/recovery-images')}/"$ref.json"`,
    'done',
  ].join('\n')
}

function extractCommand(imagesDirectory: string): string {
  return [
    "image='sha256:请替换为清单中的镜像ID'",
    'install -d -m 0700 /root/houfeng-recovery && cd /root/houfeng-recovery && (',
    '  set -e',
    `  tar=${shellQuote(imagesDirectory)}/"\${image#sha256:}.tar"`,
    '  if ! docker image inspect "$image" >/dev/null 2>&1; then',
    `    printf '%s  %s\\n' "$(cat "$tar.sha256")" "$tar" | sha256sum -c -`,
    '    docker load --input "$tar"',
    '  fi',
    '  docker image inspect "$image" >/dev/null',
    '  container=$(docker create --network none --entrypoint /bin/false "$image")',
    `  trap 'docker rm "$container"' EXIT`,
    '  docker cp "$container:/usr/local/bin/houfeng-restore" ./houfeng-restore',
    ')',
  ].join('\n')
}

const STEPS = ['准备导出目录', '填写目标目录', '取得恢复程序', '打开恢复向导', '隔离旧主机'] as const

function Files({ children }: { children: ReactNode }) {
  return <ul className="st-files">{children}</ul>
}

/** 灾难恢复向导：一次只看一步，填写的目录在关闭后保留。私钥只在目标主机的向导中使用，本页面不接收、不保存。 */
export function BackupRestoreGuide({ open, onClose, archives, selectedId, onSelect, source: chosenSource, onSourceChange }: {
  open: boolean
  onClose: () => void
  /** 服务不可用时为空，只提供导入文件的恢复指引。 */
  archives: readonly BackupArchive[]
  selectedId: string | null
  onSelect: (id: string) => void
  source: RestoreSource
  onSourceChange: (source: RestoreSource) => void
}) {
  const id = useId()
  const [step, setStep] = useState(0)
  // 输入保留原样，空格可正常键入；只在校验和生成命令时去除首尾空白。
  const [projectInput, setProjectInput] = useState('')
  const [archiveInput, setArchiveInput] = useState('')
  const projectDirectory = projectInput.trim()
  const archiveDirectory = archiveInput.trim()
  const source: RestoreSource = archives.length > 0 ? chosenSource : 'imported'
  const selected = archives.find((archive) => archive.id === selectedId) ?? archives[0] ?? null
  const projectError = pathError(projectDirectory, '新项目目录')
  const archiveError = pathError(archiveDirectory, '归档目录')
  const overlap = projectDirectory !== '' && archiveDirectory !== '' && !projectError && !archiveError && (
    projectDirectory === archiveDirectory
    || archiveDirectory.startsWith(`${projectDirectory}/`)
    || projectDirectory.startsWith(`${archiveDirectory}/`)
  )
  const ready = projectDirectory !== '' && archiveDirectory !== '' && !projectError && !archiveError && !overlap
  const archiveProblem = archiveError ?? (overlap ? '归档目录不能与新项目目录相同或互相包含。' : null)

  const body = [
    <>
      {archives.length > 0 ? <SegmentedControl label="备份来源" items={SOURCE_ITEMS} value={source} onChange={onSourceChange} /> : null}
      {source === 'local' && selected ? (
        <>
          <label className="st-field"><span>恢复使用的备份</span>
            <select className="input" aria-label="恢复使用的备份" value={selected.id} onChange={(event) => onSelect(event.target.value)}>
              {archives.map((archive) => <option key={archive.id} value={archive.id}>{formatBeijingTime(archive.created_at)} · {BACKUP_KIND_LABELS[archive.kind]}</option>)}
            </select>
          </label>
          <dl className="st-digest"><div><dt>文件名</dt><dd>{selected.id}</dd></div><div><dt>密文 SHA-256</dt><dd>{selected.sha256}</dd></div></dl>
          <p>把宿主机的整个导出目录，或它的独立副本，复制到目标主机。在原主机恢复可直接使用，例如 <code>/srv/houfeng.backups/export/</code>。</p>
        </>
      ) : <p>从异地副本（例如 Xirang）或离线介质取回整个导出目录，放到目标主机。不要把文件上传到 Center；本页面不读取也不保存异地副本的凭据。</p>}
      <Files>
        <li><code>.age</code>加密的备份{source === 'local' && selected ? <a className="btn sm secondary" href={backupDownloadPath(selected.id)} download={selected.id}>下载此备份</a> : <small>也可稍后在向导页面上传</small>}</li>
        <li><code>.age.sha256</code>密文摘要</li>
        <li><code>.age.images</code>镜像索引</li>
        <li><code>recovery-images/</code>完整的镜像清单，恢复程序就在其中</li>
      </Files>
      <p>{source === 'local' ? '下载按钮只取得 .age 文件，其余三项必须从导出目录复制。' : '上传的文件只进入向导的私有暂存区，归档目录中仍须有 recovery-images/。'}文件已用 age 公钥加密，传输过程中不会暴露明文。</p>
    </>,
    <>
      <label className="st-field"><span>新项目目录</span>
        <input className={projectError ? 'input input--error' : 'input'} aria-label="新项目目录" placeholder="/srv/houfeng-restored" autoComplete="off" spellCheck={false} aria-invalid={projectError ? true : undefined} aria-describedby={`${id}-project`} value={projectInput} onChange={(event) => setProjectInput(event.target.value)} />
        <small id={`${id}-project`} className={projectError ? 'is-error' : undefined}>{projectError ?? '必须是尚不存在的新目录，向导拒绝覆盖已有项目。在原主机恢复时也不要使用原部署目录。'}</small>
      </label>
      <label className="st-field"><span>归档目录</span>
        <input className={archiveProblem ? 'input input--error' : 'input'} aria-label="归档目录" placeholder="/srv/houfeng.backups/export" autoComplete="off" spellCheck={false} aria-invalid={archiveProblem ? true : undefined} aria-describedby={`${id}-archive`} value={archiveInput} onChange={(event) => setArchiveInput(event.target.value)} />
        <small id={`${id}-archive`} className={archiveProblem ? 'is-error' : undefined}>{archiveProblem ?? '存放 .age 和 recovery-images/ 的目录，须归 root 所有且其他用户不可写。向导只读取其中的文件。'}</small>
      </label>
    </>,
    ready ? (
      <>
        {source === 'local' && selected ? (
          <section><h4>核对密文摘要</h4><p>输出须与所选备份的密文 SHA-256 完全一致。摘要只能证明文件完整，能否解密要在向导中用私钥确认。</p>
            <CommandBlock label="核对备份摘要命令" command={`sha256sum ${shellQuote(`${archiveDirectory}/${selected.id}`)}`} /></section>
        ) : null}
        <section><h4>查看镜像 ID</h4><p>恢复程序位于创建该备份时运行的 Houfeng 镜像中，不要从其他版本或发布包获取。取与所选文件同一行的完整 sha256 值。</p>
          <CommandBlock label="查看镜像清单命令" command={inventoryCommand(archiveDirectory, source === 'local' ? selected?.id : undefined)} /></section>
        <section><h4>取出恢复程序</h4><p>以 root 运行，先把第一行换成上面的镜像 ID。本机没有该镜像时，会先核对摘要再载入，然后从不联网、不运行的容器中复制出恢复程序。</p>
          <CommandBlock label="取得恢复程序命令" command={extractCommand(`${archiveDirectory}/recovery-images`)} /></section>
        <section><h4>启动向导</h4><p>在同一终端和工作目录运行。</p>
          <CommandBlock label="恢复向导启动命令" command={`./houfeng-restore wizard --project-directory ${shellQuote(projectDirectory)} --archive-directory ${shellQuote(archiveDirectory)}`} /></section>
      </>
    ) : (
      <Message tone="notice">先填写有效的两个目录，才能生成命令。 <button type="button" className="btn-text" onClick={() => setStep(1)}>去填写</button></Message>
    ),
    <>
      <p>终端会打印一个临时地址，只在目标主机的 127.0.0.1 上可用。</p>
      <section><h4>远程主机先转发端口</h4><p>在自己的电脑运行，端口取自该地址。保持连接，再用本机浏览器打开同一地址。</p>
        <CommandBlock label="SSH 转发命令" command="ssh -N -L 端口:127.0.0.1:端口 用户@目标主机" /></section>
      <section><h4>提供私钥并确认计划</h4><p>选择备份并提供独立保管的 age 私钥。向导会解密验证、准备镜像并检查环境，确认恢复计划后才写入新目录。私钥只放在向导的私有暂存区，结束即清理。</p></section>
      <Message tone="notice">地址 # 后的口令可以重复使用，拿到地址的人都能操作恢复，请勿分享。无操作 30 分钟、启动成功约 1 分钟或按 Ctrl+C 后失效；尚未写入新目录时可以重新启动向导。</Message>
    </>,
    <>
      <p>确认旧主机已停止或断开，再启动恢复后的服务，避免两套 Center 同时接收 Agent。</p>
      <p>启动未完成时，修正 Docker、代理网络或 ClamAV 问题后可以在向导中重试。</p>
      <p>仍在运行的 Agent 会补传本地缓存的数据，无法补回的时段显示为缺口。</p>
    </>,
  ][step]

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="灾难恢复向导"
      size="xl"
      contentClassName="hf-sheet"
      footer={(
        <>
          {step > 0 ? <button type="button" className="btn ghost" onClick={() => setStep(step - 1)}>上一步</button> : null}
          <button type="button" className="btn primary" onClick={() => (step < STEPS.length - 1 ? setStep(step + 1) : onClose())}>{step < STEPS.length - 1 ? `下一步：${STEPS[step + 1]}` : '完成'}</button>
        </>
      )}
    >
      <div className="st-guide">
        <ol className="st-guide__steps">
          {STEPS.map((name, index) => (
            <li key={name} className={index < step ? 'is-past' : undefined}><button type="button" aria-current={index === step ? 'step' : undefined} onClick={() => setStep(index)}><i>{index + 1}</i>{name}</button></li>
          ))}
          <li className="st-guide__aside">恢复在目标主机上完成，不依赖当前 Center 在线。私钥不经过本页面。</li>
        </ol>
        <div className="st-guide__body" key={step}><h3>{STEPS[step]}</h3>{body}</div>
      </div>
    </Modal>
  )
}

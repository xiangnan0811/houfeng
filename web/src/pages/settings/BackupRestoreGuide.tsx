import { type Ref, useId, useState } from 'react'
import { SegmentedControl } from '../../components/atoms'
import { type BackupArchive, backupDownloadPath } from '../../lib/backupApi'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { BACKUP_KIND_LABELS, formatBeijingTime } from './backupPresentation'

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
    <div className="backup-command">
      <pre className="backup-command__text" tabIndex={0} aria-label={label}>{command}</pre>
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

export function BackupRestoreGuide({
  archives,
  selectedId,
  onSelect,
  source: chosenSource,
  onSourceChange,
  headingRef,
}: {
  /** 服务不可用时为空，只提供导入文件的恢复指引。 */
  archives: readonly BackupArchive[]
  selectedId: string | null
  onSelect: (id: string) => void
  /** 由父组件持有，"用于恢复" 选中本机备份时可切回本机来源。 */
  source: RestoreSource
  onSourceChange: (source: RestoreSource) => void
  headingRef?: Ref<HTMLHeadingElement>
}) {
  const id = useId()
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
  const imagesDirectory = `${archiveDirectory}/recovery-images`
  const command = ready
    ? `./houfeng-restore wizard --project-directory ${shellQuote(projectDirectory)} --archive-directory ${shellQuote(archiveDirectory)}`
    : null

  return (
    <section className="settings-section backup-restore" aria-labelledby={`${id}-title`}>
      <h2 className="ss-title" id={`${id}-title`} ref={headingRef} tabIndex={-1}>灾难恢复向导</h2>
      <p className="ss-desc">
        恢复在目标主机上通过独立的临时向导完成，不经过本页面，也不依赖当前 Center 是否在线。目标可以是新主机，也可以是原主机上的全新目录。私钥只在该向导中使用，本页面不接收、不保存私钥。
      </p>

      <ol className="backup-restore__steps">
        <li className="backup-restore__step">
          <h3 className="backup-restore__step-title">准备完整的导出目录</h3>
          {archives.length > 0 ? <SegmentedControl label="备份来源" items={SOURCE_ITEMS} value={source} onChange={onSourceChange} /> : null}
          {source === 'local' ? (
            selected ? (
              <div className="backup-restore__source">
                <label className="sr-label" htmlFor={`${id}-archive`}>恢复使用的备份</label>
                <select
                  id={`${id}-archive`}
                  className="input input--compact backup-restore__select"
                  value={selected.id}
                  onChange={(event) => onSelect(event.target.value)}
                >
                  {archives.map((archive) => (
                    <option key={archive.id} value={archive.id}>
                      {formatBeijingTime(archive.created_at)} · {BACKUP_KIND_LABELS[archive.kind]}
                    </option>
                  ))}
                </select>
                <dl className="backup-facts backup-facts--compact">
                  <div><dt>文件名</dt><dd className="mono">{selected.id}</dd></div>
                  <div><dt>密文 SHA-256</dt><dd className="mono backup-restore__sha">{selected.sha256}</dd></div>
                </dl>
                <p className="backup-note">
                  下载按钮只取得这一个 <span className="mono">.age</span> 文件。恢复还需要同目录的 <span className="mono">.age.sha256</span>、<span className="mono">.age.images</span> 和完整的 <span className="mono">recovery-images/</span> 镜像清单：恢复程序就在其中的镜像里，向导也要用它准备镜像。请把宿主机导出目录（项目目录旁的 <span className="mono">.backups/export/</span>，例如 <span className="mono">/srv/houfeng.backups/export/</span>）或其独立副本整体复制到目标主机；在原主机恢复时可直接使用该导出目录。文件已用 age 公钥加密，传输过程中不会暴露明文。
                </p>
                <a className="btn sm secondary backup-restore__download" href={backupDownloadPath(selected.id)} download={selected.id}>
                  下载此备份
                </a>
              </div>
            ) : null
          ) : (
            <p className="backup-note">
              从异地副本（例如 Xirang）或其他离线介质取回整个导出目录：<span className="mono">.age</span> 备份、对应的 <span className="mono">.age.sha256</span>、<span className="mono">.age.images</span> 和完整的 <span className="mono">recovery-images/</span> 镜像清单，放到目标主机的归档目录。也可以稍后在向导页面上传 <span className="mono">.age</span> 文件（只进入向导的私有暂存区），但归档目录中仍须有 <span className="mono">recovery-images/</span>。异地副本由宿主机独立同步，本页面不读取、不保存其凭据；不要把文件上传到 Center。
            </p>
          )}
        </li>

        <li className="backup-restore__step">
          <h3 className="backup-restore__step-title">在目标主机填写目录</h3>
          <div className="settings-row-group settings-row-group--2">
            <div className="settings-row settings-row--block">
              <label className="sr-label" htmlFor={`${id}-project`}>新项目目录</label>
              <input
                id={`${id}-project`}
                className={['input', projectError ? 'input--error' : ''].filter(Boolean).join(' ')}
                placeholder="/srv/houfeng-restored"
                autoComplete="off"
                spellCheck={false}
                aria-invalid={projectError ? true : undefined}
                aria-describedby={`${id}-project-hint`}
                value={projectInput}
                onChange={(event) => setProjectInput(event.target.value)}
              />
              <span className={projectError ? 'input-field__error' : 'input-field__hint'} id={`${id}-project-hint`}>
                {projectError ?? '必须是尚不存在的新目录；向导拒绝覆盖已有项目。在原主机恢复时也不要使用原部署目录。'}
              </span>
            </div>
            <div className="settings-row settings-row--block">
              <label className="sr-label" htmlFor={`${id}-archives`}>归档目录</label>
              <input
                id={`${id}-archives`}
                className={['input', archiveError || overlap ? 'input--error' : ''].filter(Boolean).join(' ')}
                placeholder="/srv/houfeng.backups/export"
                autoComplete="off"
                spellCheck={false}
                aria-invalid={archiveError || overlap ? true : undefined}
                aria-describedby={`${id}-archives-hint`}
                value={archiveInput}
                onChange={(event) => setArchiveInput(event.target.value)}
              />
              <span className={archiveError || overlap ? 'input-field__error' : 'input-field__hint'} id={`${id}-archives-hint`}>
                {archiveError ?? (overlap
                  ? '归档目录不能与新项目目录相同或互相包含。'
                  : '存放 .age 备份和 recovery-images/ 的目录，须归 root 所有且其他用户不可写；向导只读取其中的文件。')}
              </span>
            </div>
          </div>
        </li>

        <li className="backup-restore__step">
          <h3 className="backup-restore__step-title">核对文件并取得恢复程序</h3>
          {command ? (
            <>
              {source === 'local' && selected ? (
                <>
                  <p className="backup-note">
                    先核对密文摘要，输出须与上方的密文 SHA-256 完全一致。摘要只能证明文件完整，能否解密要在向导中用私钥确认。
                  </p>
                  <CommandBlock label="核对备份摘要命令" command={`sha256sum ${shellQuote(`${archiveDirectory}/${selected.id}`)}`} />
                </>
              ) : null}
              <p className="backup-note">
                恢复程序 <span className="mono">houfeng-restore</span> 位于创建该备份时运行的 Houfeng 镜像中，不要从其他版本或发布包获取。下面的命令按备份文件名显示对应的 build 镜像 ID。请使用与所选文件同一行的完整 sha256 值。
              </p>
              <CommandBlock label="查看镜像清单命令" command={inventoryCommand(archiveDirectory, source === 'local' ? selected?.id : undefined)} />
              <p className="backup-note">
                以 root 运行下面的命令，先把第一行替换为该镜像 ID。本机没有该镜像时，命令会核对清单记录的摘要再载入；随后创建一个不联网、不运行的容器，只从中复制出恢复程序到私有工作目录：
              </p>
              <CommandBlock label="取得恢复程序命令" command={extractCommand(imagesDirectory)} />
              <p className="backup-note">在同一终端和工作目录启动向导：</p>
              <CommandBlock label="恢复向导启动命令" command={command} />
            </>
          ) : (
            <p className="backup-note">填写有效的两个目录后生成命令。</p>
          )}
        </li>

        <li className="backup-restore__step">
          <h3 className="backup-restore__step-title">打开向导，提供私钥并确认计划</h3>
          <p className="backup-note">
            终端会打印只监听目标主机 127.0.0.1 的临时地址和对应的 SSH 转发命令。远程主机请在自己的电脑运行 <span className="mono">ssh -N -L 端口:127.0.0.1:端口 用户@目标主机</span>（端口取自该地址），保持连接，再在本机浏览器打开终端打印的同一地址。
          </p>
          <p className="backup-note">
            地址 <span className="mono">#</span> 后的口令在向导结束前可重复使用，拿到地址的人都能操作恢复，请勿分享。无操作 30 分钟、启动成功约 1 分钟或在终端按 Ctrl+C 后，向导结束、地址失效；尚未写入新目录时可重新运行启动命令。
          </p>
          <p className="backup-note">
            在向导页面选择备份并提供独立保管的 age 私钥，向导会解密验证备份、按镜像清单准备镜像并检查目标环境，确认恢复计划后才写入新目录并校验。私钥只存放在向导的私有暂存区，向导结束即清理。
          </p>
        </li>

        <li className="backup-restore__step">
          <h3 className="backup-restore__step-title">隔离旧主机后再启用</h3>
          <p className="backup-note">
            确认旧主机已停止或断开，再启动恢复后的服务，避免两套 Center 同时接收 Agent。启动未完成时，修正 Docker、代理网络或 ClamAV 问题后可在向导中重试。仍在运行的 Agent 会补传本地缓存的数据，无法补回的时段显示为缺口。
          </p>
        </li>
      </ol>
    </section>
  )
}

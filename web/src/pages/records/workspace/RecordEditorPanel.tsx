import { lazy, Suspense, useRef, useState, type KeyboardEvent } from 'react'

import type { DocumentReference } from '../../../lib/documentMarkdown'
import { insertMarkdownAroundSelection } from '../recordWorkspaceModel'
import { cx, Icon } from '../../../ui'
import '../RecordDetailPage.css'

const MarkdownPreview = lazy(() =>
  import('../editor/MarkdownPreview').then((module) => ({
    default: module.MarkdownPreview,
  })),
)

export type RecordEditorLayout = 'edit' | 'split' | 'preview'

type RecordEditorPanelProps = {
  title: string
  body: string
  layout: RecordEditorLayout
  references: readonly DocumentReference[]
  onTitle: (title: string) => void
  onBody: (body: string) => void
  onLayout: (layout: RecordEditorLayout) => void
  onSave: () => void
  onInsertTemplate: () => void
  /** 仅已存在的记录可以把勾选条目提升为行动项，且仅在光标/选区处于任务行时出现在工具条。 */
  onPromote?: (() => void) | undefined
}

const TASK_LINE_RE = /^[ \t]*[-*+][ \t]+\[[ xX]\](?:[ \t]|$)/

function selectionHitsTaskLine(text: string, start: number, end: number): boolean {
  if (!text) return false
  const clampedStart = Math.max(0, Math.min(text.length, start))
  const clampedEnd = Math.max(clampedStart, Math.min(text.length, end))
  const lineStart = text.lastIndexOf('\n', Math.max(0, clampedStart - 1)) + 1
  const nextNl = text.indexOf('\n', clampedEnd)
  const lineEnd = nextNl === -1 ? text.length : nextNl
  return text.slice(lineStart, lineEnd).split('\n').some((line) => TASK_LINE_RE.test(line))
}

/** 专注写作区：无框标题输入 + 28px 吸顶格式工具条 + 14px/1.7 等宽正文；分栏同底色仅 1px 中线。 */
export function RecordEditorPanel({
  title,
  body,
  layout,
  references,
  onTitle,
  onBody,
  onSave,
  onInsertTemplate,
  onPromote,
}: RecordEditorPanelProps) {
  const sourceRef = useRef<HTMLTextAreaElement>(null)
  const [onTaskLine, setOnTaskLine] = useState(false)

  function syncTaskCursor(area: HTMLTextAreaElement | null) {
    if (!area) return
    setOnTaskLine(selectionHitsTaskLine(area.value, area.selectionStart, area.selectionEnd))
  }

  const wrap = (before: string, after = before) => {
    const area = sourceRef.current
    const start = area?.selectionStart ?? body.length
    const end = area?.selectionEnd ?? body.length
    const next = insertMarkdownAroundSelection(body, start, end, before, after)
    onBody(next.value)
    requestAnimationFrame(() => {
      area?.focus()
      area?.setSelectionRange(next.selectionStart, next.selectionEnd)
      syncTaskCursor(area)
    })
  }

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (!(event.metaKey || event.ctrlKey)) return
    if (event.key === 'b') {
      event.preventDefault()
      wrap('**')
      return
    }
    if (event.key === 'i') {
      event.preventDefault()
      wrap('*')
      return
    }
    if (event.key === 's') {
      event.preventDefault()
      onSave()
    }
  }

  return (
    <section className="re-writer" aria-label="正文编辑">
      <div className="re-title-wrap">
        <label className="visually-hidden" htmlFor="re-title-input">标题</label>
        <input
          id="re-title-input"
          type="text"
          className="re-title-input"
          value={title}
          placeholder="一句话说明这条记录…"
          onChange={(e) => onTitle(e.target.value)}
        />
      </div>

      {layout !== 'preview' ? (
        <div className="re-toolbar" role="toolbar" aria-label="Markdown 格式">
          <button type="button" className="re-fmt-btn" title="加粗 (Ctrl+B)" aria-label="加粗" onClick={() => wrap('**')}>
            <span className="re-fmt-glyph is-bold">B</span>
          </button>
          <button type="button" className="re-fmt-btn" title="斜体 (Ctrl+I)" aria-label="斜体" onClick={() => wrap('*')}>
            <span className="re-fmt-glyph is-italic">I</span>
          </button>
          <button type="button" className="re-fmt-btn" title="代码" aria-label="代码" onClick={() => wrap('`')}>
            <span className="re-fmt-glyph is-mono">{'<>'}</span>
          </button>
          <span className="re-fmt-sep" aria-hidden="true" />
          <button type="button" className="re-fmt-btn" title="插入二级标题" aria-label="插入二级标题" onClick={() => wrap('\n## ', '')}>
            <span className="re-fmt-glyph is-bold">H2</span>
          </button>
          <button type="button" className="re-fmt-btn" title="任务" aria-label="任务" onClick={() => wrap('\n- [ ] ', '')}>
            <Icon name="check" size={14} />
          </button>
          <button type="button" className="re-fmt-btn" title="插入模板" aria-label="插入模板" onClick={onInsertTemplate}>
            <Icon name="book" size={14} />
          </button>
          {onPromote && onTaskLine ? (
            <button
              type="button"
              className="re-fmt-btn is-accent"
              title="将当前勾选条目提升为行动项"
              onClick={onPromote}
            >
              <Icon name="flag" size={13} />
              提升勾选为行动
            </button>
          ) : null}
        </div>
      ) : null}

      <div className={cx('re-panes', layout === 'split' ? 'is-split' : layout === 'preview' ? 'is-single is-preview' : 'is-single')}>
        {layout !== 'preview' ? (
          <textarea
            ref={sourceRef}
            className="re-source"
            aria-label="Markdown 源文"
            placeholder="从现象、排查过程、验证数据与结论写起，支持 Markdown、代码围栏与任务清单…"
            value={body}
            onChange={(e) => {
              onBody(e.target.value)
              syncTaskCursor(e.currentTarget)
            }}
            onSelect={(e) => syncTaskCursor(e.currentTarget)}
            onKeyUp={(e) => syncTaskCursor(e.currentTarget)}
            onClick={(e) => syncTaskCursor(e.currentTarget)}
            onKeyDown={onKeyDown}
            spellCheck={false}
          />
        ) : null}

        {layout !== 'edit' ? (
          <div className="re-preview rd-prose" aria-label="Markdown 预览" role="region">
            {body.trim() ? (
              <Suspense fallback={<p className="re-preview-empty">正在加载预览…</p>}>
                <MarkdownPreview source={body} references={references} />
              </Suspense>
            ) : (
              <p className="re-preview-empty">暂无正文</p>
            )}
          </div>
        ) : null}
      </div>
    </section>
  )
}

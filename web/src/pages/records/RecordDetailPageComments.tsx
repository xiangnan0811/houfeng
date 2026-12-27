import { useState, type FormEvent } from 'react'

import { Button, Modal } from '../../components/atoms'
import { RecordCollaborationState } from '../../components/RecordCollaborationState'
import { RecordCommentMarkdown } from '../../components/RecordCommentMarkdown'
import type { RecordCommentSubmit, RecordCommentSubmitOutcome } from '../../components/RecordCommentThread'
import type { RecordCollaborationMemberOption } from '../../components/RecordRevisionCollaborationControls'
import type { RecordCollaborationSurfaceState } from '../../components/RecordCollaborationState'
import type { RecordComment } from '../../lib/types'
import { cx, Icon, Menu, Notice } from '../../ui'
import { formatFullStamp, formatShortStamp } from './recordDetailPresentation'

type Props = {
  state: RecordCollaborationSurfaceState
  comments: readonly RecordComment[]
  currentUserId: string
  members: readonly RecordCollaborationMemberOption[]
  busy: boolean
  onSubmit: (input: RecordCommentSubmit) => Promise<RecordCommentSubmitOutcome> | void
  onRedact: (comment: RecordComment) => void
}

/** 评论区：同 680px 正文宽度，头像字母+名+时间+内容，回复缩进一级，编辑/遮盖进 Menu，底部粘性输入框。 */
export function RecordDetailPageComments({
  state,
  comments,
  currentUserId,
  members,
  busy,
  onSubmit,
  onRedact,
}: Props) {
  if (state === 'loading' || state === 'error' || state === 'revoked' || state === 'deleted') {
    return (
      <section className="rd-comments" aria-labelledby="rd-comments-heading">
        <header className="rd-comments__head">
          <h2 id="rd-comments-heading">评论</h2>
        </header>
        <RecordCollaborationState state={state} loadingTitle="正在读取评论…" emptyTitle="暂无评论" errorTitle="评论暂不可用" />
      </section>
    )
  }

  const freshKey = `${state}:${comments.map((c) => `${c.comment_id}:${c.state}:${c.version}`).join(',')}`
  return (
    <ReadyComments
      key={freshKey}
      state={state}
      comments={comments}
      currentUserId={currentUserId}
      members={members}
      busy={busy}
      onSubmit={onSubmit}
      onRedact={onRedact}
    />
  )
}

function ReadyComments({
  state,
  comments,
  currentUserId,
  members,
  busy,
  onSubmit,
  onRedact,
}: Props) {
  const [body, setBody] = useState('')
  const [replyTo, setReplyTo] = useState('')
  const [editingId, setEditingId] = useState('')
  const [mentions, setMentions] = useState<string[]>([])
  const [redactId, setRedactId] = useState('')
  const [rejected, setRejected] = useState(false)
  const [composerOpen, setComposerOpen] = useState(false)

  const editing = comments.find((c) => c.comment_id === editingId && c.state === 'active') ?? null
  const redactTarget = comments.find((c) => c.comment_id === redactId && c.state === 'active') ?? null
  const replyTarget = comments.find((c) => c.comment_id === replyTo) ?? null
  const memberLabel = (id: string) => members.find((m) => m.id === id)?.label ?? id
  const retainedMentions = (editing?.mention_user_ids ?? []).filter((id) => !members.some((m) => m.id === id))

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (!body.trim() || busy) return
    setRejected(false)
    const result = onSubmit({
      mode: editing ? 'edit' : 'create',
      comment_id: editing?.comment_id ?? '',
      version: editing?.version ?? 0,
      body_markdown: body,
      reply_to_comment_id: editing ? '' : replyTo,
      mention_user_ids: [...mentions].sort(),
    })
    void result?.then((outcome) => {
      if (outcome === 'invalid') setRejected(true)
    })
  }

  function toggleMention(id: string, checked: boolean) {
    setMentions((curr) => (checked ? [...new Set([...curr, id])].sort() : curr.filter((x) => x !== id)))
  }

  const expanded = composerOpen || Boolean(editing || replyTarget || body.trim() || mentions.length > 0 || rejected)

  function resetComposer() {
    setEditingId('')
    setReplyTo('')
    setBody('')
    setMentions([])
    setRejected(false)
    setComposerOpen(false)
  }

  return (
    <section className="rd-comments" aria-labelledby="rd-comments-heading">
      <header className="rd-comments__head">
        <h2 id="rd-comments-heading">评论</h2>
        <span className="hf-count">{comments.length}</span>
      </header>

      {state === 'empty' || comments.length === 0 ? (
        <p className="rd-comments__empty">暂无评论，可在下方补充排查结论或交接说明。</p>
      ) : null}

      <div className="rd-comments__body">
      {state === 'empty' || comments.length === 0 ? null : (
        <ol className="rd-comment-list">
          {comments.map((comment) => {
            const author = memberLabel(comment.author_id)
            const initial = author.slice(0, 1)
            const isReply = Boolean(comment.reply_to_comment_id)
            const parentComment = isReply ? comments.find((c) => c.comment_id === comment.reply_to_comment_id) : null
            const menuItems = comment.state === 'active'
              ? [
                  ...(comment.author_id === currentUserId
                    ? [{
                        label: '编辑',
                        icon: 'edit' as const,
                        onSelect: () => {
                          setEditingId(comment.comment_id)
                          setReplyTo('')
                          setBody(comment.body_markdown ?? '')
                          setMentions([...(comment.mention_user_ids ?? [])].sort())
                          setRejected(false)
                        },
                      }]
                    : []),
                  {
                    label: '永久遮盖',
                    icon: 'eye' as const,
                    danger: true,
                    onSelect: () => setRedactId(comment.comment_id),
                  },
                ]
              : []

            return (
              <li
                key={comment.comment_id}
                className={cx(
                  'rd-comment',
                  isReply && 'is-reply',
                  comment.state === 'redacted' && 'is-redacted',
                )}
              >
                <div className="rd-comment__head">
                  <span className="rd-avatar" aria-hidden="true">{initial}</span>
                  <strong className="rd-comment__author">{author}</strong>
                  {isReply ? (
                    <span className="rd-comment__reply-tag">
                      回复 {parentComment ? memberLabel(parentComment.author_id) : ''}
                    </span>
                  ) : null}
                  <time className="rd-comment__time mono" title={formatFullStamp(comment.updated_at)}>
                    {formatShortStamp(comment.updated_at)}
                  </time>
                  {comment.state === 'active' ? (
                    <div className="rd-comment__actions">
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={busy}
                        aria-label="回复该评论"
                        onClick={() => {
                          setEditingId('')
                          setReplyTo(comment.comment_id)
                          setBody('')
                          setMentions([])
                          setRejected(false)
                        }}
                      >
                        回复
                      </Button>
                      <Menu
                        icon="more"
                        variant="ghost"
                        size="sm"
                        ariaLabel="更多评论操作"
                        disabled={busy}
                        groups={[{ items: menuItems }]}
                      />
                    </div>
                  ) : null}
                </div>

                <div className="rd-comment__body">
                  {comment.state === 'redacted' ? (
                    <p className="hf-dim">评论内容已永久遮盖</p>
                  ) : comment.render_model !== null && comment.body_markdown !== null ? (
                    <RecordCommentMarkdown model={comment.render_model} />
                  ) : (
                    <p className="hf-dim">评论内容暂不可用</p>
                  )}
                </div>
              </li>
            )
          })}
        </ol>
      )}

      {/* Sticky bottom composer dock: covers scroll container bottom padding cleanly */}
      <div className="rd-composer-dock">
      <form
        className={cx('rd-composer', expanded ? 'is-expanded' : 'is-compact')}
        onSubmit={handleSubmit}
        onFocus={() => setComposerOpen(true)}
        onBlur={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setComposerOpen(false)
        }}
      >
        {editing || replyTarget ? (
          <div className="rd-composer__ctx">
            <span>{editing ? '正在编辑评论' : `回复 ${memberLabel(replyTarget?.author_id ?? '')}`}</span>
            <button type="button" className="btn sm ghost" onClick={resetComposer}>
              <Icon name="x" size={12} />
              取消
            </button>
          </div>
        ) : null}

        <div className="rd-composer__row">
          <label className="visually-hidden" htmlFor="rd-comment-input">评论内容</label>
          <textarea
            id="rd-comment-input"
            className="input rd-composer__input"
            rows={expanded ? 2 : 1}
            placeholder={editing ? '修改后的评论内容…' : '写下评论，支持 Markdown…'}
            value={body}
            minLength={1}
            maxLength={16_384}
            required
            disabled={busy}
            onChange={(e) => setBody(e.target.value)}
          />
          {!expanded ? (
            <Button type="submit" variant="secondary" size="sm" disabled={busy || !body.trim()}>
              发布评论
            </Button>
          ) : null}
        </div>

        {rejected ? (
          <Notice tone="alert">评论未保存：内容或提及对象已无效，草稿已保留。</Notice>
        ) : null}

        {expanded ? (
          <div className="rd-composer__foot">
            {members.length > 0 || retainedMentions.length > 0 ? (
              <fieldset className="rd-mentions" disabled={busy}>
                <legend className="visually-hidden">提及成员</legend>
                {members.map((m) => (
                  <label key={m.id} className={cx('rd-mention-pill', mentions.includes(m.id) && 'is-on')}>
                    <input
                      type="checkbox"
                      checked={mentions.includes(m.id)}
                      onChange={(e) => toggleMention(m.id, e.target.checked)}
                    />
                    <span>@{m.label}</span>
                  </label>
                ))}
                {retainedMentions.map((id) => (
                  <label key={id} className={cx('rd-mention-pill', mentions.includes(id) && 'is-on')}>
                    <input
                      type="checkbox"
                      checked={mentions.includes(id)}
                      onChange={(e) => toggleMention(id, e.target.checked)}
                    />
                    <span className="mono">@{id}</span>
                  </label>
                ))}
              </fieldset>
            ) : <span />}

            <Button type="submit" variant="secondary" size="sm" disabled={busy || !body.trim()}>
              {editing ? '保存编辑' : replyTo ? '发布回复' : '发布评论'}
            </Button>
          </div>
        ) : null}
      </form>
      </div>
      </div>

      {/* Permanent redaction confirmation */}
      <Modal
        open={redactTarget !== null}
        onClose={() => setRedactId('')}
        title="确认永久遮盖评论"
        dialogRole="alertdialog"
        size="sm"
        persistent={busy}
        footer={
          <>
            <Button variant="ghost" disabled={busy} onClick={() => setRedactId('')}>取消</Button>
            <Button
              variant="danger"
              disabled={busy}
              onClick={() => {
                if (redactTarget) onRedact(redactTarget)
                setRedactId('')
              }}
            >
              确认永久遮盖
            </Button>
          </>
        }
      >
        <Notice tone="alert">遮盖不可撤销；正文、历史渲染与摘要都将被永久清除。</Notice>
      </Modal>
    </section>
  )
}

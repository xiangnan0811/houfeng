import { type FormEvent, useEffect, useRef, useState } from 'react'

import { ChangePasswordModal } from '../../app/layout/ChangePasswordModal'
import { Icon, Menu, Panel, State } from '../../ui'
import { Input, Modal } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import {
  accessAdminErrorMessage,
  addMember,
  createGroup,
  createUser,
  disableUser,
  enableUser,
  isAbortError,
  listGroups,
  listMembers,
  listUsers,
  removeMember,
  renameGroup,
  resetUserPassword,
} from '../../lib/accessApi'
import type { AccessGroupSummary, AccessMemberSummary, AccessUserSummary } from '../../lib/types'
import { Message, ShortTime } from './parts'

type ResourcePhase = 'loading' | 'ready' | 'error'

type UserListState = {
  phase: ResourcePhase
  items: AccessUserSummary[]
  error: string | null
}

type GroupListState = {
  phase: ResourcePhase
  items: AccessGroupSummary[]
  error: string | null
}

type MemberListState = {
  groupId: string | null
  phase: 'idle' | ResourcePhase
  items: AccessMemberSummary[]
  error: string | null
}

type AccountDialog =
  | { kind: 'disable' | 'enable' | 'reset'; user: AccessUserSummary }
  | { kind: 'remove-member'; member: AccessMemberSummary }
  | null

const INITIAL_USERS: UserListState = { phase: 'loading', items: [], error: null }
const INITIAL_GROUPS: GroupListState = { phase: 'loading', items: [], error: null }
const INITIAL_MEMBERS: MemberListState = { groupId: null, phase: 'idle', items: [], error: null }

function isMissingMember(member: AccessMemberSummary): member is { user_id: string; missing: true } {
  return 'missing' in member && member.missing === true
}

function compareText(left: string, right: string): number {
  return left.localeCompare(right, 'zh')
}

function byUser(left: AccessUserSummary, right: AccessUserSummary): number {
  return compareText(left.username, right.username) || compareText(left.user_id, right.user_id)
}

function byGroup(left: AccessGroupSummary, right: AccessGroupSummary): number {
  return compareText(left.display_name, right.display_name) || compareText(left.group_id, right.group_id)
}

function byMember(left: AccessMemberSummary, right: AccessMemberSummary): number {
  if (isMissingMember(left) || isMissingMember(right)) {
    if (isMissingMember(left) && isMissingMember(right)) return compareText(left.user_id, right.user_id)
    return isMissingMember(left) ? 1 : -1
  }
  return byUser(left, right)
}

function upsertUser(items: AccessUserSummary[], user: AccessUserSummary): AccessUserSummary[] {
  const exists = items.some((item) => item.user_id === user.user_id)
  const next = exists ? items.map((item) => (item.user_id === user.user_id ? user : item)) : [...items, user]
  return next.sort(byUser)
}

function upsertGroup(items: AccessGroupSummary[], group: AccessGroupSummary): AccessGroupSummary[] {
  const exists = items.some((item) => item.group_id === group.group_id)
  const next = exists ? items.map((item) => (item.group_id === group.group_id ? group : item)) : [...items, group]
  return next.sort(byGroup)
}

export function AccessManagementSection() {
  const writeLock = useRef(false)
  const usersGen = useRef(0)
  const groupsGen = useRef(0)
  const membersGen = useRef(0)
  const selectedGroupRef = useRef<string | null>(null)

  const [users, setUsers] = useState<UserListState>(INITIAL_USERS)
  const [groups, setGroups] = useState<GroupListState>(INITIAL_GROUPS)
  const [members, setMembers] = useState<MemberListState>(INITIAL_MEMBERS)
  const [usersReload, setUsersReload] = useState(0)
  const [groupsReload, setGroupsReload] = useState(0)
  const [membersReload, setMembersReload] = useState(0)
  const [selectedGroupId, setSelectedGroupId] = useState<string | null>(null)
  const [writing, setWriting] = useState(false)
  const [dialog, setDialog] = useState<AccountDialog>(null)
  const [dialogError, setDialogError] = useState<string | null>(null)
  const [selfPasswordOpen, setSelfPasswordOpen] = useState(false)
  const [creating, setCreating] = useState<'user' | 'group' | 'rename' | null>(null)

  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [createError, setCreateError] = useState<string | null>(null)

  const [groupName, setGroupName] = useState('')
  const [groupError, setGroupError] = useState<string | null>(null)
  const [renameDrafts, setRenameDrafts] = useState<Record<string, string>>({})
  const [renameError, setRenameError] = useState<string | null>(null)

  const [memberToAdd, setMemberToAdd] = useState('')
  const [memberError, setMemberError] = useState<string | null>(null)
  const [resetPassword, setResetPassword] = useState('')
  const [resetPasswordAgain, setResetPasswordAgain] = useState('')

  function reloadUsers() {
    setUsers((current) => ({
      ...current,
      phase: current.items.length === 0 ? 'loading' : current.phase,
      error: null,
    }))
    setUsersReload((value) => value + 1)
  }

  function reloadGroups() {
    setGroups((current) => ({
      ...current,
      phase: current.items.length === 0 ? 'loading' : current.phase,
      error: null,
    }))
    setGroupsReload((value) => value + 1)
  }

  function reloadMembers(groupId: string) {
    setMembers((current) => ({
      groupId,
      phase: 'loading',
      items: current.groupId === groupId ? current.items : [],
      error: null,
    }))
    setMembersReload((value) => value + 1)
  }

  useEffect(() => {
    const generation = ++usersGen.current
    const controller = new AbortController()
    listUsers(controller.signal)
      .then((items) => {
        if (generation !== usersGen.current) return
        setUsers({ phase: 'ready', items: items.slice().sort(byUser), error: null })
      })
      .catch((error: unknown) => {
        if (isAbortError(error) || generation !== usersGen.current) return
        setUsers((current) => ({
          phase: current.items.length === 0 ? 'error' : 'ready',
          items: current.items,
          error: accessAdminErrorMessage(error),
        }))
      })
    return () => {
      usersGen.current += 1
      controller.abort()
    }
  }, [usersReload])

  useEffect(() => {
    const generation = ++groupsGen.current
    const controller = new AbortController()
    listGroups(controller.signal)
      .then((items) => {
        if (generation !== groupsGen.current) return
        const sorted = items.slice().sort(byGroup)
        setGroups({ phase: 'ready', items: sorted, error: null })
        // 首次读取后直接打开第一个组，省去一次必经的点选。
        if (selectedGroupRef.current === null && sorted[0]) {
          selectedGroupRef.current = sorted[0].group_id
          setSelectedGroupId(sorted[0].group_id)
        }
      })
      .catch((error: unknown) => {
        if (isAbortError(error) || generation !== groupsGen.current) return
        setGroups((current) => ({
          phase: current.items.length === 0 ? 'error' : 'ready',
          items: current.items,
          error: accessAdminErrorMessage(error),
        }))
      })
    return () => {
      groupsGen.current += 1
      controller.abort()
    }
  }, [groupsReload])

  useEffect(() => {
    if (!selectedGroupId) return
    const groupId = selectedGroupId
    const generation = ++membersGen.current
    const controller = new AbortController()
    listMembers(groupId, controller.signal)
      .then((items) => {
        if (generation !== membersGen.current) return
        setMembers({ groupId, phase: 'ready', items: items.slice().sort(byMember), error: null })
      })
      .catch((error: unknown) => {
        if (isAbortError(error) || generation !== membersGen.current) return
        setMembers((current) => ({
          groupId,
          phase: current.groupId === groupId && current.items.length > 0 ? 'ready' : 'error',
          items: current.groupId === groupId ? current.items : [],
          error: accessAdminErrorMessage(error),
        }))
      })
    return () => {
      membersGen.current += 1
      controller.abort()
    }
  }, [membersReload, selectedGroupId])

  function beginWrite(): boolean {
    if (writeLock.current) return false
    writeLock.current = true
    setWriting(true)
    return true
  }

  function endWrite() {
    writeLock.current = false
    setWriting(false)
  }

  function clearResetSecret() {
    setResetPassword('')
    setResetPasswordAgain('')
  }

  function requestDismiss() {
    if (writeLock.current) return
    setDialog(null)
    setDialogError(null)
    clearResetSecret()
  }

  function closeForm() {
    if (writeLock.current) return
    setCreating(null)
    setCreateError(null)
    setGroupError(null)
    setRenameError(null)
    // 关闭即放弃，密码不留在页面里。
    setPassword('')
    if (selectedGroupId) dropRenameDraft(selectedGroupId)
  }

  function dropRenameDraft(groupId: string) {
    setRenameDrafts((current) => {
      const next = { ...current }
      delete next[groupId]
      return next
    })
  }

  function selectGroup(groupId: string) {
    if (writeLock.current || groupId === selectedGroupId) return
    showGroup(groupId)
  }

  function showGroup(groupId: string) {
    setMemberError(null)
    setRenameError(null)
    setMemberToAdd('')
    selectedGroupRef.current = groupId
    setSelectedGroupId(groupId)
    setMembers({ groupId, phase: 'loading', items: [], error: null })
  }

  async function submitUser(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const nextUsername = username.trim()
    const nextDisplay = displayName.trim()
    if (nextUsername.length < 1 || nextUsername.length > 64) {
      setCreateError('用户名无效')
      return
    }
    if (password.length < 8 || password.length > 256) {
      setCreateError('密码无效')
      return
    }
    if (nextDisplay.length > 100) {
      setCreateError('显示名无效')
      return
    }
    if (!beginWrite()) return
    const submitted = { username, password, displayName }
    setCreateError(null)
    try {
      const created = await createUser({
        username: nextUsername,
        password,
        display_name: nextDisplay || nextUsername,
      })
      setUsers((current) => ({ ...current, phase: 'ready', items: upsertUser(current.items, created), error: null }))
      reloadUsers()
      setUsername((current) => (current === submitted.username ? '' : current))
      setPassword((current) => (current === submitted.password ? '' : current))
      setDisplayName((current) => (current === submitted.displayName ? '' : current))
      setCreating(null)
    } catch (error) {
      if (!isAbortError(error)) setCreateError(accessAdminErrorMessage(error))
    } finally {
      endWrite()
    }
  }

  async function submitGroup(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const nextName = groupName.trim()
    if (nextName.length < 1 || nextName.length > 100) {
      setGroupError('显示名无效')
      return
    }
    if (!beginWrite()) return
    const submitted = groupName
    setGroupError(null)
    try {
      const created = await createGroup(nextName)
      setGroups((current) => ({ ...current, phase: 'ready', items: upsertGroup(current.items, created), error: null }))
      reloadGroups()
      setGroupName((current) => (current === submitted ? '' : current))
      setCreating(null)
      showGroup(created.group_id)
    } catch (error) {
      if (!isAbortError(error)) setGroupError(accessAdminErrorMessage(error))
    } finally {
      endWrite()
    }
  }

  async function submitRename(event: FormEvent<HTMLFormElement>, group: AccessGroupSummary) {
    event.preventDefault()
    const draft = renameDrafts[group.group_id] ?? group.display_name
    const nextName = draft.trim()
    if (nextName.length < 1 || nextName.length > 100) {
      setRenameError('显示名无效')
      return
    }
    if (nextName === group.display_name) {
      setCreating(null)
      return
    }
    if (!beginWrite()) return
    setRenameError(null)
    try {
      const renamed = await renameGroup(group.group_id, nextName)
      setGroups((current) => ({ ...current, items: upsertGroup(current.items, renamed) }))
      reloadGroups()
      dropRenameDraft(group.group_id)
      setCreating(null)
    } catch (error) {
      if (!isAbortError(error)) setRenameError(accessAdminErrorMessage(error))
    } finally {
      endWrite()
    }
  }

  async function confirmAccount() {
    if (!dialog || dialog.kind === 'remove-member') return
    if (dialog.kind === 'reset') {
      if (resetPassword.length < 8 || resetPassword.length > 256) {
        setDialogError('密码无效')
        return
      }
      if (resetPassword !== resetPasswordAgain) {
        setDialogError('两次输入不一致')
        return
      }
    }
    if (!beginWrite()) return
    setDialogError(null)
    try {
      if (dialog.kind === 'disable') {
        const updated = await disableUser(dialog.user.user_id)
        setUsers((current) => ({ ...current, items: upsertUser(current.items, updated) }))
      } else if (dialog.kind === 'enable') {
        const updated = await enableUser(dialog.user.user_id)
        setUsers((current) => ({ ...current, items: upsertUser(current.items, updated) }))
      } else {
        await resetUserPassword(dialog.user.user_id, resetPassword)
      }
      reloadUsers()
      clearResetSecret()
      setDialog(null)
    } catch (error) {
      if (!isAbortError(error)) setDialogError(accessAdminErrorMessage(error))
    } finally {
      endWrite()
    }
  }

  async function confirmRemove(group: AccessGroupSummary) {
    if (!dialog || dialog.kind !== 'remove-member') return
    if (!beginWrite()) return
    setDialogError(null)
    const userId = dialog.member.user_id
    try {
      await removeMember(group.group_id, userId)
      if (selectedGroupRef.current === group.group_id) {
        setMembers((current) => current.groupId === group.group_id
          ? { ...current, items: current.items.filter((item) => item.user_id !== userId) }
          : current)
        reloadMembers(group.group_id)
      }
      setDialog(null)
    } catch (error) {
      if (!isAbortError(error)) setDialogError(accessAdminErrorMessage(error))
    } finally {
      endWrite()
    }
  }

  async function submitAddMember(group: AccessGroupSummary) {
    if (!memberToAdd) return
    if (!beginWrite()) return
    const userId = memberToAdd
    setMemberError(null)
    try {
      await addMember(group.group_id, userId)
      const account = users.items.find((item) => item.user_id === userId)
      if (account && selectedGroupRef.current === group.group_id) {
        setMembers((current) => {
          if (current.groupId !== group.group_id) return current
          if (current.items.some((item) => item.user_id === userId)) return current
          return { ...current, phase: 'ready', items: [...current.items, account].sort(byMember) }
        })
      }
      if (selectedGroupRef.current === group.group_id) reloadMembers(group.group_id)
      setMemberToAdd('')
    } catch (error) {
      if (!isAbortError(error)) setMemberError(accessAdminErrorMessage(error))
    } finally {
      endWrite()
    }
  }

  const selectedGroup = groups.items.find((group) => group.group_id === selectedGroupId) ?? null
  const visibleMembers = members.groupId === selectedGroupId ? members : { ...INITIAL_MEMBERS, groupId: selectedGroupId, phase: selectedGroupId ? 'loading' as const : 'idle' as const }
  const joinedIds = new Set(visibleMembers.items.map((item) => item.user_id))
  const candidates = users.items.filter((user) => user.disabled_at == null && !joinedIds.has(user.user_id)).sort(byUser)
  const accountDialog = dialog && (dialog.kind === 'disable' || dialog.kind === 'enable') ? dialog : null

  return (
    <div className="st-stack">
      <Panel
        flush
        title="账号"
        count={users.items.length || null}
        meta="账号不能删除，用户名创建后不能修改"
        action={<button type="button" className="btn sm secondary" disabled={writing} onClick={() => { setCreateError(null); setCreating('user') }}><Icon name="plus" size={13} />创建账号</button>}
      >
        {users.error && users.items.length > 0 ? <Retry message={users.error} onRetry={reloadUsers} /> : null}
        {users.items.length > 0 ? (
          <ul className="st-people">
            {users.items.map((user) => (
              <li key={user.user_id} className={user.disabled_at ? 'is-off' : undefined}>
                <Avatar name={user.display_name || user.username} />
                <span className="st-people__name"><b>{user.display_name || user.username}</b><small>{user.username}</small></span>
                <span className="st-people__role">{user.is_supervisor ? <><Icon name="shield" size={14} />主管理员</> : user.role === 'admin' ? '管理员' : user.role}</span>
                <State tone={user.disabled_at ? 'idle' : 'ok'}>{user.disabled_at ? <>已停用 <ShortTime value={user.disabled_at} /></> : '启用'}</State>
                {user.is_supervisor ? (
                  <button type="button" className="btn sm ghost" title="主管理员不可停用" onClick={() => setSelfPasswordOpen(true)} disabled={writing}>修改自己的密码</button>
                ) : (
                  <Menu
                    icon="more"
                    variant="ghost"
                    size="sm"
                    disabled={writing}
                    ariaLabel={`管理 ${user.username}`}
                    groups={[{ items: [
                      { label: '重置密码', icon: 'key', onSelect: () => { setDialogError(null); clearResetSecret(); setDialog({ kind: 'reset', user }) } },
                      user.disabled_at
                        ? { label: '启用账号', icon: 'play', onSelect: () => { setDialogError(null); setDialog({ kind: 'enable', user }) } }
                        : { label: '停用账号', icon: 'pause', danger: true, onSelect: () => { setDialogError(null); setDialog({ kind: 'disable', user }) } },
                    ] }]}
                  />
                )}
              </li>
            ))}
          </ul>
        ) : <ListState state={users} noun="账号" empty="创建一个普通管理员后会出现在这里。" onRetry={reloadUsers} />}
      </Panel>

      <Panel
        flush
        title="权限组"
        count={groups.items.length || null}
        meta="决定谁能查看受限记录；历史修订会引用，因此不能删除"
        action={<button type="button" className="btn sm secondary" disabled={writing} onClick={() => { setGroupError(null); setCreating('group') }}><Icon name="plus" size={13} />创建权限组</button>}
      >
        {groups.error && groups.items.length > 0 ? <Retry message={groups.error} onRetry={reloadGroups} /> : null}
        {groups.items.length === 0 ? <ListState state={groups} noun="权限组" empty="新建一个组后，才能把账号加进去。" onRetry={reloadGroups} /> : (
          <div className="st-groups">
            <ul className="st-groups__list" aria-label="权限组列表">
              {groups.items.map((group) => (
                <li key={group.group_id}>
                  <button type="button" aria-pressed={group.group_id === selectedGroupId} disabled={writing} onClick={() => selectGroup(group.group_id)}>{group.display_name}<Icon name="right" size={13} /></button>
                </li>
              ))}
            </ul>
            <section className="st-groups__detail" aria-label="成员">
              {selectedGroup ? (
                <>
                  <header>
                    <h3>{selectedGroup.display_name}</h3>
                    <button type="button" className="btn sm ghost" disabled={writing} onClick={() => { setRenameError(null); setCreating('rename') }}><Icon name="edit" size={13} />重命名</button>
                    <span className="st-groups__add">
                      <select
                        className="input"
                        aria-label="添加成员"
                        value={memberToAdd}
                        disabled={writing || visibleMembers.phase === 'loading' || candidates.length === 0}
                        onChange={(event) => setMemberToAdd(event.target.value)}
                      >
                        <option value="">{candidates.length === 0 ? '没有可添加的账号' : '选择账号'}</option>
                        {candidates.map((user) => <option key={user.user_id} value={user.user_id}>{user.display_name || user.username}（{user.username}）</option>)}
                      </select>
                      <button className="btn sm secondary" type="button" disabled={writing || visibleMembers.phase === 'loading' || !memberToAdd} onClick={() => void submitAddMember(selectedGroup)}>添加</button>
                    </span>
                  </header>
                  {memberError ? <Message tone="error">{memberError}</Message> : null}
                  {visibleMembers.error && visibleMembers.items.length > 0 ? <Retry message={visibleMembers.error} onRetry={() => reloadMembers(selectedGroup.group_id)} /> : null}
                  {visibleMembers.items.length === 0 ? <ListState state={visibleMembers} noun="成员" empty="从上方选择账号加入。停用的账号不会出现在名单中。" onRetry={() => reloadMembers(selectedGroup.group_id)} /> : (
                    <ul className="st-members">
                      {visibleMembers.items.map((member) => {
                        const missing = isMissingMember(member)
                        const name = missing ? '账号不可用' : member.display_name || member.username
                        const account = missing ? member.user_id : member.username
                        return (
                          <li key={member.user_id}>
                            <Avatar name={missing ? '?' : name} />
                            <span className="st-people__name"><b>{name}</b><small>{account}</small></span>
                            <button type="button" className="btn sm ghost" aria-label={`移出 ${account}`} disabled={writing} onClick={() => { setDialogError(null); setDialog({ kind: 'remove-member', member }) }}>移出</button>
                          </li>
                        )
                      })}
                    </ul>
                  )}
                </>
              ) : null}
            </section>
          </div>
        )}
      </Panel>

      <Modal open={creating === 'user'} onClose={closeForm} persistent={writing} size="sm" title="创建账号" footer={<DialogFooter label="创建账号" form="st-user-form" writing={writing} onCancel={closeForm} />}>
        <form id="st-user-form" className="st-form" onSubmit={(event) => void submitUser(event)}>
          <Input label="用户名" autoComplete="off" value={username} disabled={writing} hint="创建后不能修改" onChange={(event) => setUsername(event.target.value)} />
          <Input label="显示名" autoComplete="off" value={displayName} disabled={writing} hint="留空则与用户名相同" onChange={(event) => setDisplayName(event.target.value)} />
          <Input label="密码" type="password" autoComplete="new-password" value={password} disabled={writing} hint="至少 8 个字符" onChange={(event) => setPassword(event.target.value)} />
          {createError ? <Message tone="error">{createError}</Message> : null}
        </form>
      </Modal>

      <Modal open={creating === 'group'} onClose={closeForm} persistent={writing} size="sm" title="创建权限组" footer={<DialogFooter label="创建权限组" form="st-group-form" writing={writing} onCancel={closeForm} />}>
        <form id="st-group-form" className="st-form" onSubmit={(event) => void submitGroup(event)}>
          <Input label="新权限组名称" autoComplete="off" value={groupName} disabled={writing} onChange={(event) => setGroupName(event.target.value)} />
          {groupError ? <Message tone="error">{groupError}</Message> : null}
        </form>
      </Modal>

      <Modal open={creating === 'rename' && selectedGroup !== null} onClose={closeForm} persistent={writing} size="sm" title="重命名权限组" footer={<DialogFooter label="重命名" form="st-rename-form" writing={writing} onCancel={closeForm} />}>
        {selectedGroup ? (
          <form id="st-rename-form" className="st-form" onSubmit={(event) => void submitRename(event, selectedGroup)}>
            <Input
              label="组名称"
              autoComplete="off"
              value={renameDrafts[selectedGroup.group_id] ?? selectedGroup.display_name}
              disabled={writing}
              onChange={(event) => setRenameDrafts((current) => ({ ...current, [selectedGroup.group_id]: event.target.value }))}
            />
            {renameError ? <Message tone="error">{renameError}</Message> : null}
          </form>
        ) : null}
      </Modal>

      <Modal
        open={accountDialog !== null}
        onClose={requestDismiss}
        persistent={writing}
        size="sm"
        dialogRole="alertdialog"
        title={accountDialog?.kind === 'enable' ? '启用账号' : '停用账号'}
        footer={<DialogFooter label={accountDialog?.kind === 'enable' ? '确认启用' : '确认停用'} danger={accountDialog?.kind === 'disable'} writing={writing} onConfirm={() => void confirmAccount()} onCancel={requestDismiss} />}
      >
        <p>
          {accountDialog?.kind === 'disable'
            ? `确认停用账号“${accountDialog.user.username}”？该账号将无法登录，现有会话会立即失效。`
            : `确认重新启用账号“${accountDialog?.user.username}”？需要使用密码重新登录，原会话不会恢复。`}
        </p>
        {dialogError ? <Message tone="error">{dialogError}</Message> : null}
      </Modal>

      <Modal open={dialog?.kind === 'reset'} onClose={requestDismiss} persistent={writing} size="sm" title="重置密码" footer={<DialogFooter label="确认重置" form="st-reset-form" writing={writing} onCancel={requestDismiss} />}>
        {dialog?.kind === 'reset' ? (
          <form id="st-reset-form" className="st-form" onSubmit={(event) => { event.preventDefault(); void confirmAccount() }}>
            <p>为“{dialog.user.username}”设置新密码。该账号需要用新密码重新登录，已停用的账号不会因此启用。</p>
            <Input label="新密码" type="password" autoComplete="new-password" value={resetPassword} disabled={writing} hint="至少 8 个字符" onChange={(event) => setResetPassword(event.target.value)} />
            <Input label="再输入一次" type="password" autoComplete="new-password" value={resetPasswordAgain} disabled={writing} onChange={(event) => setResetPasswordAgain(event.target.value)} />
            {dialogError ? <Message tone="error">{dialogError}</Message> : null}
          </form>
        ) : null}
      </Modal>

      <Modal
        open={dialog?.kind === 'remove-member' && selectedGroup !== null}
        onClose={requestDismiss}
        persistent={writing}
        size="sm"
        dialogRole="alertdialog"
        title="移出成员"
        footer={selectedGroup ? <DialogFooter label="确认移出" danger writing={writing} onConfirm={() => void confirmRemove(selectedGroup)} onCancel={requestDismiss} /> : null}
      >
        {dialog?.kind === 'remove-member' && selectedGroup ? (
          <p>确认将{isMissingMember(dialog.member) ? `账号不可用（${dialog.member.user_id}）` : `“${dialog.member.username}”`}移出权限组“{selectedGroup.display_name}”？</p>
        ) : null}
        {dialogError ? <Message tone="error">{dialogError}</Message> : null}
      </Modal>

      {selfPasswordOpen ? <ChangePasswordModal onClose={() => setSelfPasswordOpen(false)} /> : null}
    </div>
  )
}

/** form 指定时提交该表单，否则由 onConfirm 处理。 */
function DialogFooter({ label, form, danger, writing, onConfirm, onCancel }: { label: string; form?: string; danger?: boolean; writing: boolean; onConfirm?: () => void; onCancel: () => void }) {
  return (
    <>
      <button type="button" className="btn ghost" onClick={onCancel} disabled={writing}>取消</button>
      <button type={form ? 'submit' : 'button'} form={form} onClick={onConfirm} className={danger ? 'btn danger' : 'btn primary'} disabled={writing}>{writing ? '正在提交…' : label}</button>
    </>
  )
}

function Avatar({ name }: { name: string }) {
  return <span className="st-avatar" aria-hidden="true">{[...name.trim()][0]}</span>
}

function Retry({ message, onRetry }: { message: string; onRetry: () => void }) {
  return <Message tone="error">{message} <button type="button" className="btn-text" onClick={onRetry}>重试</button></Message>
}

function ListState({ state, noun, empty, onRetry }: { state: { phase: 'idle' | ResourcePhase; error: string | null }; noun: string; empty: string; onRetry: () => void }) {
  if (state.phase === 'loading' || state.phase === 'idle') return <PageState kind="loading" title={`正在读取${noun}`} surface="empty" compact />
  if (state.phase === 'error') {
    return <PageState kind="error" title={`${noun}列表不可用`} description={state.error ?? '用户与权限服务暂不可用'} action={<button type="button" className="btn sm secondary" onClick={onRetry}>重试</button>} surface="empty" compact />
  }
  return <PageState kind="empty" title={`还没有${noun}`} description={empty} surface="empty" compact />
}

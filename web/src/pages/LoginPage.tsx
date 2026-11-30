import { useRef, useState, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { ApiError } from '../lib/api'
import { useAuth } from '../lib/auth-context'
import { SourceLinks } from '../components/SourceLinks'
import './LoginPage.css'

function safeNextPath(raw: string | null): string {
  if (!raw) return '/'
  if (!raw.startsWith('/') || raw.startsWith('//') || raw.includes('\\')) return '/'
  return raw
}

export function LoginPage() {
  const { login } = useAuth()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const passwordRef = useRef<HTMLInputElement>(null)

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setError(null)
    setSubmitting(true)
    try {
      await login(username, password)
      const next = safeNextPath(params.get('next'))
      navigate(next, { replace: true })
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) {
        setError('用户名或密码不正确')
      } else {
        setError('登录服务异常，请检查服务状态或稍后重试')
      }
      // 提交期间按钮被禁用，焦点会落到 body；失败后回到密码框并选中，便于直接重输。
      passwordRef.current?.focus()
      passwordRef.current?.select()
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="login-page">
      <form className="login-page__card" onSubmit={onSubmit}>
        <div className="login-page__brand">
          <div className="login-page__brand-zh">候风</div>
          <div className="login-page__brand-en">舰队控制面</div>
        </div>
        {error && <p id="login-error" className="login-page__error" role="alert">{error}</p>}
        <div className="login-page__field">
          <label htmlFor="login-username">用户名</label>
          <input
            id="login-username"
            type="text"
            autoComplete="username"
            placeholder="admin"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </div>
        <div className="login-page__field">
          <label htmlFor="login-password">密码</label>
          <input
            id="login-password"
            ref={passwordRef}
            type="password"
            aria-invalid={error === '用户名或密码不正确' || undefined}
            aria-describedby={error ? 'login-error' : undefined}
            autoComplete="current-password"
            placeholder="••••••••"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </div>
        <button type="submit" className="lc-btn" disabled={submitting}>
          {submitting ? '登录中…' : '登录'}
        </button>
      </form>
      <div className="login-page__footer">仅授权人员 · <SourceLinks /></div>
    </div>
  )
}

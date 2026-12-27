import { visualAttrs } from '../ui/visualAttrs'
import { useMemo, useRef, useState, type CSSProperties, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { Icon } from '../ui'

import { Input } from '../components/atoms'
import { SourceLinks } from '../components/SourceLinks'
import { ApiError } from '../lib/api'
import { useAuth } from '../lib/auth-context'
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
  const next = safeNextPath(params.get('next'))

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setError(null)
    setSubmitting(true)
    try {
      await login(username, password)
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
      <div className="lg-field">
        <WindField />
        <p className="lg-brand">
          <svg width="38" height="38" viewBox="0 0 36 36" fill="none" stroke="currentColor" strokeWidth="2.8" strokeLinecap="round" aria-hidden="true"><path d="M4 13h16a5 5 0 1 0-5-5M2 19h26a5 5 0 1 0-4-8M6 25h12a4 4 0 1 1-4 4" /></svg>
          <span>候风<small>舰队控制面</small></span>
        </p>
      </div>
      <main className="lg-side">
        <form className="lg-form" onSubmit={onSubmit}>
          <h1>登录</h1>
          <p className="lg-next">{next === '/' ? '仅授权人员' : '登录后回到刚才的页面'}</p>
          <Input id="login-username" label="用户名" type="text" autoComplete="username" autoCapitalize="none" spellCheck={false} value={username} onChange={(e) => setUsername(e.target.value)} />
          <Input
            id="login-password"
            ref={passwordRef}
            label="密码"
            type="password"
            aria-invalid={error === '用户名或密码不正确' || undefined}
            aria-describedby={error ? 'login-error' : undefined}
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          {error ? <p id="login-error" className="lg-error" role="alert"><Icon name="critical" size={15} />{error}</p> : null}
          <button type="submit" className="btn lg primary" disabled={submitting}>{submitting ? '登录中…' : '登录'}</button>
        </form>
        <footer className="lg-foot"><SourceLinks /></footer>
      </main>
    </div>
  )
}

const R = 172
/** Height at `x` of the streamline that carries `psi` far upstream, for a uniform wind parting around a disc of radius R. */
function streamY(x: number, psi: number): number {
  let low = Math.sqrt(Math.max(0, R * R - x * x)), high = psi + R
  for (let i = 0; i < 26; i++) {
    const y = (low + high) / 2
    if (y * (1 - R * R / (x * x + y * y)) < psi) low = y
    else high = y
  }
  return (low + high) / 2
}

/** 风遇到罗盘会分开再合拢。线是真实的绕流解，不是装饰曲线。 */
function WindField() {
  const lines = useMemo(() => Array.from({ length: 23 }, (_, i) => {
    const psi = 7 + i * 25 + i * i * .55
    // Denser where the wind parts, so the bend stays a curve.
    const half: Array<readonly [number, number]> = []
    for (let x = -1036; x <= 1036; x += Math.abs(x) < 300 ? 4 : 28) half.push([x, streamY(x, psi)])
    const path = (sign: number) => 'M' + half.map(([x, y]) => `${x} ${(y * sign).toFixed(1)}`).join('L')
    return { i, up: path(-1), down: path(1) }
  }), [])
  const at = (deg: number, r: number) => { const a = (deg - 90) * Math.PI / 180; return `${(r * Math.cos(a)).toFixed(2)} ${(r * Math.sin(a)).toFixed(2)}` }
  return (
    <svg className="lg-wind" viewBox="-460 -450 920 900" preserveAspectRatio="xMidYMid slice" aria-hidden="true">
      <g transform="rotate(-14)">
        {lines.map(({ i, up, down }) => (
          <g key={i} {...visualAttrs({ '--i': i, '--near': Math.max(0, 1 - i / 13) } as CSSProperties)}>
            <path d={up} pathLength="1" /><path d={down} pathLength="1" />
          </g>
        ))}
      </g>
      <circle className="lg-disc" r={R - 10} />
      {Array.from({ length: 72 }, (_, i) => <path key={i} className={i % 18 === 0 ? 'lg-tick is-main' : i % 6 === 0 ? 'lg-tick is-six' : 'lg-tick'} d={`M${at(i * 5, 158)}L${at(i * 5, i % 18 === 0 ? 142 : i % 6 === 0 ? 147 : 152)}`} />)}
      <circle className="lg-orbit" r="84" />
      {['北', '东', '南', '西'].map((name, i) => <text key={name} x={[0, 120, 0, -120][i]} y={[-120, 0, 120, 0][i]}>{name}</text>)}
      <g className="lg-needle"><path d="M-70 0L0-7L104 0L0 7Z" /><path d="M-70 0L0-7V7Z" /></g>
      <circle className="lg-pin" r="4.5" />
    </svg>
  )
}

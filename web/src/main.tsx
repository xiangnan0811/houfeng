import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { RouterProvider } from 'react-router-dom'

import './styles/reset.css'
import './styles/tokens.css'
import './index.css'
import './styles/modernize.css'
import './ui/tokens.css'
import './ui/base.css'
import './ui/controls.css'
import './ui/kit.css'
import './ui/shell.css'
import './ui/geometry.css'
import { nativeMeasurements } from './ui/visualAttrs'
import { router } from './app/router'
import { AppBoot } from './app/AppBoot'
import { AppErrorBoundary } from './app/AppErrorBoundary'
import { AuthProvider } from './lib/auth-context'
import { ThemeProvider } from './lib/theme-context'

import { PageState } from './components/PageState'

const root = createRoot(document.getElementById('root')!)
const app = (
  <StrictMode>
    <AppErrorBoundary>
      <ThemeProvider>
        <AuthProvider>
          <AppBoot />
          <RouterProvider router={router} />
        </AuthProvider>
      </ThemeProvider>
    </AppErrorBoundary>
  </StrictMode>
)

async function mountWithGeometry() {
  root.render(<PageState kind="loading" title="正在加载图表样式" />)
  try {
    await import('./ui/geometry.css?compat')
  } catch {
    root.render(
      <PageState
        kind="error"
        title="图表样式加载失败"
        description="请检查网络后重新加载。"
        action={<button className="btn md primary" onClick={() => window.location.reload()}>重新加载</button>}
      />,
    )
    return
  }
  root.render(app)
}

if (nativeMeasurements) root.render(app)
else void mountWithGeometry()

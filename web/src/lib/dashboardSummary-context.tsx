import { createContext, useContext, useMemo, type ReactNode } from 'react'

import type { DashboardSummarySource } from './dashboardSummary'

export type DashboardSummaryContextValue = DashboardSummarySource

const DashboardSummaryContext = createContext<DashboardSummaryContextValue | null>(null)

export function DashboardSummaryProvider({
  summary,
  loadedAt,
  retryOverview,
  children,
}: DashboardSummaryContextValue & { children: ReactNode }) {
  const value = useMemo(
    () => ({ summary, loadedAt, retryOverview }),
    [summary, loadedAt, retryOverview],
  )

  return (
    <DashboardSummaryContext.Provider value={value}>
      {children}
    </DashboardSummaryContext.Provider>
  )
}

/**
 * Returns the shell's shared summary stream, or null without a provider
 * (the authenticated shell mounts it; standalone page tests do not).
 */
// eslint-disable-next-line react-refresh/only-export-components -- Provider+hook colocation matches theme-context
export function useDashboardSummaryOptional(): DashboardSummaryContextValue | null {
  return useContext(DashboardSummaryContext)
}

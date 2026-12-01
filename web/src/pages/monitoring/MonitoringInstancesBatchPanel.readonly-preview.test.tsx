import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import { MonitoringInstancesBatchPanel } from './MonitoringInstancesBatchPanel'

vi.mock('../../lib/readOnlyPreview', () => ({
  READ_ONLY_PREVIEW: true,
}))

describe('MonitoringInstancesBatchPanel in read-only preview', () => {
  it('does not offer starting an agent upgrade', () => {
    render(
      <MemoryRouter>
        <MonitoringInstancesBatchPanel
          selectedCount={1}
          confirmedBatchCount={1}
          batchSubmitting={false}
          batchError={null}
          commandOpen={false}
          commandID=""
          pendingBatchAction={null}
          navigationLocked={false}
          compareHref=""
          compareState={{}}
          onBatchAction={vi.fn()}
          onCommandOpenChange={vi.fn()}
          onCommandIDChange={vi.fn()}
          onExecuteBatchCommand={vi.fn()}
          onConfirmBatchPause={vi.fn()}
          onCancelBatchPause={vi.fn()}
        />
      </MemoryRouter>,
    )

    fireEvent.click(screen.getByRole('button', { name: '批量操作' }))

    expect(screen.getByRole('menuitem', { name: '执行命令…' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: '在线升级 agent…' })).toBeNull()
  })
})

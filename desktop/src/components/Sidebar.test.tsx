import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { Sidebar } from './Sidebar'

describe('Sidebar', () => {
  it('renders navigation and agent queue', () => {
    render(
      <Sidebar
        runs={[
          {
            id: 'r1',
            space_id: 's1',
            status: 'working',
            provider: 'mock',
            model: 'mock-demo',
            prompt: 'hi',
            cost_usd: 0.01,
            tokens_in: 1,
            tokens_out: 2,
            latency_ms: 10,
            created_at: '',
            updated_at: '',
          },
        ]}
        spaces={[{ id: 's1', name: 'Default', path: '/tmp' }]}
        activeSpaceId="s1"
        selectedRunId="r1"
        view="studio"
        theme="dark"
        onThemeCycle={vi.fn()}
        onViewChange={vi.fn()}
        onSelectRun={vi.fn()}
        onSelectSpace={vi.fn()}
        onNewSpace={vi.fn()}
      />,
    )
    expect(screen.getByText('Chat')).toBeInTheDocument()
    expect(screen.getByText('Agents')).toBeInTheDocument()
    expect(screen.getByText('mock-demo')).toBeInTheDocument()
    expect(screen.getByText(/Working/)).toBeInTheDocument()
    expect(screen.getByText('Default')).toBeInTheDocument()
    expect(screen.getByText(/Connect an agent/)).toBeInTheDocument()
  })
})

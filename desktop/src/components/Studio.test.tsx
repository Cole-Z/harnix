import { render, waitFor } from '@testing-library/react'
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { Studio } from './Studio'
import type { StreamEvent } from '../lib/api'

const subscribeRunEvents = vi.fn()

vi.mock('../lib/api', async (importOriginal) => {
  const orig = await importOriginal<typeof import('../lib/api')>()
  return {
    ...orig,
    api: {
      ...orig.api,
      subscribeRunEvents: (...args: unknown[]) => subscribeRunEvents(...args),
      createRun: vi.fn(),
      cancelRun: vi.fn(),
      respondApproval: vi.fn(),
      transcribeVoice: vi.fn(),
    },
  }
})

vi.mock('../lib/native', () => ({
  notifyOS: vi.fn(),
}))

describe('Studio', () => {
  beforeEach(() => {
    subscribeRunEvents.mockReset()
    subscribeRunEvents.mockReturnValue(() => {})
  })

  it('clears events when selectedRunId changes', async () => {
    let onEvent: ((ev: StreamEvent) => void) | undefined
    subscribeRunEvents.mockImplementation((_id: string, handler: { onEvent: (ev: StreamEvent) => void }) => {
      onEvent = handler.onEvent
      return () => {}
    })

    const base = {
      spaces: [{ id: 's1', name: 'S', path: '/tmp' }],
      activeSpaceId: 's1',
      runs: [
        {
          id: 'r1',
          space_id: 's1',
          status: 'done',
          provider: 'mock',
          model: 'm',
          prompt: 'a',
          cost_usd: 0,
          tokens_in: 0,
          tokens_out: 0,
          latency_ms: 0,
          created_at: '',
          updated_at: '',
        },
        {
          id: 'r2',
          space_id: 's1',
          status: 'done',
          provider: 'mock',
          model: 'm',
          prompt: 'b',
          cost_usd: 0,
          tokens_in: 0,
          tokens_out: 0,
          latency_ms: 0,
          created_at: '',
          updated_at: '',
        },
      ],
      onRunCreated: vi.fn(),
      onRefreshRuns: vi.fn(),
    }

    const { rerender, queryByText } = render(<Studio {...base} selectedRunId="r1" />)

    onEvent?.({ ts: '1', type: 'model_delta', payload: { delta: 'only-run-1' } })
    await waitFor(() => {
      expect(queryByText(/only-run-1/)).toBeInTheDocument()
    })

    rerender(<Studio {...base} selectedRunId="r2" />)
    await waitFor(() => {
      expect(queryByText(/only-run-1/)).not.toBeInTheDocument()
    })

    expect(subscribeRunEvents).toHaveBeenCalledWith('r2', expect.any(Object))
  })
})
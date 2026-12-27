import { fireEvent, render, waitFor } from '@testing-library/react'
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { Studio } from './Studio'
import type { StreamEvent } from '../lib/api'

const subscribeRunEvents = vi.fn()
const createRun = vi.fn()
const setSpaceTrust = vi.fn()

vi.mock('../lib/api', async (importOriginal) => {
  const orig = await importOriginal<typeof import('../lib/api')>()
  return {
    ...orig,
    api: {
      ...orig.api,
      subscribeRunEvents: (...args: unknown[]) => subscribeRunEvents(...args),
      createRun: (...args: unknown[]) => createRun(...args),
      cancelRun: vi.fn(),
      respondApproval: vi.fn(),
      transcribeVoice: vi.fn(),
      setSpaceTrust: (...args: unknown[]) => setSpaceTrust(...args),
    },
  }
})

vi.mock('../lib/native', () => ({
  notifyOS: vi.fn(),
}))

vi.mock('../lib/onboarding', () => ({
  markSetupStep: vi.fn(),
}))

describe('Studio', () => {
  beforeEach(() => {
    subscribeRunEvents.mockReset()
    subscribeRunEvents.mockReturnValue(() => {})
    createRun.mockReset()
    setSpaceTrust.mockReset()
  })

  it('isolates transcript events per chat session tab', async () => {
    let onEvent: ((ev: StreamEvent) => void) | undefined
    subscribeRunEvents.mockImplementation((_id: string, handler: { onEvent: (ev: StreamEvent) => void }) => {
      onEvent = handler.onEvent
      return () => {}
    })

    const base = {
      spaces: [{ id: 's1', name: 'S', path: '/tmp', trust: 'trusted' }],
      activeSpaceId: 's1',
      runs: [
        {
          id: 'r1',
          space_id: 's1',
          session_id: 'sess-a',
          status: 'done',
          provider: 'mock',
          model: 'm',
          prompt: 'a',
          cost_usd: 0,
          tokens_in: 0,
          tokens_out: 0,
          latency_ms: 0,
          created_at: '2020-01-01T00:00:00Z',
          updated_at: '2020-01-01T00:00:01Z',
        },
        {
          id: 'r2',
          space_id: 's1',
          session_id: 'sess-b',
          status: 'done',
          provider: 'mock',
          model: 'm',
          prompt: 'b',
          cost_usd: 0,
          tokens_in: 0,
          tokens_out: 0,
          latency_ms: 0,
          created_at: '2020-01-02T00:00:00Z',
          updated_at: '2020-01-02T00:00:01Z',
        },
      ],
      onRunCreated: vi.fn(),
      onRefreshRuns: vi.fn(),
    }

    const { rerender, queryByText } = render(<Studio {...base} selectedRunId="r1" />)

    onEvent?.({ ts: '1', type: 'model_delta', payload: { text: 'only-run-1' } })
    await waitFor(() => {
      expect(queryByText(/only-run-1/)).toBeInTheDocument()
    })

    rerender(<Studio {...base} selectedRunId="r2" />)
    await waitFor(() => {
      expect(queryByText(/only-run-1/)).not.toBeInTheDocument()
    })

    expect(subscribeRunEvents).toHaveBeenCalledWith('r2', expect.any(Object))
  })

  it('sends on Enter and inserts newline on Shift+Enter', async () => {
    createRun.mockResolvedValue({
      id: 'r-new',
      space_id: 's1',
      session_id: 'sess-new',
      status: 'working',
      provider: 'mock',
      model: 'mock-demo',
      prompt: 'hello',
      cost_usd: 0,
      tokens_in: 0,
      tokens_out: 0,
      latency_ms: 0,
      created_at: '',
      updated_at: '',
    })

    const { getByPlaceholderText } = render(
      <Studio
        spaces={[{ id: 's1', name: 'S', path: '/tmp', trust: 'trusted' }]}
        activeSpaceId="s1"
        runs={[]}
        selectedRunId={null}
        onRunCreated={vi.fn()}
        onRefreshRuns={vi.fn()}
      />,
    )

    const ta = getByPlaceholderText(/Message your agent/i) as HTMLTextAreaElement
    fireEvent.change(ta, { target: { value: 'hello' } })
    fireEvent.keyDown(ta, { key: 'Enter', shiftKey: true })
    expect(createRun).not.toHaveBeenCalled()

    fireEvent.keyDown(ta, { key: 'Enter', shiftKey: false })
    await waitFor(() => {
      expect(createRun).toHaveBeenCalled()
    })
  })

  it('trusts a folder via Trust Folder and surfaces API errors', async () => {
    setSpaceTrust.mockResolvedValue({
      id: 's1',
      name: 'Desktop',
      path: '/Users/cole/Desktop',
      trust: 'trusted',
    })
    const onSpaceUpdated = vi.fn()
    const { getByRole, queryByText, rerender } = render(
      <Studio
        spaces={[{ id: 's1', name: 'Desktop', path: '/Users/cole/Desktop', trust: 'untrusted' }]}
        activeSpaceId="s1"
        runs={[]}
        selectedRunId={null}
        onRunCreated={vi.fn()}
        onRefreshRuns={vi.fn()}
        onSpaceUpdated={onSpaceUpdated}
      />,
    )

    expect(queryByText(/Trust this Space/i)).toBeInTheDocument()
    fireEvent.click(getByRole('button', { name: /Trust folder/i }))
    await waitFor(() => {
      expect(setSpaceTrust).toHaveBeenCalledWith('s1', 'trusted')
      expect(onSpaceUpdated).toHaveBeenCalled()
    })

    setSpaceTrust.mockRejectedValueOnce(new Error('daemon offline'))
    rerender(
      <Studio
        spaces={[{ id: 's1', name: 'Desktop', path: '/Users/cole/Desktop', trust: 'untrusted' }]}
        activeSpaceId="s1"
        runs={[]}
        selectedRunId={null}
        onRunCreated={vi.fn()}
        onRefreshRuns={vi.fn()}
        onSpaceUpdated={onSpaceUpdated}
      />,
    )
    fireEvent.click(getByRole('button', { name: /Trust folder/i }))
    await waitFor(() => {
      expect(queryByText(/daemon offline/i)).toBeInTheDocument()
    })
  })

  it('keeps a new-chat draft when runs refresh after a prior send', async () => {
    const run = {
      id: 'r1',
      space_id: 's1',
      session_id: 'sess-a',
      status: 'done',
      provider: 'mock',
      model: 'm',
      prompt: 'first',
      cost_usd: 0,
      tokens_in: 0,
      tokens_out: 0,
      latency_ms: 0,
      created_at: '2020-01-01T00:00:00Z',
      updated_at: '2020-01-01T00:00:01Z',
    }
    const props = {
      spaces: [{ id: 's1', name: 'S', path: '/tmp', trust: 'trusted' }],
      activeSpaceId: 's1',
      runs: [run],
      selectedRunId: 'r1',
      onRunCreated: vi.fn(),
      onRefreshRuns: vi.fn(),
    }
    const { getByPlaceholderText, getByRole, rerender } = render(<Studio {...props} />)
    fireEvent.click(getByRole('button', { name: /New chat/i }))
    const ta = getByPlaceholderText(/Message your agent/i) as HTMLTextAreaElement
    fireEvent.change(ta, { target: { value: 'keep this draft' } })
    expect(ta.value).toBe('keep this draft')

    const composer = getByPlaceholderText(/Message your agent/i)
    const mountId = composer.closest('[data-testid="composer"]')?.getAttribute('data-mount-id')

    rerender(<Studio {...props} runs={[{ ...run }]} spaces={[{ ...props.spaces[0] }]} />)
    await waitFor(() => {
      expect((getByPlaceholderText(/Message your agent/i) as HTMLTextAreaElement).value).toBe(
        'keep this draft',
      )
    })
    expect(
      getByPlaceholderText(/Message your agent/i)
        .closest('[data-testid="composer"]')
        ?.getAttribute('data-mount-id'),
    ).toBe(mountId)
  })

  it('fills the composer when Try mock demo is clicked', async () => {
    const { getByPlaceholderText, getByRole } = render(
      <Studio
        spaces={[{ id: 's1', name: 'S', path: '/tmp', trust: 'trusted' }]}
        activeSpaceId="s1"
        runs={[]}
        selectedRunId={null}
        onRunCreated={vi.fn()}
        onRefreshRuns={vi.fn()}
      />,
    )
    fireEvent.click(getByRole('button', { name: /Try mock demo/i }))
    await waitFor(() => {
      expect((getByPlaceholderText(/Message your agent/i) as HTMLTextAreaElement).value).toBe(
        'Summarize what Harnix Mission Control does in two sentences.',
      )
    })
  })

  it('does not leak another Space transcript into a new empty chat', async () => {
    let onEvent: ((ev: StreamEvent) => void) | undefined
    subscribeRunEvents.mockImplementation((_id: string, handler: { onEvent: (ev: StreamEvent) => void }) => {
      onEvent = handler.onEvent
      return () => {}
    })
    const run = {
      id: 'r1',
      space_id: 's1',
      session_id: 'sess-a',
      status: 'done',
      provider: 'mock',
      model: 'm',
      prompt: 'first',
      cost_usd: 0,
      tokens_in: 0,
      tokens_out: 0,
      latency_ms: 0,
      created_at: '2020-01-01T00:00:00Z',
      updated_at: '2020-01-01T00:00:01Z',
    }
    const { queryByText, rerender } = render(
      <Studio
        spaces={[
          { id: 's1', name: 'One', path: '/tmp/one', trust: 'trusted' },
          { id: 's2', name: 'Two', path: '/tmp/two', trust: 'untrusted' },
        ]}
        activeSpaceId="s1"
        runs={[run]}
        selectedRunId="r1"
        onRunCreated={vi.fn()}
        onRefreshRuns={vi.fn()}
      />,
    )
    onEvent?.({ ts: '1', type: 'model_delta', payload: { text: 'space-one-only' } })
    await waitFor(() => {
      expect(queryByText(/space-one-only/)).toBeInTheDocument()
    })

    rerender(
      <Studio
        spaces={[
          { id: 's1', name: 'One', path: '/tmp/one', trust: 'trusted' },
          { id: 's2', name: 'Two', path: '/tmp/two', trust: 'untrusted' },
        ]}
        activeSpaceId="s2"
        runs={[run]}
        selectedRunId="r1"
        onRunCreated={vi.fn()}
        onRefreshRuns={vi.fn()}
      />,
    )
    await waitFor(() => {
      expect(queryByText(/space-one-only/)).not.toBeInTheDocument()
      expect(queryByText(/Ready when you are/i)).toBeInTheDocument()
    })
  })

  it('keeps same-chat typing across polling refreshes and stream events', async () => {
    let onEvent: ((ev: StreamEvent) => void) | undefined
    subscribeRunEvents.mockImplementation((_id: string, handler: { onEvent: (ev: StreamEvent) => void }) => {
      onEvent = handler.onEvent
      return () => {}
    })
    const run = {
      id: 'r1',
      space_id: 's1',
      session_id: 'sess-a',
      status: 'working',
      provider: 'mock',
      model: 'm',
      prompt: 'first',
      cost_usd: 0,
      tokens_in: 0,
      tokens_out: 0,
      latency_ms: 0,
      created_at: '2020-01-01T00:00:00Z',
      updated_at: '2020-01-01T00:00:01Z',
    }
    const props = {
      spaces: [{ id: 's1', name: 'S', path: '/tmp', trust: 'trusted' }],
      activeSpaceId: 's1',
      runs: [run],
      selectedRunId: 'r1',
      onRunCreated: vi.fn(),
      onRefreshRuns: vi.fn(),
    }
    const { getByPlaceholderText, rerender } = render(<Studio {...props} />)
    const ta = getByPlaceholderText(/Message your agent/i) as HTMLTextAreaElement
    fireEvent.change(ta, { target: { value: 'still typing' } })
    onEvent?.({ ts: '1', type: 'model_delta', seq: 1, payload: { text: 'hello' } })
    rerender(
      <Studio
        {...props}
        runs={[{ ...run, updated_at: '2020-01-01T00:00:09Z' }]}
        spaces={[{ ...props.spaces[0] }]}
      />,
    )
    await waitFor(() => {
      expect((getByPlaceholderText(/Message your agent/i) as HTMLTextAreaElement).value).toBe(
        'still typing',
      )
    })
  })
})

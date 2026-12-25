import { describe, expect, it } from 'vitest'
import { sortAgentsByStatus } from './sortAgents'

describe('sortAgentsByStatus', () => {
  it('orders blocked → working → done → idle', () => {
    const runs = [
      { status: 'idle', updated_at: '2026-01-01T00:00:00Z' },
      { status: 'done', updated_at: '2026-01-01T00:00:00Z' },
      { status: 'blocked', updated_at: '2026-01-01T00:00:00Z' },
      { status: 'working', updated_at: '2026-01-01T00:00:00Z' },
    ]
    expect(sortAgentsByStatus(runs).map((r) => r.status)).toEqual([
      'blocked',
      'working',
      'done',
      'idle',
    ])
  })
})
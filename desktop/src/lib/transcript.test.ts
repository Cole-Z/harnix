import { describe, expect, it } from 'vitest'
import { buildTranscriptItems } from './transcript'

describe('buildTranscriptItems', () => {
  it('renders tool args from arguments and output from output_preview', () => {
    const items = buildTranscriptItems([
      { ts: '1', type: 'tool_start', payload: { name: 'read', id: 'c1', arguments: { path: '/tmp/x' } } },
      {
        ts: '2',
        type: 'tool_end',
        payload: { name: 'read', id: 'c1', output_preview: 'hello world' },
      },
    ])
    const tool = items.find((i) => i.kind === 'tool')
    expect(tool?.kind).toBe('tool')
    if (tool?.kind === 'tool') {
      expect(tool.args).toEqual({ path: '/tmp/x' })
      expect(tool.output).toBe('hello world')
      expect(tool.status).toBe('done')
    }
  })

  it('falls back to args and result fields', () => {
    const items = buildTranscriptItems([
      { ts: '1', type: 'tool_start', payload: { tool: 'shell', args: { cmd: 'ls' } } },
      { ts: '2', type: 'tool_end', payload: { tool: 'shell', result: 'ok' } },
    ])
    const tool = items.find((i) => i.kind === 'tool')
    if (tool?.kind === 'tool') {
      expect(tool.args).toEqual({ cmd: 'ls' })
      expect(tool.output).toBe('ok')
    }
  })
})
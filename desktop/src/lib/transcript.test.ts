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

  it('keeps tool keys unique when later turns reuse call ids', () => {
    const items = buildTranscriptItems([
      { ts: '1', type: 'tool_start', run_id: 'r1', seq: 1, payload: { name: 'search', id: 'call_1' } },
      { ts: '2', type: 'tool_end', run_id: 'r1', seq: 2, payload: { name: 'search', id: 'call_1' } },
      { ts: '3', type: 'tool_start', run_id: 'r2', seq: 1, payload: { name: 'search', id: 'call_1' } },
      { ts: '4', type: 'tool_end', run_id: 'r2', seq: 2, payload: { name: 'search', id: 'call_1' } },
    ])
    const keys = items.filter((i) => i.kind === 'tool').map((i) => i.key)
    expect(new Set(keys).size).toBe(keys.length)
  })

  it('parses arguments when sent as a JSON string', () => {
    const items = buildTranscriptItems([
      {
        ts: '1',
        type: 'tool_start',
        payload: { name: 'search', id: 'c2', arguments: '{"query":"README"}' },
      },
      { ts: '2', type: 'tool_end', payload: { name: 'search', id: 'c2', output_preview: 'hit' } },
    ])
    const tool = items.find((i) => i.kind === 'tool')
    if (tool?.kind === 'tool') {
      expect(tool.args).toEqual({ query: 'README' })
    }
  })

  it('does not duplicate prose when model_done repeats streamed text', () => {
    const items = buildTranscriptItems([
      { ts: '1', type: 'model_delta', payload: { text: 'Hello ' } },
      { ts: '2', type: 'model_delta', payload: { text: 'world' } },
      { ts: '3', type: 'model_done', payload: { text: 'Hello world' } },
    ])
    const prose = items.filter((i) => i.kind === 'prose')
    expect(prose).toHaveLength(1)
    if (prose[0]?.kind === 'prose') {
      expect(prose[0].markdown.trim()).toBe('Hello world')
    }
  })
})
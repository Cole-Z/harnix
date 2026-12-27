import type { StreamEvent } from './api'

export type ToolStatus = 'running' | 'done' | 'denied' | 'error'

export type TranscriptItem =
  | { kind: 'prose'; key: string; markdown: string }
  | {
      kind: 'tool'
      key: string
      name: string
      args?: Record<string, unknown>
      output?: string
      status: ToolStatus
    }

function textFromPayload(payload?: Record<string, unknown>): string {
  if (!payload) return ''
  if (typeof payload.text === 'string') return payload.text
  if (typeof payload.delta === 'string') return payload.delta
  if (typeof payload.content === 'string') return payload.content
  return ''
}

function toolName(payload?: Record<string, unknown>): string {
  if (!payload) return 'tool'
  const n = payload.name ?? payload.tool
  return n != null ? String(n) : 'tool'
}

function toolArgs(payload?: Record<string, unknown>): Record<string, unknown> | undefined {
  if (!payload) return undefined
  const raw = payload.arguments ?? payload.args
  if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
    return raw as Record<string, unknown>
  }
  if (typeof raw === 'string' && raw.trim() !== '') {
    try {
      const parsed = JSON.parse(raw) as unknown
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        return parsed as Record<string, unknown>
      }
    } catch {
      return { raw }
    }
  }
  return undefined
}

function toolOutput(payload?: Record<string, unknown>): string | undefined {
  if (!payload) return undefined
  const preview = payload.output_preview ?? payload.result ?? payload.output
  if (preview == null) return undefined
  return String(preview)
}

const PROSE_BREAK_TYPES = new Set([
  'step_start',
  'step_end',
  'model_done',
  'run_start',
  'run_end',
  'tool_start',
  'tool_end',
])

export function buildTranscriptItems(events: StreamEvent[]): TranscriptItem[] {
  const items: TranscriptItem[] = []
  let proseBuf = ''
  let proseKey = 0
  const openTools = new Map<string, { index: number }>()
  const deniedTools = new Set<string>()

  const flushProse = () => {
    const text = proseBuf.trim()
    if (text) {
      items.push({ kind: 'prose', key: `p-${proseKey++}`, markdown: proseBuf })
    }
    proseBuf = ''
  }

  for (const ev of events) {
    if (ev.type === 'approval_resolved' && ev.payload?.decision === 'deny') {
      const tool = String(ev.payload.tool ?? '')
      if (tool) deniedTools.add(tool)
    }

    if (ev.type === 'model_delta' || ev.type === 'text_delta' || ev.type === 'reasoning_delta') {
      proseBuf += textFromPayload(ev.payload)
      continue
    }

    if (PROSE_BREAK_TYPES.has(ev.type) && ev.type !== 'tool_start' && ev.type !== 'tool_end') {
      // model_done often repeats the full message after streaming model_delta —
      // only append when we have no streamed prose yet.
      if (ev.type === 'model_done') {
        const full = textFromPayload(ev.payload)
        if (full && proseBuf.trim() === '') {
          proseBuf += full
        }
      }
      flushProse()
    }

    if (ev.type === 'tool_start') {
      flushProse()
      const name = toolName(ev.payload)
      const id = String(ev.payload?.id ?? `${ev.ts}-${name}-${items.length}`)
      const idx = items.length
      items.push({
        kind: 'tool',
        key: `t-${ev.run_id ?? 'run'}-${ev.seq ?? items.length}-${id}`,
        name,
        args: toolArgs(ev.payload),
        status: deniedTools.has(name) ? 'denied' : 'running',
      })
      openTools.set(id, { index: idx })
    }

    if (ev.type === 'tool_end') {
      const id = String(ev.payload?.id ?? '')
      const name = toolName(ev.payload)
      let idx = openTools.get(id)?.index
      if (idx == null) {
        for (let i = items.length - 1; i >= 0; i--) {
          const it = items[i]
          if (it.kind === 'tool' && it.name === name && it.status === 'running') {
            idx = i
            break
          }
        }
      }
      if (idx != null) {
        const it = items[idx]
        if (it.kind === 'tool') {
          const err = ev.payload?.error
          let status: ToolStatus = 'done'
          if (deniedTools.has(name)) status = 'denied'
          else if (err != null && String(err).length > 0) status = 'error'
          items[idx] = {
            ...it,
            output: toolOutput(ev.payload),
            status,
          }
        }
      } else {
        items.push({
          kind: 'tool',
          key: `t-end-${ev.ts}-${items.length}`,
          name,
          args: toolArgs(ev.payload),
          output: toolOutput(ev.payload),
          status: deniedTools.has(name) ? 'denied' : 'done',
        })
      }
      if (id) openTools.delete(id)
    }
  }

  flushProse()
  return items
}
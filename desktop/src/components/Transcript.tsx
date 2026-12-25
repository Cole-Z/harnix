import ReactMarkdown from 'react-markdown'
import type { StreamEvent } from '../lib/api'
import { ToolCard } from './ToolCard'

interface TranscriptProps {
  events: StreamEvent[]
}

function textFromPayload(payload?: Record<string, unknown>): string {
  if (!payload) return ''
  if (typeof payload.text === 'string') return payload.text
  if (typeof payload.delta === 'string') return payload.delta
  if (typeof payload.content === 'string') return payload.content
  return ''
}

export function Transcript({ events }: TranscriptProps) {
  const textParts: string[] = []
  const toolBlocks: { key: string; name: string; args?: Record<string, unknown>; result?: string; status?: 'running' | 'done' | 'error' }[] = []

  for (const ev of events) {
    if (ev.type === 'model_delta' || ev.type === 'text_delta') {
      textParts.push(textFromPayload(ev.payload))
    }
    if (ev.type === 'tool_start') {
      toolBlocks.push({
        key: `${ev.ts}-${toolBlocks.length}`,
        name: String(ev.payload?.tool ?? ev.payload?.name ?? 'tool'),
        args: ev.payload?.args as Record<string, unknown> | undefined,
        status: 'running',
      })
    }
    if (ev.type === 'tool_end') {
      const last = toolBlocks[toolBlocks.length - 1]
      if (last) {
        last.status = 'done'
        last.result = String(ev.payload?.result ?? ev.payload?.output ?? '')
      }
    }
  }

  const markdown = textParts.join('')

  return (
    <div className="flex flex-col gap-3 p-4">
      {markdown ? (
        <article className="prose prose-sm max-w-none dark:prose-invert prose-p:my-2 prose-pre:font-mono prose-pre:text-xs">
          <ReactMarkdown>{markdown}</ReactMarkdown>
        </article>
      ) : (
        <p className="text-sm text-fg-faint">Transcript will appear as the run streams events.</p>
      )}
      {toolBlocks.map((t) => (
        <ToolCard key={t.key} name={t.name} args={t.args} result={t.result} status={t.status} />
      ))}
    </div>
  )
}
import ReactMarkdown from 'react-markdown'
import type { StreamEvent } from '../lib/api'
import { buildTranscriptItems } from '../lib/transcript'
import { ToolCard } from './ToolCard'

interface TranscriptProps {
  events: StreamEvent[]
}

export function Transcript({ events }: TranscriptProps) {
  const items = buildTranscriptItems(events)

  if (!items.length) {
    return (
      <p className="p-4 text-sm text-fg-faint">Transcript will appear as the run streams events.</p>
    )
  }

  return (
    <div className="flex flex-col gap-3 p-4">
      {items.map((item) => {
        if (item.kind === 'prose') {
          const text = item.markdown.trim()
          if (!text) return null
          return (
            <article
              key={item.key}
              className="transcript-prose text-sm leading-relaxed text-fg"
            >
              <ReactMarkdown>{text}</ReactMarkdown>
            </article>
          )
        }
        return (
          <ToolCard
            key={item.key}
            name={item.name}
            args={item.args}
            output={item.output}
            status={item.status}
          />
        )
      })}
    </div>
  )
}
import { useState } from 'react'

interface ToolCardProps {
  name: string
  args?: Record<string, unknown>
  result?: string
  status?: 'running' | 'done' | 'error'
}

export function ToolCard({ name, args, result, status = 'done' }: ToolCardProps) {
  const [open, setOpen] = useState(status === 'running')

  return (
    <div className="panel overflow-hidden text-sm">
      <button
        type="button"
        className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left hover:bg-surface-overlay"
        onClick={() => setOpen((o) => !o)}
      >
        <span className="font-mono text-xs text-fg-muted">{name}</span>
        <span className="text-xs text-fg-faint">
          {status === 'running' ? 'running' : open ? '−' : '+'}
        </span>
      </button>
      {open && (
        <div className="space-y-2 border-t border-border px-3 py-2 font-mono text-xs text-fg-muted">
          {args && (
            <pre className="max-h-32 overflow-auto whitespace-pre-wrap break-all">
              {JSON.stringify(args, null, 2)}
            </pre>
          )}
          {result && (
            <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all text-fg">{result}</pre>
          )}
        </div>
      )}
    </div>
  )
}
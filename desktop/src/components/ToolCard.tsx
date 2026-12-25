import { useState } from 'react'
import type { ToolStatus } from '../lib/transcript'

interface ToolCardProps {
  name: string
  args?: Record<string, unknown>
  output?: string
  result?: string
  status?: ToolStatus
}

const BADGE: Record<ToolStatus, string> = {
  running: 'bg-amber-500/15 text-amber-700 dark:text-amber-300',
  done: 'bg-accent-muted text-accent',
  denied: 'bg-red-500/15 text-red-700 dark:text-red-300',
  error: 'bg-red-500/15 text-red-700 dark:text-red-300',
}

const BADGE_LABEL: Record<ToolStatus, string> = {
  running: 'Running',
  done: 'Done',
  denied: 'Denied',
  error: 'Error',
}

export function ToolCard({ name, args, output, result, status = 'done' }: ToolCardProps) {
  const [open, setOpen] = useState(status === 'running')
  const preview = output ?? result

  return (
    <div className="panel overflow-hidden text-sm">
      <button
        type="button"
        className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left hover:bg-surface-overlay"
        onClick={() => setOpen((o) => !o)}
      >
        <span className="font-mono text-xs text-fg-muted">{name}</span>
        <span className="flex items-center gap-2">
          <span className={`rounded px-1.5 py-0.5 text-[10px] font-medium uppercase ${BADGE[status]}`}>
            {BADGE_LABEL[status]}
          </span>
          <span className="text-xs text-fg-faint">{open ? '−' : '+'}</span>
        </span>
      </button>
      {open && (
        <div className="space-y-2 border-t border-border px-3 py-2 font-mono text-xs text-fg-muted">
          {args && Object.keys(args).length > 0 && (
            <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all">
              {JSON.stringify(args, null, 2)}
            </pre>
          )}
          {preview != null && preview !== '' && (
            <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all text-fg">{preview}</pre>
          )}
        </div>
      )}
    </div>
  )
}
import { useState } from 'react'
import type { Approval } from '../lib/api'

interface ApprovalBarProps {
  approval: Approval
  onDecision: (decision: 'allow' | 'allow_session' | 'deny') => void
  busy?: boolean
}

export function ApprovalBar({ approval, onDecision, busy }: ApprovalBarProps) {
  const [expanded, setExpanded] = useState(true)
  const argsJson = JSON.stringify(approval.args ?? {}, null, 2)
  const long = argsJson.length > 200

  return (
    <div className="flex flex-col gap-2 border-t border-border bg-surface-overlay px-4 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <p className="text-sm font-medium text-fg">Approval required</p>
          <p className="font-mono text-xs text-fg-muted">{approval.tool}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <button type="button" className="btn-primary" disabled={busy} onClick={() => onDecision('allow')}>
            Approve
          </button>
          <button
            type="button"
            className="btn-ghost"
            disabled={busy}
            onClick={() => onDecision('allow_session')}
          >
            Allow session
          </button>
          <button
            type="button"
            className="btn-ghost text-red-600 dark:text-red-400"
            disabled={busy}
            onClick={() => onDecision('deny')}
          >
            Deny
          </button>
        </div>
      </div>
      {Object.keys(approval.args ?? {}).length > 0 && (
        <div>
          {long && (
            <button
              type="button"
              className="mb-1 text-xs text-accent hover:underline"
              onClick={() => setExpanded((e) => !e)}
            >
              {expanded ? 'Collapse arguments' : 'Show full arguments'}
            </button>
          )}
          <pre
            className={`max-h-48 overflow-auto rounded-md border border-border bg-surface p-2 font-mono text-[11px] text-fg-muted whitespace-pre-wrap break-all ${
              !expanded && long ? 'max-h-20' : ''
            }`}
          >
            {argsJson}
          </pre>
        </div>
      )}
    </div>
  )
}
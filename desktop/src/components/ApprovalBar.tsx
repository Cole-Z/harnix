import type { Approval } from '../lib/api'

interface ApprovalBarProps {
  approval: Approval
  onDecision: (decision: 'allow' | 'allow_session' | 'deny') => void
  busy?: boolean
}

export function ApprovalBar({ approval, onDecision, busy }: ApprovalBarProps) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border bg-surface-overlay px-4 py-3">
      <div className="min-w-0">
        <p className="text-sm font-medium text-fg">Approval required</p>
        <p className="font-mono text-xs text-fg-muted">
          {approval.tool}
          {approval.args && Object.keys(approval.args).length > 0
            ? ` — ${JSON.stringify(approval.args).slice(0, 120)}`
            : ''}
        </p>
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
  )
}
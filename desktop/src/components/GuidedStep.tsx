import type { ReactNode } from 'react'

interface GuidedStepProps {
  step: number
  title: string
  body: string
  actionLabel: string
  onAction: () => void
  secondary?: ReactNode
}

export function GuidedStep({ step, title, body, actionLabel, onAction, secondary }: GuidedStepProps) {
  return (
    <div className="guided-card" role="status">
      <div className="guided-index" aria-hidden>
        {step}
      </div>
      <div className="min-w-0 flex-1">
        <p className="text-sm font-semibold text-fg">{title}</p>
        <p className="mt-1 text-sm text-fg-muted">{body}</p>
        {secondary}
      </div>
      <button type="button" className="btn-primary shrink-0 text-xs" onClick={onAction}>
        {actionLabel}
      </button>
    </div>
  )
}

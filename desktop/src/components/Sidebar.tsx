import type { RunSummary, Space } from '../lib/api'
import { sortAgentsByStatus } from '../lib/sortAgents'
import type { ThemeMode } from '../lib/theme'
import { StatusDot } from './StatusDot'

export type NavView = 'studio' | 'connections' | 'observability' | 'guardrails'

const NAV: { id: NavView; label: string }[] = [
  { id: 'studio', label: 'Studio' },
  { id: 'connections', label: 'Connections' },
  { id: 'observability', label: 'Observability' },
  { id: 'guardrails', label: 'Guardrails' },
]

const STATUS_LABEL: Record<string, string> = {
  blocked: 'Blocked',
  working: 'Working',
  done: 'Done',
  idle: 'Idle',
  error: 'Error',
  canceled: 'Canceled',
}

interface SidebarProps {
  runs: RunSummary[]
  spaces: Space[]
  activeSpaceId: string | null
  selectedRunId: string | null
  view: NavView
  theme: ThemeMode
  onThemeCycle: () => void
  onViewChange: (v: NavView) => void
  onSelectRun: (id: string) => void
  onSelectSpace: (id: string) => void
  onNewSpace: () => void
  onOpenSetupGuide?: () => void
}

function trustLabel(trust?: string): string {
  const t = (trust || 'untrusted').toLowerCase()
  if (t === 'trusted') return 'Trusted'
  if (t === 'read_only' || t === 'readonly' || t === 'read-only') return 'Read-Only'
  return 'Untrusted'
}

export function Sidebar({
  runs,
  spaces,
  activeSpaceId,
  selectedRunId,
  view,
  theme,
  onThemeCycle,
  onViewChange,
  onSelectRun,
  onSelectSpace,
  onNewSpace,
  onOpenSetupGuide,
}: SidebarProps) {
  const ordered = sortAgentsByStatus(runs)

  return (
    <aside className="flex w-60 shrink-0 flex-col border-r border-border bg-surface-raised">
      <div className="border-b border-border px-3 py-3">
        <div className="flex items-start justify-between gap-2">
          <div>
            <h1 className="text-sm font-semibold tracking-tight text-fg">Harnix</h1>
            <p className="text-xs text-fg-faint">Mission Control</p>
          </div>
          <button
            type="button"
            className="btn-ghost px-2 py-1 text-[10px] uppercase tracking-wider"
            onClick={onThemeCycle}
            title="Cycle theme"
          >
            {theme}
          </button>
        </div>
      </div>

      <section className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto px-2 py-2">
        <h2 className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-fg-faint">
          Agents queue
        </h2>
        <ul className="space-y-0.5">
          {ordered.length === 0 && (
            <li className="px-2 py-2 text-xs text-fg-faint">No active runs</li>
          )}
          {ordered.map((run) => {
            const active = run.id === selectedRunId
            return (
              <li key={run.id}>
                <button
                  type="button"
                  className={`flex w-full flex-col gap-0.5 rounded-md px-2 py-1.5 text-left text-xs transition-colors ${
                    active
                      ? 'bg-accent-muted ring-1 ring-accent/30'
                      : 'hover:bg-surface-overlay'
                  }`}
                  onClick={() => onSelectRun(run.id)}
                >
                  <span className="flex w-full items-center gap-2">
                    <StatusDot status={run.status} />
                    <span className="min-w-0 flex-1 truncate font-medium text-fg">{run.model}</span>
                    <span className="shrink-0 font-mono text-[10px] text-accent">
                      ${run.cost_usd.toFixed(3)}
                    </span>
                  </span>
                  <span className="truncate pl-4 text-[10px] text-fg-faint" title={run.prompt}>
                    {run.prompt || '(no prompt)'}
                  </span>
                  <span className="pl-4 font-mono text-[10px] text-fg-faint">
                    {STATUS_LABEL[run.status] ?? run.status} · {run.provider}
                  </span>
                </button>
              </li>
            )
          })}
        </ul>

        <h2 className="mt-3 px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-fg-faint">
          Spaces
        </h2>
        <ul className="space-y-0.5">
          {spaces.map((s) => (
            <li key={s.id}>
              <button
                type="button"
                className={`flex w-full flex-col gap-0.5 rounded-md px-2 py-1.5 text-left text-xs ${
                  activeSpaceId === s.id ? 'bg-surface-overlay text-fg' : 'text-fg-muted hover:bg-surface-overlay'
                }`}
                onClick={() => onSelectSpace(s.id)}
              >
                <span className="truncate">{s.name}</span>
                <span className="truncate text-[10px] text-fg-faint">{trustLabel(s.trust)}</span>
              </button>
            </li>
          ))}
        </ul>
        <button type="button" className="btn-ghost mx-1 mt-1 w-[calc(100%-0.5rem)] text-xs" onClick={onNewSpace}>
          + New Space
        </button>
      </section>

      <nav className="border-t border-border p-2">
        {onOpenSetupGuide && (
          <button type="button" className="nav-link" onClick={onOpenSetupGuide}>
            Setup Guide
          </button>
        )}
        {NAV.map((item) => (
          <button
            key={item.id}
            type="button"
            className={`nav-link ${view === item.id ? 'nav-link-active' : ''}`}
            onClick={() => onViewChange(item.id)}
          >
            {item.label}
          </button>
        ))}
      </nav>
    </aside>
  )
}
import type { RunSummary, Space } from '../lib/api'
import { sortAgentsByStatus } from '../lib/sortAgents'
import type { ThemeMode } from '../lib/theme'
import {
  IconActivity,
  IconAgents,
  IconChat,
  IconFolder,
  IconMoon,
  IconPlus,
  IconShield,
  IconSun,
} from './icons'
import { StatusDot } from './StatusDot'

export type NavView = 'studio' | 'agents' | 'observability' | 'guardrails'

const NAV: { id: NavView; label: string; icon: typeof IconChat }[] = [
  { id: 'studio', label: 'Chat', icon: IconChat },
  { id: 'agents', label: 'Agents', icon: IconAgents },
  { id: 'observability', label: 'Activity', icon: IconActivity },
  { id: 'guardrails', label: 'Guardrails', icon: IconShield },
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
  hasConnection?: boolean
  hasTrustedSpace?: boolean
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
  if (t === 'read_only' || t === 'readonly' || t === 'read-only') return 'Read-only'
  return 'Untrusted'
}

export function Sidebar({
  runs,
  spaces,
  activeSpaceId,
  selectedRunId,
  view,
  theme,
  hasConnection,
  hasTrustedSpace,
  onThemeCycle,
  onViewChange,
  onSelectRun,
  onSelectSpace,
  onNewSpace,
  onOpenSetupGuide,
}: SidebarProps) {
  const ordered = sortAgentsByStatus(runs)
  const chatDone = runs.length > 0

  return (
    <aside className="flex w-64 shrink-0 flex-col border-r border-border bg-surface-raised">
      <div className="border-b border-border px-4 py-4">
        <div className="flex items-start justify-between gap-2">
          <div>
            <h1 className="text-base font-semibold tracking-tight text-fg">Harnix</h1>
            <p className="text-xs text-fg-muted">Desktop Mission Control</p>
          </div>
          <button
            type="button"
            className="btn-ghost px-2 py-1.5"
            onClick={onThemeCycle}
            title="Cycle theme"
            aria-label={`Theme: ${theme}`}
          >
            {theme === 'light' ? <IconSun /> : <IconMoon />}
          </button>
        </div>
        <ol className="mt-4 space-y-1" aria-label="Getting started">
          <li className={`workflow-step ${hasConnection ? 'workflow-step-done' : 'workflow-step-active'}`}>
            <span className="font-mono">1</span> Connect an agent
          </li>
          <li
            className={`workflow-step ${
              hasTrustedSpace ? 'workflow-step-done' : hasConnection ? 'workflow-step-active' : ''
            }`}
          >
            <span className="font-mono">2</span> Choose & trust a Space
          </li>
          <li
            className={`workflow-step ${
              chatDone ? 'workflow-step-done' : hasTrustedSpace ? 'workflow-step-active' : ''
            }`}
          >
            <span className="font-mono">3</span> Chat & run
          </li>
        </ol>
      </div>

      <nav className="border-b border-border p-2">
        {NAV.map((item) => {
          const Icon = item.icon
          return (
            <button
              key={item.id}
              type="button"
              className={`nav-link ${view === item.id ? 'nav-link-active' : ''}`}
              onClick={() => onViewChange(item.id)}
            >
              <Icon />
              {item.label}
            </button>
          )
        })}
        {onOpenSetupGuide && (
          <button type="button" className="nav-link" onClick={onOpenSetupGuide}>
            Setup guide
          </button>
        )}
      </nav>

      <section className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto px-2 py-3">
        <h2 className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-fg-muted">
          Spaces
        </h2>
        <ul className="space-y-0.5">
          {spaces.map((s) => (
            <li key={s.id}>
              <button
                type="button"
                className={`flex w-full items-start gap-2 rounded-lg px-2 py-2 text-left text-xs transition-colors duration-200 ${
                  activeSpaceId === s.id ? 'bg-surface-overlay text-fg' : 'text-fg-muted hover:bg-surface-overlay'
                }`}
                onClick={() => onSelectSpace(s.id)}
              >
                <IconFolder className="mt-0.5 shrink-0" />
                <span className="min-w-0">
                  <span className="block truncate font-medium text-fg">{s.name}</span>
                  <span className="block truncate text-[10px] text-fg-muted">{trustLabel(s.trust)}</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
        <button type="button" className="btn-ghost mx-1 mt-1 text-xs" onClick={onNewSpace}>
          <IconPlus width={14} height={14} />
          New Space
        </button>

        <h2 className="mt-4 px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-fg-muted">
          Recent runs
        </h2>
        <ul className="space-y-0.5">
          {ordered.length === 0 && (
            <li className="px-2 py-2 text-xs text-fg-muted">No runs yet</li>
          )}
          {ordered.map((run) => {
            const active = run.id === selectedRunId
            return (
              <li key={run.id}>
                <button
                  type="button"
                  className={`flex w-full flex-col gap-0.5 rounded-lg px-2 py-1.5 text-left text-xs transition-colors duration-200 ${
                    active ? 'bg-accent-muted ring-1 ring-accent/30' : 'hover:bg-surface-overlay'
                  }`}
                  onClick={() => onSelectRun(run.id)}
                >
                  <span className="flex w-full items-center gap-2">
                    <StatusDot status={run.status} />
                    <span className="min-w-0 flex-1 truncate font-medium text-fg">{run.model}</span>
                  </span>
                  <span className="truncate pl-4 text-[10px] text-fg-muted" title={run.prompt}>
                    {run.prompt || '(no prompt)'}
                  </span>
                  <span className="pl-4 font-mono text-[10px] text-fg-muted">
                    {STATUS_LABEL[run.status] ?? run.status} · {run.provider}
                  </span>
                </button>
              </li>
            )
          })}
        </ul>
      </section>
    </aside>
  )
}

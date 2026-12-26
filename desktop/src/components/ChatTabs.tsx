import type { RunSummary } from '../lib/api'
import { StatusDot } from './StatusDot'

export interface ChatSessionTab {
  id: string
  title: string
  status: string
  runIds: string[]
}

interface ChatTabsProps {
  tabs: ChatSessionTab[]
  activeId: string | null
  onSelect: (id: string) => void
  onClose: (id: string) => void
  onNew: () => void
}

export function deriveSessionTabs(runs: RunSummary[], spaceId: string | null): ChatSessionTab[] {
  if (!spaceId) return []
  const bySession = new Map<string, RunSummary[]>()
  for (const r of runs) {
    if (r.space_id !== spaceId || r.compare_of) continue
    const sid = r.session_id || r.id
    const list = bySession.get(sid) ?? []
    list.push(r)
    bySession.set(sid, list)
  }
  const tabs: ChatSessionTab[] = []
  for (const [id, list] of bySession) {
    list.sort((a, b) => a.created_at.localeCompare(b.created_at))
    const latest = list[list.length - 1]
    const title = (list[0]?.prompt || 'Chat').trim().slice(0, 36) || 'Chat'
    let status = latest?.status ?? 'idle'
    if (list.some((r) => r.status === 'working' || r.status === 'blocked')) {
      status = list.find((r) => r.status === 'blocked')?.status ?? 'working'
    } else if (list.some((r) => r.status === 'error')) {
      status = 'error'
    }
    tabs.push({
      id,
      title,
      status,
      runIds: list.map((r) => r.id),
    })
  }
  tabs.sort((a, b) => {
    const aLatest = bySession.get(a.id)?.at(-1)?.updated_at ?? ''
    const bLatest = bySession.get(b.id)?.at(-1)?.updated_at ?? ''
    return bLatest.localeCompare(aLatest)
  })
  return tabs
}

export function ChatTabs({ tabs, activeId, onSelect, onClose, onNew }: ChatTabsProps) {
  return (
    <div className="flex items-center gap-1 overflow-x-auto border-b border-border bg-surface-raised px-2 py-1.5">
      {tabs.map((tab) => {
        const active = tab.id === activeId
        return (
          <div
            key={tab.id}
            className={`group flex max-w-[200px] shrink-0 items-center gap-1.5 rounded-md px-2 py-1 text-xs ${
              active ? 'bg-accent-muted ring-1 ring-accent/30' : 'hover:bg-surface-overlay'
            }`}
          >
            <button
              type="button"
              className="flex min-w-0 flex-1 items-center gap-1.5 text-left"
              onClick={() => onSelect(tab.id)}
            >
              <StatusDot status={tab.status === 'done' ? 'idle' : tab.status} />
              <span className="truncate font-medium text-fg">{tab.title}</span>
            </button>
            <button
              type="button"
              className="rounded px-1 text-fg-faint opacity-0 hover:bg-surface-overlay hover:text-fg group-hover:opacity-100"
              aria-label="Close chat"
              onClick={(e) => {
                e.stopPropagation()
                onClose(tab.id)
              }}
            >
              ×
            </button>
          </div>
        )
      })}
      <button type="button" className="btn-ghost shrink-0 text-xs" onClick={onNew}>
        + New Chat
      </button>
    </div>
  )
}

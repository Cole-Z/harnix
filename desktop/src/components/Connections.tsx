import { useEffect, useState, type ReactNode } from 'react'
import { api, type ConnectionsResponse, type ProviderConnection } from '../lib/api'

export function Connections() {
  const [data, setData] = useState<ConnectionsResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    api
      .getConnections()
      .then(setData)
      .catch((e: Error) => setError(e.message))
      .finally(() => setLoading(false))
  }, [])

  if (loading) return <PageShell title="Connections">Loading…</PageShell>
  if (error) return <PageShell title="Connections">Could not reach daemon: {error}</PageShell>

  return (
    <PageShell title="Connections">
      <section className="space-y-3">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-fg-faint">Providers</h3>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {data?.providers.map((p) => (
            <ProviderCard key={p.id} item={p} />
          ))}
        </div>
      </section>

      <section className="mt-8 space-y-3">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-fg-faint">MCP servers</h3>
        <div className="panel divide-y divide-border">
          {data?.mcp.length ? (
            data.mcp.map((m) => (
              <div key={m.name} className="flex items-center justify-between px-4 py-3 text-sm">
                <div>
                  <p className="font-medium">{m.name}</p>
                  <p className="font-mono text-xs text-fg-faint">{m.transport}</p>
                </div>
                <span
                  className={`text-xs ${m.enabled ? 'text-accent' : 'text-fg-faint'}`}
                >
                  {m.enabled ? 'enabled' : 'disabled'}
                </span>
              </div>
            ))
          ) : (
            <p className="px-4 py-6 text-sm text-fg-faint">No MCP connections configured.</p>
          )}
        </div>
      </section>

      <section className="mt-8 space-y-3">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-fg-faint">CLI agents</h3>
        <div className="grid gap-3 sm:grid-cols-2">
          {data?.agents.map((a) => (
            <ProviderCard key={a.id} item={a} />
          ))}
        </div>
      </section>
    </PageShell>
  )
}

function ProviderCard({ item }: { item: ProviderConnection }) {
  return (
    <div className="panel p-4">
      <div className="flex items-start justify-between gap-2">
        <p className="font-medium text-fg">{item.name}</p>
        <span
          className={`rounded-md px-1.5 py-0.5 text-[10px] uppercase tracking-wide ${
            item.connected
              ? 'bg-accent-muted text-accent'
              : 'bg-surface-overlay text-fg-faint'
          }`}
        >
          {item.connected ? 'connected' : 'offline'}
        </span>
      </div>
      <p className="mt-1 font-mono text-xs text-fg-muted">{item.kind} · {item.auth}</p>
      {item.detail && <p className="mt-2 text-xs text-fg-faint">{item.detail}</p>}
    </div>
  )
}

function PageShell({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="h-full overflow-y-auto p-6">
      <h2 className="mb-6 text-lg font-semibold tracking-tight">{title}</h2>
      {children}
    </div>
  )
}
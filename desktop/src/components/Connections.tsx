import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { api, formatApiError, type ConnectionsResponse, type MCPConnection, type ProviderConnection } from '../lib/api'

function errMessage(e: unknown): string {
  if (e instanceof Error) return formatApiError(e.message, 0, '')
  return String(e)
}

export function Connections() {
  const [data, setData] = useState<ConnectionsResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const reload = useCallback(() => {
    setLoading(true)
    api
      .getConnections()
      .then(setData)
      .catch((e: unknown) => setError(errMessage(e)))
      .finally(() => setLoading(false))
  }, [])

  useEffect(() => {
    reload()
  }, [reload])

  if (loading && !data) return <PageShell title="Connections">Loading…</PageShell>
  if (error && !data) return <PageShell title="Connections">Could not reach daemon: {error}</PageShell>

  return (
    <PageShell title="Connections">
      {error && <p className="mb-4 text-sm text-red-600 dark:text-red-400">{error}</p>}
      <section className="space-y-3">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-fg-faint">Providers</h3>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {data?.providers.map((p) => (
            <ProviderCard key={p.id} item={p} onUpdated={reload} />
          ))}
        </div>
      </section>

      <section className="mt-8 space-y-3">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-fg-faint">MCP servers</h3>
        <McpSection mcp={data?.mcp ?? []} onUpdated={reload} />
      </section>

      <section className="mt-8 space-y-3">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-fg-faint">CLI agents</h3>
        <div className="grid gap-3 sm:grid-cols-2">
          {data?.agents.map((a) => (
            <ProviderCard key={a.id} item={a} onUpdated={reload} readOnly />
          ))}
        </div>
      </section>
    </PageShell>
  )
}

function ProviderCard({
  item,
  onUpdated,
  readOnly,
}: {
  item: ProviderConnection
  onUpdated: () => void
  readOnly?: boolean
}) {
  const [open, setOpen] = useState(false)
  const [apiKey, setApiKey] = useState('')
  const [baseUrl, setBaseUrl] = useState(item.base_url ?? '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [confirmDisconnect, setConfirmDisconnect] = useState(false)

  const save = async () => {
    setBusy(true)
    setErr(null)
    try {
      await api.connectProvider({
        provider: item.id,
        action: 'connect',
        api_key: apiKey.trim(),
        base_url: baseUrl.trim() || undefined,
      })
      setApiKey('')
      setOpen(false)
      onUpdated()
    } catch (e) {
      setErr(errMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const disconnect = async () => {
    setBusy(true)
    setErr(null)
    try {
      await api.connectProvider({ provider: item.id, action: 'disconnect' })
      setConfirmDisconnect(false)
      setOpen(false)
      onUpdated()
    } catch (e) {
      setErr(errMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const canEditKey = item.auth === 'api_key' || item.auth === 'oauth' || item.auth === 'env'

  return (
    <div className="panel p-4">
      <div className="flex items-start justify-between gap-2">
        <p className="font-medium text-fg">{item.name}</p>
        <span
          className={`rounded-md px-1.5 py-0.5 text-[10px] uppercase tracking-wide ${
            item.connected ? 'bg-accent-muted text-accent' : 'bg-surface-overlay text-fg-faint'
          }`}
        >
          {item.connected ? 'connected' : 'offline'}
        </span>
      </div>
      <p className="mt-1 font-mono text-xs text-fg-muted">
        {item.kind} · {item.auth}
      </p>
      {item.detail && <p className="mt-2 text-xs text-fg-faint">{item.detail}</p>}
      {item.id === 'openrouter' && (
        <p className="mt-2 text-xs text-fg-faint">
          OAuth: run <span className="font-mono">harnix auth login openrouter</span> in a terminal.
        </p>
      )}
      {!readOnly && canEditKey && (
        <div className="mt-3 space-y-2">
          <button type="button" className="btn-ghost text-xs" onClick={() => setOpen((o) => !o)}>
            {open ? 'Close' : item.connected ? 'Update key' : 'Connect'}
          </button>
          {open && (
            <div className="space-y-2 border-t border-border pt-2">
              <input
                className="input-base font-mono text-xs"
                type="password"
                placeholder="API key"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                autoComplete="off"
              />
              <input
                className="input-base font-mono text-xs"
                placeholder="Base URL (optional)"
                value={baseUrl}
                onChange={(e) => setBaseUrl(e.target.value)}
              />
              {err && <p className="text-xs text-red-600 dark:text-red-400">{err}</p>}
              <div className="flex flex-wrap gap-2">
                <button type="button" className="btn-primary text-xs" disabled={busy || !apiKey.trim()} onClick={() => void save()}>
                  Save
                </button>
                {item.connected && !confirmDisconnect && (
                  <button
                    type="button"
                    className="btn-ghost text-xs"
                    disabled={busy}
                    onClick={() => setConfirmDisconnect(true)}
                  >
                    Disconnect
                  </button>
                )}
                {item.connected && confirmDisconnect && (
                  <>
                    <button
                      type="button"
                      className="btn-ghost text-xs text-red-600 dark:text-red-400"
                      disabled={busy}
                      onClick={() => void disconnect()}
                    >
                      Confirm disconnect
                    </button>
                    <button
                      type="button"
                      className="btn-ghost text-xs"
                      disabled={busy}
                      onClick={() => setConfirmDisconnect(false)}
                    >
                      Cancel
                    </button>
                  </>
                )}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

function McpSection({ mcp, onUpdated }: { mcp: MCPConnection[]; onUpdated: () => void }) {
  const [showAdd, setShowAdd] = useState(false)
  const [name, setName] = useState('')
  const [transport, setTransport] = useState('stdio')
  const [command, setCommand] = useState('')
  const [url, setUrl] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  const toggle = async (server: MCPConnection) => {
    setBusy(true)
    setErr(null)
    try {
      await api.connectMcp({
        action: 'toggle',
        name: server.name,
        enabled: !server.enabled,
      })
      onUpdated()
    } catch (e) {
      setErr(errMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const add = async () => {
    if (!name.trim()) return
    setBusy(true)
    setErr(null)
    try {
      const body: Parameters<typeof api.connectMcp>[0] = {
        action: 'add',
        name: name.trim(),
        transport,
        enabled: true,
      }
      if (transport === 'stdio') {
        body.command = command.split(/\s+/).filter(Boolean)
      } else {
        body.url = url.trim()
      }
      await api.connectMcp(body)
      setName('')
      setCommand('')
      setUrl('')
      setShowAdd(false)
      onUpdated()
    } catch (e) {
      setErr(errMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-2">
      <div className="panel divide-y divide-border">
        {mcp.length ? (
          mcp.map((m) => (
            <div key={m.name} className="flex items-center justify-between gap-3 px-4 py-3 text-sm">
              <div className="min-w-0">
                <p className="font-medium">{m.name}</p>
                <p className="font-mono text-xs text-fg-faint">{m.transport}</p>
              </div>
              <label className="flex shrink-0 items-center gap-2 text-xs text-fg-muted">
                <input
                  type="checkbox"
                  className="accent-accent"
                  checked={m.enabled}
                  disabled={busy}
                  onChange={() => void toggle(m)}
                />
                {m.enabled ? 'On' : 'Off'}
              </label>
            </div>
          ))
        ) : (
          <p className="px-4 py-6 text-sm text-fg-faint">No MCP connections configured.</p>
        )}
      </div>
      {err && <p className="text-sm text-red-600 dark:text-red-400">{err}</p>}
      <button type="button" className="btn-ghost text-xs" onClick={() => setShowAdd((s) => !s)}>
        + Add MCP server
      </button>
      {showAdd && (
        <div className="panel space-y-2 p-4">
          <input className="input-base text-sm" placeholder="Name" value={name} onChange={(e) => setName(e.target.value)} />
          <select className="input-base text-sm" value={transport} onChange={(e) => setTransport(e.target.value)}>
            <option value="stdio">stdio</option>
            <option value="sse">sse</option>
          </select>
          {transport === 'stdio' ? (
            <input
              className="input-base font-mono text-xs"
              placeholder="Command (space-separated)"
              value={command}
              onChange={(e) => setCommand(e.target.value)}
            />
          ) : (
            <input
              className="input-base font-mono text-xs"
              placeholder="URL"
              value={url}
              onChange={(e) => setUrl(e.target.value)}
            />
          )}
          <button type="button" className="btn-primary text-xs" disabled={busy || !name.trim()} onClick={() => void add()}>
            Add server
          </button>
        </div>
      )}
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

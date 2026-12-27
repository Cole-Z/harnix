import { useCallback, useEffect, useState, type ReactNode } from 'react'
import {
  api,
  formatApiError,
  type ConnectionsResponse,
  type MCPConnection,
  type ProviderConnection,
} from '../lib/api'
import { openLoginTerminal } from '../lib/native'

function errMessage(e: unknown): string {
  if (e instanceof Error) return formatApiError(e.message, 0, '')
  return String(e)
}

export function Agents({ highlightSubscription }: { highlightSubscription?: string | null } = {}) {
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

  if (loading && !data) return <PageShell title="Agents">Loading…</PageShell>
  if (error && !data) return <PageShell title="Agents">Could not reach daemon: {error}</PageShell>

  const subscriptions = data?.subscriptions ?? []
  const apiProviders = (data?.providers ?? []).filter((p) => p.id !== 'mock')

  return (
    <PageShell title="Agents">
      {error && <p className="mb-4 text-sm text-red-600 dark:text-red-400">{error}</p>}

      <section className="space-y-3">
        <div>
          <h3 className="text-sm font-semibold tracking-tight text-fg">
            Subscription agents
          </h3>
          <p className="mt-1 text-xs text-fg-muted">
            Sign in with the official CLI using your existing account. Harnix never reads OAuth
            tokens or credential files — it only launches the vendor login flow.
          </p>
        </div>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {subscriptions.map((a) => (
            <SubscriptionCard
              key={a.id}
              item={a}
              highlight={highlightSubscription === a.id}
              onUpdated={reload}
            />
          ))}
        </div>
      </section>

      <section className="mt-10 space-y-3">
        <div>
          <h3 className="text-sm font-semibold tracking-tight text-fg">API key providers</h3>
          <p className="mt-1 text-xs text-fg-muted">
            Paste an API key, or use OpenRouter / Google OAuth when available.
          </p>
        </div>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {apiProviders.map((p) => (
            <ProviderCard key={p.id} item={p} onUpdated={reload} />
          ))}
        </div>
      </section>

      <section className="mt-10 space-y-3">
        <h3 className="text-sm font-semibold tracking-tight text-fg">MCP servers</h3>
        <McpSection mcp={data?.mcp ?? []} onUpdated={reload} />
      </section>
    </PageShell>
  )
}

/** @deprecated Use Agents — kept for any older imports */
export const Connections = Agents

function SubscriptionCard({
  item,
  highlight,
  onUpdated,
}: {
  item: ProviderConnection
  highlight?: boolean
  onUpdated: () => void
}) {
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)
  const [loginHint, setLoginHint] = useState<string | null>(null)

  const installed = !!(item.binary_path || item.version)

  const recheck = async () => {
    setBusy(true)
    setErr(null)
    try {
      await api.subscriptionCli({ id: item.id, action: 'recheck' })
      onUpdated()
    } catch (e) {
      setErr(errMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const signIn = async () => {
    setBusy(true)
    setErr(null)
    setLoginHint(null)
    try {
      const resp = await api.subscriptionCli({ id: item.id, action: 'login_argv' })
      const argv = resp.login_argv ?? []
      if (argv.length) {
        const opened = await openLoginTerminal(argv)
        if (!opened) {
          setLoginHint(
            `Open a terminal and run: ${resp.status.login_cmd || argv.join(' ')} — then click Check again.`,
          )
        } else {
          setLoginHint('Terminal opened for vendor sign-in. When finished, click Check again.')
        }
      } else if (!installed && item.install_cmd) {
        setErr('CLI not installed yet — copy the install command, then Check again.')
      } else {
        setErr('Could not build a sign-in command for this CLI.')
      }
      onUpdated()
    } catch (e) {
      setErr(errMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const copyInstall = async () => {
    if (!item.install_cmd) return
    try {
      await navigator.clipboard.writeText(item.install_cmd)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      setErr('Could not copy install command')
    }
  }

  const statusLabel = item.connected
    ? 'Connected'
    : installed
      ? 'Installed'
      : 'Not installed'

  return (
    <div
      className={`panel p-4 ${highlight ? 'ring-2 ring-accent/50' : ''}`}
      id={`subcli-${item.id}`}
    >
      <div className="flex items-start justify-between gap-2">
        <div>
          <p className="font-medium text-fg">{item.name}</p>
          {item.recommended && (
            <p className="mt-0.5 text-[10px] font-semibold uppercase tracking-wide text-accent">
              Recommended · Subscription
            </p>
          )}
        </div>
        <span
          className={`rounded-md px-1.5 py-0.5 text-[10px] uppercase tracking-wide ${
            item.connected ? 'bg-accent-muted text-accent' : 'bg-surface-overlay text-fg-faint'
          }`}
        >
          {statusLabel}
        </span>
      </div>
      {item.detail && <p className="mt-2 text-xs text-fg-muted">{item.detail}</p>}
      {item.version && (
        <p className="mt-1 font-mono text-[10px] text-fg-faint">{item.version}</p>
      )}
      {err && (
        <p className="mt-2 text-xs text-red-600 dark:text-red-400" role="alert">
          {err}
        </p>
      )}
      {loginHint && <p className="mt-2 text-xs text-fg-muted">{loginHint}</p>}
      <div className="mt-3 flex flex-wrap gap-2">
        {installed && !item.connected && (
          <button type="button" className="btn-primary text-xs" disabled={busy} onClick={() => void signIn()}>
            Sign In
          </button>
        )}
        {installed && item.connected && (
          <button type="button" className="btn-primary text-xs" disabled={busy} onClick={() => void signIn()}>
            Re-sign in
          </button>
        )}
        <button type="button" className="btn-ghost text-xs" disabled={busy} onClick={() => void recheck()}>
          Check again
        </button>
        {!installed && item.install_cmd && (
          <button type="button" className="btn-ghost text-xs" onClick={() => void copyInstall()}>
            {copied ? 'Copied' : 'Copy install command'}
          </button>
        )}
      </div>
      {!installed && item.install_cmd && (
        <pre className="mt-2 overflow-x-auto rounded-md bg-surface-overlay px-2 py-1.5 font-mono text-[11px] text-fg-muted">
          {item.install_cmd}
        </pre>
      )}
      {item.connected && (
        <p className="mt-3 text-[11px] text-fg-muted">
          Ready — pick <span className="font-medium text-fg">{item.name}</span> in Studio to chat.
        </p>
      )}
    </div>
  )
}

function ProviderCard({
  item,
  onUpdated,
}: {
  item: ProviderConnection
  onUpdated: () => void
}) {
  const [open, setOpen] = useState(false)
  const [apiKey, setApiKey] = useState('')
  const [baseUrl, setBaseUrl] = useState(item.base_url ?? '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [confirmDisconnect, setConfirmDisconnect] = useState(false)
  const [oauthHint, setOauthHint] = useState<string | null>(null)

  const supportsOAuth = item.auth === 'oauth' || item.id === 'openrouter' || item.id === 'google'
  const canEditKey = item.auth === 'api_key' || item.auth === 'oauth' || item.auth === 'env'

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

  const startOAuth = async () => {
    setBusy(true)
    setErr(null)
    setOauthHint(null)
    try {
      const resp = await api.connectProvider({
        provider: item.id,
        action: 'oauth_login',
        oauth: true,
      })
      const argv = resp.login_argv ?? []
      if (argv.length) {
        const opened = await openLoginTerminal(argv)
        if (!opened) {
          setOauthHint(
            `Open a terminal and run: ${resp.login_cmd || argv.join(' ')} — then click Check status.`,
          )
        } else {
          setOauthHint('Terminal opened for OAuth. When the browser flow finishes, click Check status.')
        }
      } else {
        setErr(resp.login_cmd || 'OAuth login is not available for this provider')
      }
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

  return (
    <div className="panel p-4">
      <div className="flex items-start justify-between gap-2">
        <p className="font-medium text-fg">{item.name}</p>
        <span
          className={`rounded-md px-1.5 py-0.5 text-[10px] uppercase tracking-wide ${
            item.connected ? 'bg-accent-muted text-accent' : 'bg-surface-overlay text-fg-faint'
          }`}
        >
          {item.connected ? 'Connected' : 'Offline'}
        </span>
      </div>
      <p className="mt-1 font-mono text-xs text-fg-muted">
        {item.kind} · {item.auth}
      </p>
      {item.detail && <p className="mt-2 text-xs text-fg-faint">{item.detail}</p>}
      {err && (
        <p className="mt-2 text-xs text-red-600 dark:text-red-400" role="alert">
          {err}
        </p>
      )}
      {oauthHint && <p className="mt-2 text-xs text-fg-muted">{oauthHint}</p>}
      <div className="mt-3 flex flex-wrap gap-2">
        {supportsOAuth && (
          <button type="button" className="btn-primary text-xs" disabled={busy} onClick={() => void startOAuth()}>
            {item.connected ? 'Re-authorize' : 'Sign in with OAuth'}
          </button>
        )}
        {canEditKey && (
          <button type="button" className="btn-ghost text-xs" onClick={() => setOpen((o) => !o)}>
            {open ? 'Close' : item.connected ? 'Update key' : supportsOAuth ? 'Use API key' : 'Connect'}
          </button>
        )}
        {supportsOAuth && (
          <button type="button" className="btn-ghost text-xs" disabled={busy} onClick={() => onUpdated()}>
            Check status
          </button>
        )}
      </div>
      {open && canEditKey && (
        <div className="mt-3 space-y-2 border-t border-border pt-2">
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
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              className="btn-primary text-xs"
              disabled={busy || !apiKey.trim()}
              onClick={() => void save()}
            >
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
          <p className="px-4 py-6 text-sm text-fg-faint">No MCP servers configured.</p>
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
      <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
      <p className="mb-6 mt-1 text-sm text-fg-muted">
        Connect a subscription CLI or API key, then return to Chat.
      </p>
      {children}
    </div>
  )
}

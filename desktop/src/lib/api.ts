export const STORAGE_ADDR = 'harnix_daemon_addr'
export const STORAGE_TOKEN = 'harnix_daemon_token'

export type TrustLevel = 'untrusted' | 'read_only' | 'trusted'

export interface Space {
  id: string
  name: string
  path: string
  default_provider?: string
  default_model?: string
  trust?: TrustLevel | string
}

export interface RunSummary {
  id: string
  space_id: string
  session_id?: string
  status: string
  provider: string
  model: string
  prompt: string
  cost_usd: number
  tokens_in: number
  tokens_out: number
  latency_ms: number
  compare_of?: string
  compare_with?: string
  error?: string
  created_at: string
  updated_at: string
}

export interface Approval {
  id: string
  run_id: string
  tool: string
  args: Record<string, unknown>
  created_at: string
}

export interface StreamEvent {
  ts: string
  type: string
  run_id?: string
  seq?: number
  payload?: Record<string, unknown>
}

export interface ProviderConnection {
  id: string
  name: string
  kind: string
  auth: string
  connected: boolean
  base_url?: string
  detail?: string
  enabled: boolean
  install_cmd?: string
  login_cmd?: string
  binary_path?: string
  version?: string
  recommended?: boolean
}

export interface MCPConnection {
  name: string
  transport: string
  command?: string[]
  url?: string
  env?: Record<string, string>
  enabled: boolean
}

export interface ConnectionsResponse {
  providers: ProviderConnection[]
  subscriptions?: ProviderConnection[]
  mcp: MCPConnection[]
  agents: ProviderConnection[]
}

export interface SubscriptionCLIResponse {
  status: ProviderConnection
  login_argv?: string[]
}

export interface PolicyView {
  allow: string[]
  ask: string[]
  deny: string[]
}

export interface CreateRunRequest {
  space_id: string
  provider: string
  model: string
  prompt: string
  compare_with?: string
  session_id?: string
}

export interface CreateSpaceRequest {
  name: string
  path: string
  default_provider?: string
  default_model?: string
  trust?: TrustLevel | string
}

export interface ProviderConnectRequest {
  provider: string
  api_key?: string
  base_url?: string
  oauth?: boolean
  action?: 'connect' | 'disconnect' | 'update' | 'remove' | 'delete' | 'oauth_login'
}

export interface ProviderConnectResponse {
  ok?: boolean
  login_argv?: string[]
  login_cmd?: string
}

export interface MCPConnectRequest {
  action: 'add' | 'toggle' | 'remove'
  name: string
  transport?: string
  command?: string[]
  url?: string
  env?: Record<string, string>
  enabled?: boolean
}

export interface ApprovalRequest {
  decision: 'allow' | 'allow_session' | 'deny'
}

export interface HealthResponse {
  ok?: boolean
  version?: string
}

export interface StatsResponse {
  [key: string]: unknown
}

export interface TraceResponse {
  [key: string]: unknown
}

export interface DiffResponse {
  a?: RunSummary & { output_preview?: string }
  b?: RunSummary & { output_preview?: string }
  [key: string]: unknown
}

export interface ReplayResponse {
  events?: StreamEvent[]
  [key: string]: unknown
}

function isTauriRuntime(): boolean {
  if (typeof window === 'undefined') return false
  const w = window as Window & { __TAURI__?: unknown; __TAURI_INTERNALS__?: unknown }
  return w.__TAURI__ != null || w.__TAURI_INTERNALS__ != null
}

export function resolveApiBase(env: ImportMetaEnv = import.meta.env): string {
  const fromEnv = env.VITE_HARNIX_ADDR
  if (fromEnv && typeof fromEnv === 'string') {
    return fromEnv.replace(/\/$/, '')
  }
  if (typeof localStorage !== 'undefined') {
    const stored = localStorage.getItem(STORAGE_ADDR)
    if (stored) return stored.replace(/\/$/, '')
  }
  return 'http://127.0.0.1:17432'
}

export function resolveToken(env: ImportMetaEnv = import.meta.env): string | undefined {
  const fromEnv = env.VITE_HARNIX_TOKEN
  if (fromEnv && typeof fromEnv === 'string') return fromEnv
  if (typeof localStorage !== 'undefined') {
    return localStorage.getItem(STORAGE_TOKEN) ?? undefined
  }
  return undefined
}

export function buildApiUrl(path: string, base?: string): string {
  const root = (base ?? resolveApiBase()).replace(/\/$/, '')
  const p = path.startsWith('/') ? path : `/${path}`
  return `${root}${p}`
}

/** Parse `{"error":"..."}` bodies into human-readable messages (never raw JSON). */
export function formatApiError(text: string, status: number, path: string): string {
  const trimmed = text.trim()
  if (!trimmed) return `HTTP ${status} ${path}`
  try {
    const parsed = JSON.parse(trimmed) as { error?: unknown; message?: unknown }
    if (typeof parsed.error === 'string' && parsed.error.trim()) return parsed.error.trim()
    if (typeof parsed.message === 'string' && parsed.message.trim()) return parsed.message.trim()
  } catch {
    /* not JSON */
  }
  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    return `Request failed (${status})`
  }
  return trimmed
}

export function setDaemonDiscovery(addr: string, token?: string): void {
  let normalized = addr.trim().replace(/\/$/, '')
  if (normalized && !/^https?:\/\//i.test(normalized)) {
    normalized = `http://${normalized}`
  }
  localStorage.setItem(STORAGE_ADDR, normalized)
  if (token) localStorage.setItem(STORAGE_TOKEN, token)
}

export type RunEventsHandler = {
  onEvent: (event: StreamEvent) => void
  onError?: (err: Error) => void
  onClose?: () => void
  onReconnecting?: (attempt: number) => void
}

export class HarnixApi {
  private readonly baseUrl: string
  private readonly token?: string

  constructor(baseUrl: string = resolveApiBase(), token?: string) {
    this.baseUrl = baseUrl
    this.token = token
  }

  private headers(extra?: HeadersInit): Headers {
    const h = new Headers(extra)
    if (!h.has('Content-Type')) h.set('Content-Type', 'application/json')
    const tok = this.token ?? resolveToken()
    if (tok) h.set('Authorization', `Bearer ${tok}`)
    return h
  }

  private async request<T>(path: string, init?: RequestInit): Promise<T> {
    const res = await fetch(buildApiUrl(path, this.baseUrl), {
      ...init,
      headers: this.headers(init?.headers),
    })
    if (!res.ok) {
      const text = await res.text().catch(() => '')
      throw new Error(formatApiError(text, res.status, path))
    }
    if (res.status === 204) return undefined as T
    return (await res.json()) as T
  }

  health(): Promise<HealthResponse> {
    return this.request('/v1/health')
  }

  listSpaces(): Promise<Space[]> {
    return this.request('/v1/spaces')
  }

  createSpace(body: CreateSpaceRequest): Promise<Space> {
    return this.request('/v1/spaces', { method: 'POST', body: JSON.stringify(body) })
  }

  deleteSpace(id: string): Promise<void> {
    return this.request(`/v1/spaces/${encodeURIComponent(id)}`, { method: 'DELETE' })
  }

  setSpaceTrust(id: string, trust: TrustLevel | string): Promise<Space> {
    return this.request(`/v1/spaces/${encodeURIComponent(id)}/trust`, {
      method: 'POST',
      body: JSON.stringify({ trust }),
    })
  }

  listRuns(): Promise<RunSummary[]> {
    return this.request('/v1/runs')
  }

  createRun(body: CreateRunRequest): Promise<RunSummary> {
    return this.request('/v1/runs', { method: 'POST', body: JSON.stringify(body) })
  }

  cancelRun(id: string): Promise<void> {
    return this.request(`/v1/runs/${encodeURIComponent(id)}/cancel`, { method: 'POST' })
  }

  respondApproval(id: string, body: ApprovalRequest): Promise<void> {
    return this.request(`/v1/approvals/${encodeURIComponent(id)}`, {
      method: 'POST',
      body: JSON.stringify(body),
    })
  }

  getConnections(): Promise<ConnectionsResponse> {
    return this.request('/v1/connections')
  }

  connectProvider(body: ProviderConnectRequest): Promise<ProviderConnectResponse> {
    return this.request('/v1/connections/provider', {
      method: 'POST',
      body: JSON.stringify(body),
    })
  }

  connectMcp(body: MCPConnectRequest): Promise<void> {
    return this.request('/v1/connections/mcp', {
      method: 'POST',
      body: JSON.stringify(body),
    })
  }

  subscriptionCli(body: { id: string; action?: 'recheck' | 'login_argv' | 'status' | 'login' }): Promise<SubscriptionCLIResponse> {
    return this.request('/v1/connections/subscription', {
      method: 'POST',
      body: JSON.stringify(body),
    })
  }

  getPolicy(): Promise<PolicyView> {
    return this.request('/v1/policy')
  }

  putPolicy(body: PolicyView): Promise<PolicyView> {
    return this.request('/v1/policy', { method: 'PUT', body: JSON.stringify(body) })
  }

  getTrace(runId: string): Promise<TraceResponse> {
    return this.request(`/v1/runs/${encodeURIComponent(runId)}/trace`)
  }

  getDiff(a: string, b: string): Promise<DiffResponse> {
    const q = new URLSearchParams({ a, b })
    return this.request(`/v1/diff?${q}`)
  }

  getStats(): Promise<StatsResponse> {
    return this.request('/v1/stats')
  }

  getReplay(runId: string): Promise<ReplayResponse> {
    return this.request(`/v1/runs/${encodeURIComponent(runId)}/replay`)
  }

  async transcribeVoice(audio: Blob, filename = 'recording.webm'): Promise<{ text?: string }> {
    const form = new FormData()
    form.append('file', audio, filename)
    const headers = this.headers()
    headers.delete('Content-Type')
    const res = await fetch(buildApiUrl('/v1/voice/transcribe', this.baseUrl), {
      method: 'POST',
      headers,
      body: form,
    })
    if (!res.ok) throw new Error(`Transcribe failed: ${res.status}`)
    return (await res.json()) as { text?: string }
  }

  subscribeRunEvents(runId: string, handler: RunEventsHandler): () => void {
    const url = buildApiUrl(`/v1/runs/${encodeURIComponent(runId)}/events`, this.baseUrl)
    const headers: Record<string, string> = { Accept: 'text/event-stream' }
    const tok = this.token ?? resolveToken()
    if (tok) headers.Authorization = `Bearer ${tok}`

    let closed = false
    let attempt = 0
    let abort: AbortController | null = null
    let terminal = false
    const seenSeq = new Set<number>()

    const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms))

    const parseBlock = (block: string) => {
      const dataLine = block.split('\n').find((l) => l.startsWith('data:'))
      if (!dataLine) return
      const raw = dataLine.slice(5).trim()
      if (!raw || raw === '[DONE]') return
      try {
        const ev = JSON.parse(raw) as StreamEvent
        const seqRaw = ev.seq ?? ev.payload?.seq
        const seq =
          typeof seqRaw === 'number'
            ? seqRaw
            : typeof seqRaw === 'string' && seqRaw !== ''
              ? Number(seqRaw)
              : NaN
        if (Number.isFinite(seq)) {
          if (seenSeq.has(seq)) return
          seenSeq.add(seq)
        }
        handler.onEvent(ev)
        const status = ev.payload?.status
        if (
          ev.type === 'run_end' ||
          (ev.type === 'status' && (status === 'done' || status === 'canceled' || status === 'error'))
        ) {
          terminal = true
        }
      } catch {
        /* malformed chunk */
      }
    }

    const connect = async () => {
      while (!closed) {
        abort = new AbortController()
        try {
          const res = await fetch(url, { headers, signal: abort.signal })
          if (!res.ok || !res.body) {
            throw new Error(`SSE ${res.status}`)
          }
          attempt = 0
          const reader = res.body.getReader()
          const decoder = new TextDecoder()
          let buffer = ''
          while (!closed) {
            const { done, value } = await reader.read()
            if (done) break
            buffer += decoder.decode(value, { stream: true })
            const parts = buffer.split('\n\n')
            buffer = parts.pop() ?? ''
            for (const block of parts) parseBlock(block)
          }
          if (!closed && !terminal) {
            attempt += 1
            handler.onReconnecting?.(attempt)
            await sleep(Math.min(1000 * 2 ** (attempt - 1), 15000))
          } else if (terminal) {
            break
          }
        } catch (e) {
          if (closed) break
          if (terminal) break
          if (handler.onError) {
            handler.onError(e instanceof Error ? e : new Error(String(e)))
          }
          attempt += 1
          handler.onReconnecting?.(attempt)
          await sleep(Math.min(1000 * 2 ** (attempt - 1), 15000))
        }
      }
      if (!closed && handler.onClose) handler.onClose()
    }

    void connect()

    return () => {
      closed = true
      abort?.abort()
    }
  }
}

let apiInstance = new HarnixApi()

export function refreshApiClient(): HarnixApi {
  apiInstance = new HarnixApi(resolveApiBase(), resolveToken())
  return apiInstance
}

export function getApi(): HarnixApi {
  return apiInstance
}

/** @deprecated use getApi() — kept for existing imports */
export const api = new Proxy({} as HarnixApi, {
  get(_target, prop: keyof HarnixApi) {
    const value = apiInstance[prop]
    return typeof value === 'function' ? value.bind(apiInstance) : value
  },
})

export async function initApi(): Promise<void> {
  if (!isTauriRuntime()) return
  try {
    const { invoke } = await import('@tauri-apps/api/core')
    const discovery = await invoke<{ addr: string; token: string; version?: string }>(
      'ensure_daemon',
    )
    if (discovery?.addr) {
      setDaemonDiscovery(discovery.addr, discovery.token)
      refreshApiClient()
      // Fail fast if discovery still points at an incompatible daemon.
      const health = await apiInstance.health().catch(() => null)
      if (health?.version) {
        console.info(`harnix daemon ready version=${health.version}`)
      }
    }
  } catch (e) {
    console.error('ensure_daemon failed — Trust Folder and Agents will not work until the daemon starts', e)
  }
}

export const PROVIDERS = [
  'claude',
  'codex',
  'gemini',
  'opencode',
  'mock',
  'openai',
  'anthropic',
  'google',
  'xai',
  'openrouter',
  'ollama',
] as const

export type ProviderId = (typeof PROVIDERS)[number]

export const SUBSCRIPTION_PROVIDERS: ProviderId[] = ['claude', 'codex', 'gemini', 'opencode']

export const DEFAULT_MODELS: Record<ProviderId, string> = {
  claude: 'claude-subscription',
  codex: 'codex-subscription',
  gemini: 'gemini-subscription',
  opencode: 'opencode-subscription',
  mock: 'mock-demo',
  openai: 'gpt-4o-mini',
  anthropic: 'claude-sonnet-4-20250514',
  google: 'gemini-2.0-flash',
  xai: 'grok-2',
  openrouter: 'anthropic/claude-sonnet-4',
  ollama: 'llama3.2',
}

export const PROVIDER_LABELS: Record<ProviderId, string> = {
  claude: 'Claude Code',
  codex: 'Codex / ChatGPT',
  gemini: 'Gemini CLI',
  opencode: 'OpenCode',
  mock: 'mock',
  openai: 'openai',
  anthropic: 'anthropic',
  google: 'google',
  xai: 'xai',
  openrouter: 'openrouter',
  ollama: 'ollama',
}

/** Normalize folder paths for client-side Space dedupe (best-effort). */
export function normalizeFolderPath(path: string): string {
  let p = path.trim().replace(/\\/g, '/')
  if (/^[a-zA-Z]:$/.test(p)) p = `${p}/`
  // Strip trailing slashes except root.
  if (p.length > 1) p = p.replace(/\/+$/, '')
  return p
}

export function pathsLikelySame(a: string, b: string): boolean {
  const na = normalizeFolderPath(a).toLowerCase()
  const nb = normalizeFolderPath(b).toLowerCase()
  return na === nb
}
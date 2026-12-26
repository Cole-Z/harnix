import { useEffect, useMemo, useState } from 'react'
import { api, type ReplayResponse, type RunSummary, type StatsResponse, type StreamEvent } from '../lib/api'

interface ObservabilityProps {
  runs: RunSummary[]
  selectedRunId: string | null
}

interface SpanRow {
  name: string
  startMs: number
  durationMs: number
  kind: string
}

const NOISE_TYPES = new Set([
  'model_delta',
  'text_delta',
  'reasoning_delta',
  'status',
  'approval_resolved',
])

function parseTs(ts?: string): number {
  if (!ts) return 0
  const n = Date.parse(ts)
  return Number.isFinite(n) ? n : 0
}

function spansFromReplay(replay: ReplayResponse | null): SpanRow[] {
  const events = (replay?.events ?? []) as StreamEvent[]
  if (!events.length) return []

  const t0 = parseTs(events[0]?.ts) || Date.now()
  const spans: SpanRow[] = []
  const openTools = new Map<string, { start: number; name: string }>()
  let stepStart: number | null = null

  for (const ev of events) {
    if (NOISE_TYPES.has(ev.type)) continue
    const t = parseTs(ev.ts) - t0

    if (ev.type === 'step_start') {
      stepStart = t
      spans.push({
        name: `step ${String(ev.payload?.step ?? spans.length + 1)}`,
        startMs: t,
        durationMs: 12,
        kind: 'step',
      })
    }

    if (ev.type === 'model_done') {
      const lat = Number(ev.payload?.latency_ms ?? 80)
      spans.push({
        name: 'model turn',
        startMs: Math.max(0, t - lat),
        durationMs: lat,
        kind: 'model',
      })
    }

    if (ev.type === 'tool_start') {
      const id = String(ev.payload?.id ?? `${ev.ts}`)
      const name = String(ev.payload?.name ?? ev.payload?.tool ?? 'tool')
      openTools.set(id, { start: t, name })
    }

    if (ev.type === 'tool_end') {
      const id = String(ev.payload?.id ?? '')
      const name = String(ev.payload?.name ?? ev.payload?.tool ?? 'tool')
      const opened = openTools.get(id)
      const start = opened?.start ?? (stepStart ?? t)
      spans.push({
        name: opened?.name ?? name,
        startMs: start,
        durationMs: Math.max(8, t - start),
        kind: 'tool',
      })
      if (id) openTools.delete(id)
    }
  }

  return spans.sort((a, b) => a.startMs - b.startMs)
}

function outputPreviewFromReplay(replay: ReplayResponse | null): string {
  const events = (replay?.events ?? []) as StreamEvent[]
  let text = ''
  const toolOut: string[] = []
  for (const ev of events) {
    if (ev.type === 'model_delta' || ev.type === 'text_delta') {
      const d = ev.payload?.delta ?? ev.payload?.text
      if (typeof d === 'string') text += d
    }
    if (ev.type === 'model_done' && typeof ev.payload?.text === 'string') {
      text = String(ev.payload.text)
    }
    if (ev.type === 'tool_end') {
      const p = ev.payload?.output_preview ?? ev.payload?.output ?? ev.payload?.result
      if (p != null) toolOut.push(String(p))
    }
  }
  const combined = text.trim() || toolOut.join('\n\n')
  return combined.slice(0, 800) || '(no streamed output yet)'
}

export function Observability({ runs, selectedRunId }: ObservabilityProps) {
  const [stats, setStats] = useState<StatsResponse | null>(null)
  const [trace, setTrace] = useState<unknown>(null)
  const [replay, setReplay] = useState<ReplayResponse | null>(null)
  const [diffA, setDiffA] = useState<string>('')
  const [diffB, setDiffB] = useState<string>('')
  const [diff, setDiff] = useState<unknown>(null)
  const [replayA, setReplayA] = useState<ReplayResponse | null>(null)
  const [replayB, setReplayB] = useState<ReplayResponse | null>(null)

  const run = runs.find((r) => r.id === selectedRunId) ?? runs[0]

  const compareCandidates = useMemo(() => {
    const ids = new Set<string>()
    const pairs: [string, string][] = []
    for (const r of runs) {
      if (r.compare_with) {
        const key = [r.id, r.compare_with].sort().join(':')
        if (!ids.has(key)) {
          ids.add(key)
          pairs.push([r.id, r.compare_with])
        }
      }
      if (r.compare_of) {
        const key = [r.id, r.compare_of].sort().join(':')
        if (!ids.has(key)) {
          ids.add(key)
          pairs.push([r.compare_of, r.id])
        }
      }
    }
    return pairs
  }, [runs])

  useEffect(() => {
    api.getStats().then(setStats).catch(console.error)
  }, [])

  useEffect(() => {
    if (!run?.id) return
    api.getTrace(run.id).then(setTrace).catch(console.error)
    api.getReplay(run.id).then(setReplay).catch(console.error)
  }, [run?.id])

  useEffect(() => {
    if (!compareCandidates.length) {
      setDiffA('')
      setDiffB('')
      return
    }
    const [a, b] = compareCandidates[0]
    setDiffA(a)
    setDiffB(b)
  }, [compareCandidates])

  useEffect(() => {
    if (!diffA || !diffB) return
    api.getDiff(diffA, diffB).then(setDiff).catch(console.error)
    api.getReplay(diffA).then(setReplayA).catch(console.error)
    api.getReplay(diffB).then(setReplayB).catch(console.error)
  }, [diffA, diffB])

  const eventSpans = useMemo(() => spansFromReplay(replay), [replay])
  const traceSpans = Array.isArray((trace as { spans?: unknown[] })?.spans)
    ? ((trace as { spans: { name: string; duration_ms?: number; start_ms?: number }[] }).spans)
    : []
  const list =
    traceSpans.length > 0
      ? traceSpans.map((s) => ({
          name: s.name,
          startMs: s.start_ms ?? 0,
          durationMs: s.duration_ms ?? 40,
          kind: 'trace',
        }))
      : eventSpans

  const t0 = list.length ? Math.min(...list.map((s) => s.startMs)) : 0
  const tEnd = list.length ? Math.max(...list.map((s) => s.startMs + s.durationMs)) : 1
  const total = Math.max(tEnd - t0, 1)

  return (
    <div className="h-full overflow-y-auto p-6">
      <h2 className="mb-6 text-lg font-semibold tracking-tight">Observability</h2>

      <div className="grid gap-4 lg:grid-cols-3">
        <StatCard label="Runs" value={String(runs.length)} />
        <StatCard
          label="Active"
          value={String(runs.filter((r) => r.status === 'working' || r.status === 'blocked').length)}
        />
        <StatCard label="Spend (session)" value={`$${runs.reduce((s, r) => s + r.cost_usd, 0).toFixed(2)}`} />
      </div>

      {stats && <ProviderStats stats={stats} />}

      <section className="mt-8">
        <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-fg-faint">Trace waterfall</h3>
        <TraceWaterfall list={list} total={total} t0={t0} empty={!list.length && !trace && !replay} />
      </section>

      <section className="mt-8 grid gap-4 lg:grid-cols-2">
        <div>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <h3 className="text-xs font-semibold uppercase tracking-wider text-fg-faint">Diff</h3>
            {compareCandidates.length > 1 && (
              <select
                className="input-base max-w-xs py-1 text-xs"
                value={`${diffA}:${diffB}`}
                onChange={(e) => {
                  const [a, b] = e.target.value.split(':')
                  setDiffA(a)
                  setDiffB(b)
                }}
              >
                {compareCandidates.map(([a, b]) => (
                  <option key={`${a}:${b}`} value={`${a}:${b}`}>
                    {shortId(a)} vs {shortId(b)}
                  </option>
                ))}
              </select>
            )}
            {compareCandidates.length === 1 && (
              <span className="text-xs text-fg-faint">
                {shortId(diffA)} vs {shortId(diffB)}
              </span>
            )}
          </div>
          <DiffPanel diff={diff} replayA={replayA} replayB={replayB} runs={runs} />
        </div>
        <div>
          <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-fg-faint">Replay</h3>
          <ReplayScrubber replay={replay} />
        </div>
      </section>
    </div>
  )
}

function shortId(id: string) {
  return id.length > 10 ? `${id.slice(0, 8)}…` : id
}

function StatCard({ label, value }: { label: string; value: string }) {
  return (
    <div className="panel p-4">
      <p className="text-xs text-fg-faint">{label}</p>
      <p className="mt-1 font-mono text-2xl font-medium text-fg">{value}</p>
    </div>
  )
}

function ProviderStats({ stats }: { stats: StatsResponse }) {
  const rows = Array.isArray(stats.by_provider)
    ? (stats.by_provider as { provider?: string; model?: string; runs?: number; cost_usd?: number; tokens?: number }[])
    : []
  if (!rows.length) {
    return (
      <p className="mt-4 text-sm text-fg-faint">
        Total cost ${Number(stats.total_cost_usd ?? 0).toFixed(4)} · {String(stats.total_tokens ?? 0)} tokens
      </p>
    )
  }
  return (
    <div className="panel mt-4 divide-y divide-border">
      {rows.map((row, i) => (
        <div key={i} className="flex items-center justify-between px-4 py-3 text-sm">
          <span className="font-medium text-fg">
            {row.provider}/{row.model}
          </span>
          <span className="font-mono text-xs text-fg-muted">
            {row.runs ?? 0} runs · ${Number(row.cost_usd ?? 0).toFixed(4)} · {row.tokens ?? 0} tok
          </span>
        </div>
      ))}
    </div>
  )
}

function TraceWaterfall({
  list,
  total,
  t0,
  empty,
}: {
  list: SpanRow[]
  total: number
  t0: number
  empty: boolean
}) {
  if (!list.length) {
    return (
      <div className="panel p-4 text-sm text-fg-faint">
        {empty ? 'Select a run to load trace.' : 'No span data yet for this run.'}
      </div>
    )
  }

  return (
    <div className="panel space-y-2 p-4">
      {list.map((s, i) => {
        const left = ((s.startMs - t0) / total) * 100
        const width = Math.max((s.durationMs / total) * 100, 2)
        return (
          <div key={i} className="flex items-center gap-3 text-xs">
            <span className="w-36 truncate font-mono text-fg-muted">{s.name}</span>
            <div className="relative h-2 flex-1 rounded-sm bg-surface-overlay">
              <div
                className={`absolute top-0 h-full rounded-sm ${s.kind === 'tool' ? 'bg-teal-600/80' : 'bg-accent'}`}
                style={{ left: `${left}%`, width: `${width}%` }}
              />
            </div>
            <span className="w-16 text-right font-mono text-fg-faint">{Math.round(s.durationMs)}ms</span>
          </div>
        )
      })}
    </div>
  )
}

function DiffPanel({
  diff,
  replayA,
  replayB,
  runs,
}: {
  diff: unknown
  replayA: ReplayResponse | null
  replayB: ReplayResponse | null
  runs: RunSummary[]
}) {
  if (!diff) {
    return <div className="panel p-4 text-sm text-fg-faint">Select compare runs to load diff.</div>
  }
  const obj = diff as { a?: RunSummary; b?: RunSummary }
  const runA = obj.a ?? runs.find((r) => r.id === (diff as { a?: { run_id?: string } }).a?.run_id)
  const runB = obj.b ?? runs.find((r) => r.id === (diff as { b?: { run_id?: string } }).b?.run_id)
  if (runA && runB && 'provider' in runA && 'provider' in runB) {
    return (
      <div className="panel grid gap-3 p-4 text-sm sm:grid-cols-2">
        <DiffSide
          label="A"
          run={runA as RunSummary}
          preview={outputPreviewFromReplay(replayA)}
          other={runB as RunSummary}
        />
        <DiffSide
          label="B"
          run={runB as RunSummary}
          preview={outputPreviewFromReplay(replayB)}
          other={runA as RunSummary}
        />
      </div>
    )
  }
  return (
    <pre className="panel max-h-64 overflow-auto p-4 font-mono text-xs text-fg-muted">
      {JSON.stringify(diff, null, 2)}
    </pre>
  )
}

function DiffSide({
  label,
  run,
  preview,
  other,
}: {
  label: string
  run: RunSummary
  preview: string
  other: RunSummary
}) {
  const costDelta = run.cost_usd - other.cost_usd
  const tokDelta = run.tokens_in + run.tokens_out - (other.tokens_in + other.tokens_out)
  const latDelta = run.latency_ms - other.latency_ms

  return (
    <div>
      <p className="text-xs font-semibold text-accent">
        {label} · {run.provider}/{run.model}
      </p>
      <p className="mt-2 font-mono text-xs text-fg-muted">
        ${run.cost_usd.toFixed(6)}{' '}
        <span className={costDelta >= 0 ? 'text-amber-600' : 'text-teal-600'}>
          ({costDelta >= 0 ? '+' : ''}
          {costDelta.toFixed(6)})
        </span>
        {' · '}
        {run.tokens_in + run.tokens_out} tok{' '}
        <span className={tokDelta >= 0 ? 'text-amber-600' : 'text-teal-600'}>
          ({tokDelta >= 0 ? '+' : ''}
          {tokDelta})
        </span>
        {' · '}
        {run.latency_ms}ms{' '}
        <span className={latDelta >= 0 ? 'text-amber-600' : 'text-teal-600'}>
          ({latDelta >= 0 ? '+' : ''}
          {latDelta}ms)
        </span>
      </p>
      <p className="mt-2 line-clamp-2 text-xs text-fg-faint" title={run.prompt}>
        Prompt: {run.prompt}
      </p>
      <pre className="mt-2 max-h-40 overflow-auto rounded-md bg-surface p-2 font-mono text-[11px] text-fg whitespace-pre-wrap">
        {preview}
      </pre>
    </div>
  )
}

function ReplayScrubber({ replay }: { replay: ReplayResponse | null }) {
  const events = (replay?.events ?? []) as { type?: string; ts?: string }[]
  const [idx, setIdx] = useState(0)
  if (!events.length) {
    return <div className="panel p-4 text-sm text-fg-faint">No replay loaded.</div>
  }
  const current = events[Math.min(idx, events.length - 1)]
  return (
    <div className="panel space-y-3 p-4">
      <input
        type="range"
        min={0}
        max={Math.max(events.length - 1, 0)}
        value={idx}
        onChange={(e) => setIdx(Number(e.target.value))}
        className="w-full accent-accent"
      />
      <p className="font-mono text-xs text-fg-muted">
        {idx + 1}/{events.length} · {current?.type ?? 'event'}
      </p>
      <pre className="max-h-40 overflow-auto rounded-md bg-surface p-3 font-mono text-[11px] text-fg-muted">
        {JSON.stringify(current, null, 2)}
      </pre>
    </div>
  )
}
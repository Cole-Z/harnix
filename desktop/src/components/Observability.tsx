import { useEffect, useMemo, useState } from 'react'
import { api, type RunSummary, type StatsResponse } from '../lib/api'

interface ObservabilityProps {
  runs: RunSummary[]
  selectedRunId: string | null
}

export function Observability({ runs, selectedRunId }: ObservabilityProps) {
  const [stats, setStats] = useState<StatsResponse | null>(null)
  const [trace, setTrace] = useState<unknown>(null)
  const [replay, setReplay] = useState<unknown>(null)
  const [diff, setDiff] = useState<unknown>(null)
  const run = runs.find((r) => r.id === selectedRunId) ?? runs[0]

  useEffect(() => {
    api.getStats().then(setStats).catch(console.error)
  }, [])

  useEffect(() => {
    if (!run?.id) return
    api.getTrace(run.id).then(setTrace).catch(console.error)
    api.getReplay(run.id).then(setReplay).catch(console.error)
  }, [run?.id])

  useEffect(() => {
    const pair = runs.filter((r) => r.compare_of || r.compare_with)
    if (pair.length >= 2) {
      api.getDiff(pair[0].id, pair[1].id).then(setDiff).catch(console.error)
    }
  }, [runs])

  return (
    <div className="h-full overflow-y-auto p-6">
      <h2 className="mb-6 text-lg font-semibold tracking-tight">Observability</h2>

      <div className="grid gap-4 lg:grid-cols-3">
        <StatCard label="Runs" value={String(runs.length)} />
        <StatCard label="Active" value={String(runs.filter((r) => r.status === 'working' || r.status === 'blocked').length)} />
        <StatCard
          label="Spend (session)"
          value={`$${runs.reduce((s, r) => s + r.cost_usd, 0).toFixed(2)}`}
        />
      </div>

      {stats && <ProviderStats stats={stats} />}

      <section className="mt-8">
        <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-fg-faint">
          Trace waterfall
        </h3>
        <TraceWaterfall trace={trace} replay={replay} />
      </section>

      <section className="mt-8 grid gap-4 lg:grid-cols-2">
        <div>
          <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-fg-faint">Diff</h3>
          <DiffPanel diff={diff} />
        </div>
        <div>
          <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-fg-faint">Replay</h3>
          <ReplayScrubber replay={replay} />
        </div>
      </section>
    </div>
  )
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

function TraceWaterfall({ trace, replay }: { trace: unknown; replay: unknown }) {
  const spans = Array.isArray((trace as { spans?: unknown[] })?.spans)
    ? ((trace as { spans: { name: string; duration_ms?: number }[] }).spans)
    : []

  const eventSpans = useMemo(() => {
    const events = Array.isArray((replay as { events?: unknown[] })?.events)
      ? ((replay as { events: { type?: string; payload?: { latency_ms?: number } }[] }).events)
      : []
    return events
      .filter((e) => e.type && !['status', 'approval_resolved'].includes(e.type))
      .slice(0, 24)
      .map((e) => ({
        name: e.type ?? 'event',
        duration_ms: Number(e.payload?.latency_ms ?? 40),
      }))
  }, [replay])

  const list = spans.length ? spans : eventSpans
  if (!list.length) {
    return (
      <div className="panel p-4 text-sm text-fg-faint">
        {trace || replay ? 'No span data yet for this run.' : 'Select a run to load trace.'}
      </div>
    )
  }

  const max = Math.max(...list.map((s) => s.duration_ms ?? 1), 1)

  return (
    <div className="panel space-y-2 p-4">
      {list.map((s, i) => (
        <div key={i} className="flex items-center gap-3 text-xs">
          <span className="w-40 truncate font-mono text-fg-muted">{s.name}</span>
          <div className="h-2 flex-1 rounded-sm bg-surface-overlay">
            <div
              className="h-full rounded-sm bg-accent"
              style={{ width: `${((s.duration_ms ?? 0) / max) * 100}%` }}
            />
          </div>
          <span className="w-16 text-right font-mono text-fg-faint">{s.duration_ms ?? 0}ms</span>
        </div>
      ))}
    </div>
  )
}

function DiffPanel({ diff }: { diff: unknown }) {
  if (!diff) {
    return <div className="panel p-4 text-sm text-fg-faint">Select compare runs to load diff.</div>
  }
  const obj = diff as { a?: RunSummary; b?: RunSummary }
  if (obj.a && obj.b) {
    return (
      <div className="panel grid gap-3 p-4 text-sm sm:grid-cols-2">
        <DiffSide label="A" run={obj.a} />
        <DiffSide label="B" run={obj.b} />
      </div>
    )
  }
  return (
    <pre className="panel max-h-64 overflow-auto p-4 font-mono text-xs text-fg-muted">
      {JSON.stringify(diff, null, 2)}
    </pre>
  )
}

function DiffSide({ label, run }: { label: string; run: RunSummary }) {
  return (
    <div>
      <p className="text-xs font-semibold text-accent">
        {label} · {run.provider}/{run.model}
      </p>
      <p className="mt-2 font-mono text-xs text-fg-muted">
        ${run.cost_usd.toFixed(6)} · {run.tokens_in + run.tokens_out} tok · {run.latency_ms}ms
      </p>
      <p className="mt-2 line-clamp-4 text-fg">{run.prompt}</p>
    </div>
  )
}

function ReplayScrubber({ replay }: { replay: unknown }) {
  const events = Array.isArray((replay as { events?: unknown[] })?.events)
    ? ((replay as { events: { type?: string; ts?: string }[] }).events)
    : []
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

import { useEffect, useState } from 'react'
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
        <StatCard label="Active" value={String(runs.filter((r) => r.status === 'working').length)} />
        <StatCard
          label="Spend (session)"
          value={`$${runs.reduce((s, r) => s + r.cost_usd, 0).toFixed(2)}`}
        />
      </div>

      {stats && (
        <pre className="panel mt-4 max-h-40 overflow-auto p-4 font-mono text-xs text-fg-muted">
          {JSON.stringify(stats, null, 2)}
        </pre>
      )}

      <section className="mt-8">
        <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-fg-faint">
          Trace waterfall
        </h3>
        <TraceWaterfall trace={trace} />
      </section>

      <section className="mt-8 grid gap-4 lg:grid-cols-2">
        <div>
          <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-fg-faint">Diff</h3>
          <pre className="panel max-h-64 overflow-auto p-4 font-mono text-xs">
            {diff ? JSON.stringify(diff, null, 2) : 'Select compare runs to load diff.'}
          </pre>
        </div>
        <div>
          <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-fg-faint">Replay</h3>
          <pre className="panel max-h-64 overflow-auto p-4 font-mono text-xs">
            {replay ? JSON.stringify(replay, null, 2) : 'No replay loaded.'}
          </pre>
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

function TraceWaterfall({ trace }: { trace: unknown }) {
  const spans = Array.isArray((trace as { spans?: unknown[] })?.spans)
    ? ((trace as { spans: { name: string; duration_ms?: number }[] }).spans)
    : []

  if (!spans.length) {
    return (
      <div className="panel p-4 text-sm text-fg-faint">
        {trace ? 'No span data in trace payload.' : 'Select a run to load trace.'}
      </div>
    )
  }

  const max = Math.max(...spans.map((s) => s.duration_ms ?? 1), 1)

  return (
    <div className="panel space-y-2 p-4">
      {spans.map((s, i) => (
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
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  api,
  DEFAULT_MODELS,
  type Approval,
  type ProviderId,
  type RunSummary,
  type Space,
  type StreamEvent,
} from '../lib/api'
import { notifyOS } from '../lib/native'
import { ApprovalBar } from './ApprovalBar'
import { ModelSelector } from './ModelSelector'
import { Transcript } from './Transcript'

interface StudioProps {
  spaces: Space[]
  activeSpaceId: string | null
  runs: RunSummary[]
  selectedRunId: string | null
  onRunCreated: (run: RunSummary) => void
  onRefreshRuns: () => void
}

export function Studio({
  spaces,
  activeSpaceId,
  runs,
  selectedRunId,
  onRunCreated,
  onRefreshRuns,
}: StudioProps) {
  const [prompt, setPrompt] = useState('')
  const [provider, setProvider] = useState<ProviderId>('mock')
  const [model, setModel] = useState(DEFAULT_MODELS.mock)
  const [compareMode, setCompareMode] = useState(false)
  const [compareProvider, setCompareProvider] = useState<ProviderId>('mock')
  const [compareModel, setCompareModel] = useState(DEFAULT_MODELS.mock)
  const [events, setEvents] = useState<StreamEvent[]>([])
  const [compareEvents, setCompareEvents] = useState<StreamEvent[]>([])
  const [approval, setApproval] = useState<Approval | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [recording, setRecording] = useState(false)
  const mediaRef = useRef<MediaRecorder | null>(null)
  const chunksRef = useRef<Blob[]>([])

  const space = spaces.find((s) => s.id === activeSpaceId) ?? spaces[0]
  const primaryRun = runs.find((r) => r.id === selectedRunId)
  const compareRun = primaryRun?.compare_with
    ? runs.find((r) => r.id === primaryRun.compare_with || r.compare_of === primaryRun.id)
    : runs.find((r) => r.compare_of === primaryRun?.id)

  useEffect(() => {
    if (!selectedRunId) {
      setEvents([])
      setCompareEvents([])
      return
    }
    const unsub = api.subscribeRunEvents(selectedRunId, {
      onEvent: (ev) => {
        setEvents((prev) => [...prev, ev])
        if (ev.type === 'approval_requested' && ev.payload) {
          setApproval({
            id: String(ev.payload.approval_id ?? ev.payload.id ?? ''),
            run_id: selectedRunId,
            tool: String(ev.payload.tool ?? 'tool'),
            args: (ev.payload.args as Record<string, unknown>) ?? {},
            created_at: ev.ts,
          })
          void notifyOS(
            'Harnix — Needs approval',
            `${String(ev.payload.tool ?? 'tool')} is waiting for your decision`,
          )
        }
        if (ev.type === 'run_end' || (ev.type === 'status' && ev.payload?.status === 'done')) {
          void notifyOS('Harnix — Done', 'Agent run finished')
        }
      },
    })
    return unsub
  }, [selectedRunId])

  useEffect(() => {
    if (!compareRun?.id) {
      setCompareEvents([])
      return
    }
    return api.subscribeRunEvents(compareRun.id, {
      onEvent: (ev) => setCompareEvents((prev) => [...prev, ev]),
    })
  }, [compareRun?.id])

  const submit = useCallback(async () => {
    if (!space || !prompt.trim()) return
    setSubmitting(true)
    try {
      const compareWith = compareMode ? `${compareProvider}/${compareModel}` : undefined
      const run = await api.createRun({
        space_id: space.id,
        provider,
        model,
        prompt: prompt.trim(),
        compare_with: compareWith,
      })
      setEvents([])
      setCompareEvents([])
      setPrompt('')
      onRunCreated(run)
    } catch (e) {
      console.error(e)
    } finally {
      setSubmitting(false)
    }
  }, [space, prompt, compareMode, compareProvider, compareModel, provider, model, onRunCreated])

  const mockDemo = () => {
    setProvider('mock')
    setModel(DEFAULT_MODELS.mock)
    setPrompt('Summarize what Harnix Mission Control does in two sentences.')
  }

  const toggleMic = async () => {
    if (recording && mediaRef.current) {
      mediaRef.current.stop()
      setRecording(false)
      return
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      const recorder = new MediaRecorder(stream)
      chunksRef.current = []
      recorder.ondataavailable = (e) => {
        if (e.data.size) chunksRef.current.push(e.data)
      }
      recorder.onstop = async () => {
        stream.getTracks().forEach((t) => t.stop())
        const blob = new Blob(chunksRef.current, { type: 'audio/webm' })
        try {
          const { text } = await api.transcribeVoice(blob)
          if (text) setPrompt((p) => (p ? `${p} ${text}` : text))
        } catch (e) {
          console.error(e)
        }
      }
      mediaRef.current = recorder
      recorder.start()
      setRecording(true)
    } catch (e) {
      console.error(e)
    }
  }

  const handleApproval = async (decision: 'allow' | 'allow_session' | 'deny') => {
    if (!approval) return
    await api.respondApproval(approval.id, { decision })
    setApproval(null)
    onRefreshRuns()
  }

  const split = compareMode && compareRun

  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
        <ModelSelector
          provider={provider}
          model={model}
          onProviderChange={setProvider}
          onModelChange={setModel}
        />
        <label className="flex items-center gap-2 text-xs text-fg-muted">
          <input
            type="checkbox"
            className="rounded border-border"
            checked={compareMode}
            onChange={(e) => setCompareMode(e.target.checked)}
          />
          Compare mode
        </label>
        {compareMode && (
          <ModelSelector
            provider={compareProvider}
            model={compareModel}
            onProviderChange={setCompareProvider}
            onModelChange={setCompareModel}
            compact
          />
        )}
        <button type="button" className="btn-ghost text-xs" onClick={mockDemo}>
          Mock demo
        </button>
        <div className="ml-auto flex gap-2">
          <button
            type="button"
            className={`btn-ghost text-xs ${recording ? 'border-accent text-accent' : ''}`}
            onClick={toggleMic}
            aria-pressed={recording}
          >
            {recording ? 'Stop mic' : 'Voice'}
          </button>
          <button type="button" className="btn-primary text-xs" disabled={submitting} onClick={submit}>
            Run
          </button>
        </div>
      </header>

      <div className="border-b border-border px-4 py-3">
        <textarea
          className="input-base min-h-[88px] resize-y font-mono text-sm"
          placeholder="Compose a task for the agent…"
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) void submit()
          }}
        />
      </div>

      {approval && <ApprovalBar approval={approval} onDecision={handleApproval} />}

      <div className={`grid min-h-0 flex-1 ${split ? 'grid-cols-2' : 'grid-cols-1'}`}>
        <section className="min-h-0 overflow-y-auto border-r border-border">
          <TranscriptHeader label={primaryRun ? `${primaryRun.provider}/${primaryRun.model}` : 'Transcript'} />
          <Transcript events={events} />
        </section>
        {split && (
          <section className="min-h-0 overflow-y-auto">
            <TranscriptHeader
              label={compareRun ? `${compareRun.provider}/${compareRun.model}` : 'Compare'}
            />
            <Transcript events={compareEvents} />
          </section>
        )}
      </div>
    </div>
  )
}

function TranscriptHeader({ label }: { label: string }) {
  return (
    <div className="sticky top-0 z-10 border-b border-border bg-surface-raised/90 px-4 py-2 backdrop-blur-sm">
      <span className="font-mono text-xs text-fg-muted">{label}</span>
    </div>
  )
}
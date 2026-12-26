import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  api,
  DEFAULT_MODELS,
  type Approval,
  type ProviderId,
  type RunSummary,
  type Space,
  type StreamEvent,
  type TrustLevel,
} from '../lib/api'
import { markSetupStep } from '../lib/onboarding'
import { notifyOS } from '../lib/native'
import { ApprovalBar } from './ApprovalBar'
import { ChatTabs, deriveSessionTabs } from './ChatTabs'
import { ModelSelector } from './ModelSelector'
import { Transcript } from './Transcript'

interface StudioProps {
  spaces: Space[]
  activeSpaceId: string | null
  runs: RunSummary[]
  selectedRunId: string | null
  onRunCreated: (run: RunSummary) => void
  onRefreshRuns: () => void
  onCreateSpaceRequest?: () => void
  onSpaceUpdated?: (space: Space) => void
  onOpenSetupGuide?: () => void
  focusComposerToken?: number
}

function trustOf(space: Space | undefined): TrustLevel {
  const t = (space?.trust || 'untrusted').toLowerCase()
  if (t === 'trusted') return 'trusted'
  if (t === 'read_only' || t === 'readonly' || t === 'read-only') return 'read_only'
  return 'untrusted'
}

export function Studio({
  spaces,
  activeSpaceId,
  runs,
  selectedRunId,
  onRunCreated,
  onRefreshRuns,
  onCreateSpaceRequest,
  onSpaceUpdated,
  onOpenSetupGuide,
  focusComposerToken,
}: StudioProps) {
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const [provider, setProvider] = useState<ProviderId>('mock')
  const [model, setModel] = useState(DEFAULT_MODELS.mock)
  const [compareMode, setCompareMode] = useState(false)
  const [compareProvider, setCompareProvider] = useState<ProviderId>('mock')
  const [compareModel, setCompareModel] = useState(DEFAULT_MODELS.mock)
  const [sessionEvents, setSessionEvents] = useState<Record<string, StreamEvent[]>>({})
  const [compareEvents, setCompareEvents] = useState<StreamEvent[]>([])
  const [approval, setApproval] = useState<Approval | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [canceling, setCanceling] = useState(false)
  const [recording, setRecording] = useState(false)
  const [closedSessions, setClosedSessions] = useState<Set<string>>(() => new Set())
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null)
  const [draftSessionId, setDraftSessionId] = useState<string | null>(null)
  const [trustError, setTrustError] = useState<string | null>(null)
  const [trustBusy, setTrustBusy] = useState(false)
  const mediaRef = useRef<MediaRecorder | null>(null)
  const chunksRef = useRef<Blob[]>([])
  const textareaRef = useRef<HTMLTextAreaElement | null>(null)
  const scrollRef = useRef<HTMLElement | null>(null)

  const space = spaces.find((s) => s.id === activeSpaceId) ?? spaces[0]
  const noSpaces = spaces.length === 0
  const trust = trustOf(space)

  const allTabs = useMemo(
    () => deriveSessionTabs(runs, space?.id ?? null).filter((t) => !closedSessions.has(t.id)),
    [runs, space?.id, closedSessions],
  )

  const tabs = useMemo(() => {
    if (draftSessionId && !allTabs.some((t) => t.id === draftSessionId)) {
      return [
        { id: draftSessionId, title: 'New chat', status: 'idle', runIds: [] as string[] },
        ...allTabs,
      ]
    }
    return allTabs
  }, [allTabs, draftSessionId])

  // Ensure a ready chat tab once a space exists.
  useEffect(() => {
    if (!space || noSpaces) return
    if (activeSessionId && (tabs.some((t) => t.id === activeSessionId) || draftSessionId === activeSessionId)) {
      return
    }
    if (allTabs[0]) {
      setActiveSessionId(allTabs[0].id)
      setDraftSessionId(null)
      return
    }
    const id = crypto.randomUUID()
    setDraftSessionId(id)
    setActiveSessionId(id)
  }, [space?.id, noSpaces, allTabs, tabs, activeSessionId, draftSessionId])

  useEffect(() => {
    if (selectedRunId) {
      const run = runs.find((r) => r.id === selectedRunId)
      if (run) {
        const sid = run.session_id || run.id
        setActiveSessionId(sid)
        setDraftSessionId(null)
      }
    }
  }, [selectedRunId, runs])

  useEffect(() => {
    if (focusComposerToken) {
      textareaRef.current?.focus()
    }
  }, [focusComposerToken])

  useEffect(() => {
    setTrustError(null)
  }, [space?.id])

  const sessionTab = tabs.find((t) => t.id === activeSessionId)
  const sessionRuns = useMemo(() => {
    if (!activeSessionId || !space) return []
    return runs
      .filter((r) => r.space_id === space.id && !r.compare_of && (r.session_id || r.id) === activeSessionId)
      .sort((a, b) => a.created_at.localeCompare(b.created_at))
  }, [runs, space, activeSessionId])

  const primaryRun = sessionRuns[sessionRuns.length - 1] ?? runs.find((r) => r.id === selectedRunId)
  const compareRun = primaryRun?.compare_with
    ? runs.find((r) => r.id === primaryRun.compare_with || r.compare_of === primaryRun.id)
    : runs.find((r) => r.compare_of === primaryRun?.id)

  const canCancel =
    primaryRun && (primaryRun.status === 'working' || primaryRun.status === 'blocked')

  const promptKey = activeSessionId ?? 'default'
  const prompt = drafts[promptKey] ?? ''
  const setPrompt = (v: string) => setDrafts((d) => ({ ...d, [promptKey]: v }))

  const events = sessionEvents[activeSessionId ?? ''] ?? []

  // Subscribe to the latest run in the active session; append events.
  useEffect(() => {
    setApproval(null)
    if (!primaryRun?.id || !activeSessionId) return
    const runId = primaryRun.id
    const sid = activeSessionId
    const unsub = api.subscribeRunEvents(runId, {
      onEvent: (ev) => {
        setSessionEvents((prev) => {
          const list = prev[sid] ?? []
          const seq = ev.seq ?? (ev.payload?.seq as number | undefined)
          if (typeof seq === 'number' && list.some((e) => e.seq === seq && e.run_id === runId)) {
            return prev
          }
          return { ...prev, [sid]: [...list, { ...ev, run_id: runId }] }
        })
        if (ev.type === 'approval_requested' && ev.payload) {
          const args =
            (ev.payload.arguments as Record<string, unknown> | undefined) ??
            (ev.payload.args as Record<string, unknown> | undefined) ??
            {}
          setApproval({
            id: String(ev.payload.approval_id ?? ev.payload.id ?? ''),
            run_id: runId,
            tool: String(ev.payload.tool ?? 'tool'),
            args,
            created_at: ev.ts,
          })
          void notifyOS(
            'Harnix — Needs approval',
            `${String(ev.payload.tool ?? 'tool')} is waiting for your decision`,
          )
        }
        if (ev.type === 'approval_resolved') {
          setApproval(null)
        }
        if (
          ev.type === 'run_end' ||
          (ev.type === 'status' &&
            (ev.payload?.status === 'done' ||
              ev.payload?.status === 'canceled' ||
              ev.payload?.status === 'error'))
        ) {
          setApproval(null)
          if (ev.type === 'run_end' || ev.payload?.status === 'done') {
            void notifyOS('Harnix — Done', 'Agent turn finished')
          }
          onRefreshRuns()
        }
      },
    })
    return unsub
  }, [primaryRun?.id, activeSessionId, onRefreshRuns])

  useEffect(() => {
    if (!primaryRun) return
    if (primaryRun.status !== 'blocked') {
      setApproval(null)
    }
  }, [primaryRun?.status, primaryRun?.id])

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
    if (!space || !prompt.trim() || noSpaces) return
    if (trust === 'untrusted') return
    setSubmitting(true)
    try {
      const compareWith = compareMode ? `${compareProvider}/${compareModel}` : undefined
      const run = await api.createRun({
        space_id: space.id,
        provider,
        model,
        prompt: prompt.trim(),
        compare_with: compareWith,
        session_id: activeSessionId || undefined,
      })
      const sid = run.session_id || run.id
      const prevKey = activeSessionId ?? 'default'
      setDraftSessionId(null)
      setActiveSessionId(sid)
      setDrafts((d) => {
        const next = { ...d, [sid]: '' }
        if (prevKey !== sid) delete next[prevKey]
        return next
      })
      markSetupStep('chat')
      onRunCreated(run)
    } catch (e) {
      console.error(e)
    } finally {
      setSubmitting(false)
    }
  }, [
    space,
    prompt,
    compareMode,
    compareProvider,
    compareModel,
    provider,
    model,
    onRunCreated,
    noSpaces,
    trust,
    activeSessionId,
    draftSessionId,
    setPrompt,
  ])

  const cancelRun = async () => {
    if (!primaryRun?.id || !canCancel) return
    setCanceling(true)
    try {
      await api.cancelRun(primaryRun.id)
      setApproval(null)
      onRefreshRuns()
    } catch (e) {
      console.error(e)
    } finally {
      setCanceling(false)
    }
  }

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
          if (text) setPrompt(prompt ? `${prompt} ${text}` : text)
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

  const setTrust = async (next: TrustLevel) => {
    if (!space) return
    setTrustBusy(true)
    setTrustError(null)
    // Optimistic UI so the banner clears immediately when the daemon accepts.
    onSpaceUpdated?.({ ...space, trust: next })
    try {
      const updated = await api.setSpaceTrust(space.id, next)
      const trust = trustOf(updated)
      markSetupStep('workspace')
      onSpaceUpdated?.({ ...updated, trust })
      onRefreshRuns()
    } catch (e) {
      // Roll back optimistic trust on failure.
      onSpaceUpdated?.({ ...space, trust: space.trust ?? 'untrusted' })
      const msg = e instanceof Error ? e.message : String(e)
      setTrustError(msg || 'Could not update workspace trust')
      console.error(e)
    } finally {
      setTrustBusy(false)
    }
  }

  const newChat = () => {
    const id = crypto.randomUUID()
    setDraftSessionId(id)
    setActiveSessionId(id)
    setCompareEvents([])
    setApproval(null)
    queueMicrotask(() => textareaRef.current?.focus())
  }

  const closeTab = (id: string) => {
    setClosedSessions((prev) => new Set(prev).add(id))
    if (draftSessionId === id) setDraftSessionId(null)
    if (activeSessionId === id) {
      const remaining = tabs.filter((t) => t.id !== id)
      if (remaining[0]) setActiveSessionId(remaining[0].id)
      else newChat()
    }
  }

  const split = compareMode && compareRun
  const blockedByTrust = trust === 'untrusted'

  return (
    <div className="flex h-full min-h-0 flex-col">
      {space && (
        <div className="flex items-center gap-2 border-b border-border px-4 py-2 text-xs">
          <span className="truncate font-medium text-fg">{space.name}</span>
          <span className="truncate font-mono text-[10px] text-fg-faint" title={space.path}>
            {space.path}
          </span>
          <TrustBadge trust={trust} disabled={trustBusy} onChange={(t) => void setTrust(t)} />
          {onOpenSetupGuide && (
            <button type="button" className="btn-ghost ml-auto text-[10px]" onClick={onOpenSetupGuide}>
              Setup Guide
            </button>
          )}
        </div>
      )}

      {!noSpaces && (
        <ChatTabs
          tabs={tabs}
          activeId={activeSessionId}
          onSelect={(id) => {
            setActiveSessionId(id)
            if (draftSessionId && id !== draftSessionId) {
              /* keep draft until used */
            }
          }}
          onClose={closeTab}
          onNew={newChat}
        />
      )}

      <header
        className={`studio-toolbar flex items-center gap-2 border-b border-border px-4 py-3 ${
          split ? 'flex-nowrap overflow-x-auto' : 'flex-wrap'
        }`}
      >
        <ModelSelector
          provider={provider}
          model={model}
          onProviderChange={setProvider}
          onModelChange={setModel}
        />
        <label className="flex shrink-0 items-center gap-2 text-xs text-fg-muted">
          <input
            type="checkbox"
            className="rounded border-border"
            checked={compareMode}
            onChange={(e) => setCompareMode(e.target.checked)}
          />
          Compare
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
        <button type="button" className="btn-ghost shrink-0 text-xs" onClick={mockDemo}>
          Mock demo
        </button>
        <div className="ml-auto flex shrink-0 gap-2">
          {canCancel && (
            <button
              type="button"
              className="btn-ghost text-xs text-red-600 dark:text-red-400"
              disabled={canceling}
              onClick={() => void cancelRun()}
            >
              Stop
            </button>
          )}
          <button
            type="button"
            className={`btn-ghost shrink-0 text-xs ${recording ? 'border-accent text-accent' : ''}`}
            onClick={toggleMic}
            aria-pressed={recording}
          >
            {recording ? 'Stop mic' : 'Voice'}
          </button>
          <button
            type="button"
            className="btn-primary shrink-0 text-xs"
            disabled={submitting || noSpaces || !space || blockedByTrust || !!canCancel}
            onClick={() => void submit()}
          >
            Send
          </button>
        </div>
      </header>

      {noSpaces && (
        <div className="mx-4 mt-3 flex items-center justify-between gap-3 rounded-lg border border-dashed border-accent/40 bg-accent-muted px-4 py-3 text-sm">
          <p className="text-fg-muted">No workspace spaces yet. Create one to run agents.</p>
          <button type="button" className="btn-primary text-xs" onClick={onCreateSpaceRequest}>
            + Create Space
          </button>
        </div>
      )}

      {space && blockedByTrust && (
        <TrustDialog
          path={space.path}
          busy={trustBusy}
          error={trustError}
          onTrust={(t) => void setTrust(t)}
        />
      )}
      {space && !blockedByTrust && trustError && (
        <div className="mx-4 mt-3 rounded-lg border border-red-500/40 bg-red-500/10 px-4 py-2 text-xs text-red-700 dark:text-red-300">
          {trustError}
        </div>
      )}

      <div className="border-b border-border px-4 py-3">
        <textarea
          ref={textareaRef}
          className="input-base min-h-[88px] resize-y font-mono text-sm"
          placeholder="Message your agent… (Enter to send, Shift+Enter for newline)"
          value={prompt}
          disabled={blockedByTrust || noSpaces}
          onChange={(e) => setPrompt(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== 'Enter') return
            if (e.nativeEvent.isComposing || e.keyCode === 229) return
            if (e.shiftKey) return
            e.preventDefault()
            void submit()
          }}
        />
        <p className="mt-1.5 text-[10px] text-fg-faint">Enter to send · Shift+Enter newline</p>
      </div>

      {approval && primaryRun?.status === 'blocked' && (
        <ApprovalBar approval={approval} onDecision={handleApproval} />
      )}

      <div className={`grid min-h-0 flex-1 ${split ? 'grid-cols-2' : 'grid-cols-1'}`}>
        <section ref={scrollRef} className="min-h-0 overflow-y-auto border-r border-border">
          <TranscriptHeader
            label={
              sessionTab
                ? `${provider} · ${sessionRuns.length || 1} turn${sessionRuns.length === 1 ? '' : 's'}`
                : primaryRun
                  ? `${primaryRun.provider}/${primaryRun.model}`
                  : 'Transcript'
            }
          />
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

function TrustBadge({
  trust,
  onChange,
  disabled,
}: {
  trust: TrustLevel
  onChange: (t: TrustLevel) => void
  disabled?: boolean
}) {
  const label =
    trust === 'trusted' ? 'Trusted' : trust === 'read_only' ? 'Read-Only' : 'Untrusted'
  const color =
    trust === 'trusted'
      ? 'bg-accent-muted text-accent'
      : trust === 'read_only'
        ? 'bg-amber-500/15 text-amber-700 dark:text-amber-300'
        : 'bg-red-500/10 text-red-700 dark:text-red-300'
  return (
    <div className="relative">
      <select
        className={`cursor-pointer appearance-none rounded-md border-0 py-0.5 pl-2 pr-6 text-[10px] font-semibold uppercase tracking-wide outline-none ${color} disabled:cursor-wait disabled:opacity-70`}
        value={trust}
        disabled={disabled}
        onChange={(e) => onChange(e.target.value as TrustLevel)}
        aria-label="Workspace trust"
        title="Workspace trust"
      >
        <option value="trusted">Trusted</option>
        <option value="read_only">Read-Only</option>
        <option value="untrusted">Untrusted</option>
      </select>
      <span className="pointer-events-none absolute right-1.5 top-1/2 -translate-y-1/2 text-[8px] opacity-60">
        ▾
      </span>
      <span className="sr-only">{label}</span>
    </div>
  )
}

function TrustDialog({
  path,
  onTrust,
  busy,
  error,
}: {
  path: string
  onTrust: (t: TrustLevel) => void
  busy?: boolean
  error?: string | null
}) {
  return (
    <div className="mx-4 mt-3 rounded-lg border border-amber-500/40 bg-amber-500/10 px-4 py-3 text-sm">
      <p className="font-medium text-fg">Trust this folder?</p>
      <p className="mt-1 font-mono text-xs text-fg-muted break-all">{path}</p>
      <p className="mt-2 text-xs text-fg-muted">
        Agents can only run after you trust this workspace. Harnix enforces this in the daemon — not
        just the UI.
      </p>
      {error && (
        <p className="mt-2 text-xs text-red-700 dark:text-red-300" role="alert">
          {error}
        </p>
      )}
      <div className="mt-3 flex flex-wrap gap-2">
        <button
          type="button"
          className="btn-primary text-xs"
          disabled={busy}
          onClick={() => onTrust('trusted')}
        >
          {busy ? 'Updating…' : 'Trust Folder'}
        </button>
        <button
          type="button"
          className="btn-ghost text-xs"
          disabled={busy}
          onClick={() => onTrust('read_only')}
        >
          Read-Only
        </button>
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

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
import { Composer } from './Composer'
import { GuidedStep } from './GuidedStep'
import { ModelSelector } from './ModelSelector'
import { Transcript } from './Transcript'

interface StudioProps {
  spaces: Space[]
  activeSpaceId: string | null
  runs: RunSummary[]
  selectedRunId: string | null
  hasConnection?: boolean
  onRunCreated: (run: RunSummary) => void
  onRefreshRuns: () => void
  onCreateSpaceRequest?: () => void
  onSpaceUpdated?: (space: Space) => void
  onOpenSetupGuide?: () => void
  onConnectAgents?: () => void
  onClearSelectedRun?: () => void
  onSelectSpace?: (id: string) => void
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
  hasConnection = true,
  onRunCreated,
  onRefreshRuns,
  onCreateSpaceRequest,
  onSpaceUpdated,
  onOpenSetupGuide,
  onConnectAgents,
  onClearSelectedRun,
  onSelectSpace,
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
  const scrollRef = useRef<HTMLElement | null>(null)
  const appliedSelectedRunId = useRef<string | null>(null)
  const refreshRunsRef = useRef(onRefreshRuns)
  const refreshedTerminalRuns = useRef(new Set<string>())
  const activeSpaceRef = useRef<string | null>(null)

  useEffect(() => {
    refreshRunsRef.current = onRefreshRuns
  }, [onRefreshRuns])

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
        { id: draftSessionId, title: 'Untitled chat', status: 'idle', runIds: [] as string[] },
        ...allTabs,
      ]
    }
    return allTabs
  }, [allTabs, draftSessionId])

  // Switching Spaces must drop the previous Space's draft/session so transcripts
  // and composer state cannot leak across workspaces.
  useEffect(() => {
    const nextSpaceId = space?.id ?? null
    if (activeSpaceRef.current === nextSpaceId) return
    activeSpaceRef.current = nextSpaceId
    setActiveSessionId(null)
    setDraftSessionId(null)
    setApproval(null)
    setCompareEvents([])
  }, [space?.id])

  // Keep a usable chat session without fighting New Chat or background polls.
  useEffect(() => {
    if (!space || noSpaces) return
    if (draftSessionId && activeSessionId === draftSessionId) return
    if (activeSessionId && allTabs.some((t) => t.id === activeSessionId)) return
    if (allTabs[0]) {
      setActiveSessionId(allTabs[0].id)
      return
    }
    if (draftSessionId) {
      setActiveSessionId(draftSessionId)
      return
    }
    const id = crypto.randomUUID()
    setDraftSessionId(id)
    setActiveSessionId(id)
  }, [space?.id, noSpaces, allTabs, activeSessionId, draftSessionId])

  // Apply sidebar/run selection only when the selected run actually changes.
  // Re-applying on every runs poll was resetting New Chat and wiping the composer.
  useEffect(() => {
    if (!selectedRunId) {
      appliedSelectedRunId.current = null
      return
    }
    if (appliedSelectedRunId.current === selectedRunId) return
    const run = runs.find((r) => r.id === selectedRunId)
    if (!run) return
    appliedSelectedRunId.current = selectedRunId
    const sid = run.session_id || run.id
    setActiveSessionId(sid)
    setDraftSessionId((cur) => (cur === sid ? cur : null))
  }, [selectedRunId, runs])

  useEffect(() => {
    setTrustError(null)
  }, [space?.id])

  const sessionRuns = useMemo(() => {
    if (!activeSessionId || !space) return []
    return runs
      .filter((r) => r.space_id === space.id && !r.compare_of && (r.session_id || r.id) === activeSessionId)
      .sort((a, b) => a.created_at.localeCompare(b.created_at))
  }, [runs, space, activeSessionId])

  const selectedRun = runs.find((r) => r.id === selectedRunId)
  const primaryRun =
    sessionRuns[sessionRuns.length - 1] ??
    (selectedRun &&
    space &&
    selectedRun.space_id === space.id &&
    (selectedRun.session_id || selectedRun.id) === activeSessionId
      ? selectedRun
      : undefined)
  const compareRun = primaryRun?.compare_with
    ? runs.find((r) => r.id === primaryRun.compare_with || r.compare_of === primaryRun.id)
    : runs.find((r) => r.compare_of === primaryRun?.id)

  const canCancel =
    !!primaryRun && (primaryRun.status === 'working' || primaryRun.status === 'blocked')

  const promptKey = activeSessionId ?? 'default'
  const prompt = drafts[promptKey] ?? ''
  const setPrompt = (v: string) => setDrafts((d) => ({ ...d, [promptKey]: v }))

  const events = sessionEvents[activeSessionId ?? ''] ?? []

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
        const terminal =
          ev.type === 'run_end' ||
          (ev.type === 'status' &&
            (ev.payload?.status === 'done' ||
              ev.payload?.status === 'canceled' ||
              ev.payload?.status === 'error'))
        if (terminal) {
          setApproval(null)
          if (ev.type === 'run_end' || ev.payload?.status === 'done') {
            void notifyOS('Harnix — Done', 'Agent turn finished')
          }
          if (!refreshedTerminalRuns.current.has(runId)) {
            refreshedTerminalRuns.current.add(runId)
            refreshRunsRef.current()
          }
        }
      },
    })
    return unsub
  }, [primaryRun?.id, activeSessionId])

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
    onSpaceUpdated?.({ ...space, trust: next })
    try {
      const updated = await api.setSpaceTrust(space.id, next)
      const nextTrust = trustOf(updated)
      markSetupStep('workspace')
      onSpaceUpdated?.({ ...updated, trust: nextTrust })
      onRefreshRuns()
    } catch (e) {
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
    onClearSelectedRun?.()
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
  const composerDisabled = blockedByTrust || noSpaces

  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface-raised px-4 py-3">
        <div className="min-w-0">
          <p className="text-sm font-semibold text-fg">Chat</p>
          <p className="text-xs text-fg-muted">Pick a Space and agent, then send a message.</p>
        </div>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {spaces.length > 0 && (
            <label className="flex items-center gap-2 text-xs text-fg-muted">
              Space
              <select
                className="input-base w-auto min-w-[10rem] py-1.5 text-xs"
                value={space?.id ?? ''}
                onChange={(e) => onSelectSpace?.(e.target.value)}
                aria-label="Active space"
              >
                {spaces.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </label>
          )}
          {space && <TrustBadge trust={trust} disabled={trustBusy} onChange={(t) => void setTrust(t)} />}
          <span className={`status-pill ${hasConnection ? 'status-pill-ready' : ''}`}>
            {hasConnection ? 'Agent ready' : 'No agent connected'}
          </span>
          {onOpenSetupGuide && (
            <button type="button" className="btn-ghost text-xs" onClick={onOpenSetupGuide}>
              Setup
            </button>
          )}
        </div>
      </header>

      {!hasConnection && (
        <GuidedStep
          step={1}
          title="Connect an agent"
          body="Sign in with Claude Code, Codex, or Gemini — or add an API key. Then come back here to chat."
          actionLabel="Connect agent"
          onAction={() => onConnectAgents?.()}
        />
      )}

      {noSpaces && (
        <GuidedStep
          step={2}
          title="Choose a Space"
          body="A Space is the project folder the agent can read. Create one to continue."
          actionLabel="Choose folder"
          onAction={() => onCreateSpaceRequest?.()}
        />
      )}

      {space && blockedByTrust && (
        <GuidedStep
          step={2}
          title="Trust this Space"
          body={`Agents stay blocked until you trust ${space.path}. You can also allow read-only access.`}
          actionLabel={trustBusy ? 'Updating…' : 'Trust folder'}
          onAction={() => void setTrust('trusted')}
          secondary={
            <>
              <button
                type="button"
                className="mt-2 text-xs text-accent underline-offset-2 hover:underline"
                disabled={trustBusy}
                onClick={() => void setTrust('read_only')}
              >
                Use read-only instead
              </button>
              {trustError && (
                <p className="mt-2 text-xs text-red-300" role="alert">
                  {trustError}
                </p>
              )}
            </>
          }
        />
      )}

      {space && !blockedByTrust && trustError && (
        <div className="mx-4 mt-3 rounded-lg border border-red-500/40 bg-red-500/10 px-4 py-2 text-xs text-red-300">
          {trustError}
        </div>
      )}

      {!noSpaces && (
        <ChatTabs
          tabs={tabs}
          activeId={activeSessionId}
          onSelect={(id) => {
            setActiveSessionId(id)
          }}
          onClose={closeTab}
          onNew={newChat}
        />
      )}

      <div
        className={`studio-toolbar flex items-center gap-2 border-b border-border px-4 py-2 ${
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
          Try mock demo
        </button>
      </div>

      {approval && primaryRun?.status === 'blocked' && (
        <ApprovalBar approval={approval} onDecision={handleApproval} />
      )}

      <div className={`grid min-h-0 flex-1 ${split ? 'grid-cols-2' : 'grid-cols-1'}`}>
        <section ref={scrollRef} className="min-h-0 overflow-y-auto">
          <TranscriptHeader
            label={
              sessionRuns.length > 0
                ? `${provider} · ${sessionRuns.length} turn${sessionRuns.length === 1 ? '' : 's'}`
                : 'Ready when you are'
            }
          />
          {events.length === 0 ? (
            <div className="px-6 py-10 text-center">
              <p className="text-sm font-medium text-fg">Start the conversation</p>
              <p className="mt-1 text-sm text-fg-muted">
                Type a message below and press Enter. The transcript will stream here.
              </p>
            </div>
          ) : (
            <Transcript events={events} />
          )}
        </section>
        {split && (
          <section className="min-h-0 overflow-y-auto border-l border-border">
            <TranscriptHeader
              label={compareRun ? `${compareRun.provider}/${compareRun.model}` : 'Compare'}
            />
            <Transcript events={compareEvents} />
          </section>
        )}
      </div>

      <Composer
        sessionKey={promptKey}
        value={prompt}
        disabled={composerDisabled}
        submitting={submitting}
        canCancel={canCancel}
        canceling={canceling}
        recording={recording}
        focusToken={focusComposerToken}
        placeholder={
          noSpaces
            ? 'Create a Space to start chatting'
            : blockedByTrust
              ? 'Trust this Space to start chatting'
              : !hasConnection
                ? 'Connect an agent, or try the mock demo…'
                : 'Message your agent…'
        }
        onChange={setPrompt}
        onSend={() => void submit()}
        onCancel={() => void cancelRun()}
        onToggleMic={() => void toggleMic()}
      />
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
  const label = trust === 'trusted' ? 'Trusted' : trust === 'read_only' ? 'Read-only' : 'Untrusted'
  const tone =
    trust === 'trusted'
      ? 'status-pill-ready'
      : trust === 'read_only'
        ? 'border-amber-400/40 text-amber-200'
        : 'border-red-400/40 text-red-300'
  return (
    <label className={`status-pill ${tone}`}>
      <span className="sr-only">Workspace trust</span>
      <select
        className="cursor-pointer appearance-none bg-transparent text-[11px] font-semibold uppercase tracking-wide outline-none disabled:cursor-wait disabled:opacity-70"
        value={trust}
        disabled={disabled}
        onChange={(e) => onChange(e.target.value as TrustLevel)}
        aria-label="Workspace trust"
        title="Workspace trust"
      >
        <option value="trusted">Trusted</option>
        <option value="read_only">Read-only</option>
        <option value="untrusted">Untrusted</option>
      </select>
      <span className="sr-only">{label}</span>
    </label>
  )
}

function TranscriptHeader({ label }: { label: string }) {
  return (
    <div className="sticky top-0 z-10 border-b border-border bg-surface/90 px-4 py-2 backdrop-blur-sm">
      <span className="font-mono text-xs text-fg-muted">{label}</span>
    </div>
  )
}

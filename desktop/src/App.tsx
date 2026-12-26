import { useCallback, useEffect, useRef, useState } from 'react'
import { Agents } from './components/Agents'
import { CreateSpaceModal } from './components/CreateSpaceModal'
import { Guardrails } from './components/Guardrails'
import { Observability } from './components/Observability'
import { SetupGuide } from './components/SetupGuide'
import { Sidebar, type NavView } from './components/Sidebar'
import { Studio } from './components/Studio'
import { api, pathsLikelySame, type ProviderId, type RunSummary, type Space } from './lib/api'
import {
  getCompletedSteps,
  isSetupComplete,
  isSetupSkipped,
  markSetupStep,
  skipSetupGuide,
} from './lib/onboarding'
import { pickWorkspaceFolder } from './lib/native'
import { getStoredTheme, setStoredTheme, applyTheme, type ThemeMode } from './lib/theme'

function spaceTrusted(s: Space): boolean {
  const t = (s.trust || 'untrusted').toLowerCase()
  return t === 'trusted' || t === 'read_only' || t === 'readonly' || t === 'read-only'
}

export default function App() {
  const [view, setView] = useState<NavView>('studio')
  const [runs, setRuns] = useState<RunSummary[]>([])
  const [spaces, setSpaces] = useState<Space[]>([])
  const [activeSpaceId, setActiveSpaceId] = useState<string | null>(null)
  const [selectedRunId, setSelectedRunId] = useState<string | null>(null)
  const [theme, setTheme] = useState<ThemeMode>(() => getStoredTheme())
  const [createOpen, setCreateOpen] = useState(false)
  const [createPath, setCreatePath] = useState('')
  const [createName, setCreateName] = useState('')
  const [createBusy, setCreateBusy] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)
  const [showSetup, setShowSetup] = useState(() => !isSetupSkipped() && !isSetupComplete())
  const [setupSteps, setSetupSteps] = useState(() => getCompletedSteps())
  const [highlightSub, setHighlightSub] = useState<string | null>(null)
  const [hasRealConnection, setHasRealConnection] = useState(false)
  const [focusComposerToken, setFocusComposerToken] = useState(0)
  const refreshSeq = useRef(0)

  const refresh = useCallback(async () => {
    const seq = ++refreshSeq.current
    try {
      const [r, s, c] = await Promise.all([
        api.listRuns(),
        api.listSpaces(),
        api.getConnections().catch(() => null),
      ])
      if (seq !== refreshSeq.current) return
      setRuns(r)
      setSpaces(s)
      if (!activeSpaceId && s[0]) setActiveSpaceId(s[0].id)
      if (c) {
        const subReady = (c.subscriptions ?? []).some((x) => x.connected || x.binary_path)
        const apiReady = c.providers.some(
          (p) => p.id !== 'mock' && p.id !== 'ollama' && p.connected,
        )
        const ollama = c.providers.some((p) => p.id === 'ollama' && p.connected)
        const ready = subReady || apiReady || ollama
        setHasRealConnection(ready)
        if (ready) markSetupStep('connect')
        if (s.some(spaceTrusted)) markSetupStep('workspace')
        setSetupSteps(getCompletedSteps())
      }
    } catch {
      /* daemon offline — UI still usable */
    }
  }, [activeSpaceId])

  useEffect(() => {
    void refresh()
    const t = window.setInterval(() => void refresh(), 4000)
    return () => window.clearInterval(t)
  }, [refresh])

  useEffect(() => {
    if (!showSetup && !isSetupSkipped() && !isSetupComplete()) {
      // keep closed if user dismissed this session after completing chat step
    }
  }, [showSetup])

  const cycleTheme = () => {
    const next: ThemeMode = theme === 'system' ? 'light' : theme === 'light' ? 'dark' : 'system'
    setTheme(next)
    setStoredTheme(next)
    applyTheme(next)
  }

  const beginCreateSpace = async (prefillPath?: string) => {
    let path = prefillPath ?? ''
    if (!path) {
      const picked = await pickWorkspaceFolder()
      if (!picked) return
      path = picked
    }
    const existing = spaces.find((s) => pathsLikelySame(s.path, path))
    if (existing) {
      setActiveSpaceId(existing.id)
      setView('studio')
      setShowSetup(false)
      setCreateOpen(false)
      return
    }
    const name = path.split(/[/\\]/).filter(Boolean).pop() ?? 'Space'
    setCreatePath(path)
    setCreateName(name)
    setCreateError(null)
    setCreateOpen(true)
  }

  const submitCreateSpace = async (name: string, path: string) => {
    setCreateBusy(true)
    setCreateError(null)
    try {
      const existing = spaces.find((s) => pathsLikelySame(s.path, path))
      if (existing) {
        setActiveSpaceId(existing.id)
        setCreateOpen(false)
        setView('studio')
        setShowSetup(false)
        return
      }
      const s = await api.createSpace({
        name,
        path,
        default_provider: 'mock',
        default_model: 'mock-demo',
        trust: 'untrusted',
      })
      setSpaces((prev) => {
        if (prev.some((x) => x.id === s.id)) {
          return prev.map((x) => (x.id === s.id ? s : x))
        }
        const withoutDupPath = prev.filter((x) => !pathsLikelySame(x.path, s.path))
        return [...withoutDupPath, s]
      })
      setActiveSpaceId(s.id)
      setSetupSteps(getCompletedSteps())
      setView('studio')
      setShowSetup(false)
      setCreateOpen(false)
    } catch (e) {
      setCreateError(e instanceof Error ? e.message : String(e))
    } finally {
      setCreateBusy(false)
    }
  }

  const openSetup = () => {
    setShowSetup(true)
    setView('studio')
  }

  return (
    <div className="flex h-full">
      <Sidebar
        runs={runs}
        spaces={spaces}
        activeSpaceId={activeSpaceId}
        selectedRunId={selectedRunId}
        view={view}
        theme={theme}
        onThemeCycle={cycleTheme}
        onViewChange={(v) => {
          setShowSetup(false)
          setView(v)
        }}
        onSelectRun={(id) => {
          setSelectedRunId(id)
          setShowSetup(false)
          setView('studio')
        }}
        onSelectSpace={setActiveSpaceId}
        onNewSpace={() => void beginCreateSpace()}
        onOpenSetupGuide={openSetup}
      />
      <main className="flex min-w-0 flex-1 flex-col">
        {showSetup && view === 'studio' ? (
          <SetupGuide
            completed={setupSteps}
            hasConnection={hasRealConnection}
            hasTrustedSpace={spaces.some(spaceTrusted)}
            onConnectSubscription={(id: ProviderId) => {
              setHighlightSub(id)
              setView('agents')
              setShowSetup(false)
            }}
            onConnectApiKeys={() => {
              setHighlightSub(null)
              setView('agents')
              setShowSetup(false)
            }}
            onPickWorkspace={() => void beginCreateSpace()}
            onStartChat={() => {
              setShowSetup(false)
              setView('studio')
              setFocusComposerToken((n) => n + 1)
            }}
            onSkip={() => {
              skipSetupGuide()
              setShowSetup(false)
            }}
            onDismiss={() => setShowSetup(false)}
          />
        ) : (
          <>
            {view === 'studio' && (
              <Studio
                spaces={spaces}
                activeSpaceId={activeSpaceId}
                runs={runs}
                selectedRunId={selectedRunId}
                onRunCreated={(run) => {
                  setRuns((prev) => [run, ...prev])
                  setSelectedRunId(run.id)
                }}
                onRefreshRuns={refresh}
                onCreateSpaceRequest={() => void beginCreateSpace()}
                onSpaceUpdated={(sp) => {
                  setSpaces((prev) => prev.map((s) => (s.id === sp.id ? { ...s, ...sp } : s)))
                  if (spaceTrusted(sp)) {
                    markSetupStep('workspace')
                    setSetupSteps(getCompletedSteps())
                  }
                }}
                onOpenSetupGuide={openSetup}
                focusComposerToken={focusComposerToken}
              />
            )}
            {view === 'agents' && <Agents highlightSubscription={highlightSub} />}
            {view === 'observability' && (
              <Observability runs={runs} selectedRunId={selectedRunId} />
            )}
            {view === 'guardrails' && <Guardrails />}
          </>
        )}
      </main>
      <CreateSpaceModal
        open={createOpen}
        defaultPath={createPath}
        defaultName={createName}
        busy={createBusy}
        error={createError}
        onCancel={() => setCreateOpen(false)}
        onSubmit={(name, path) => void submitCreateSpace(name, path)}
      />
    </div>
  )
}

import { useCallback, useEffect, useState } from 'react'
import { Connections } from './components/Connections'
import { CreateSpaceModal } from './components/CreateSpaceModal'
import { Guardrails } from './components/Guardrails'
import { Observability } from './components/Observability'
import { Sidebar, type NavView } from './components/Sidebar'
import { Studio } from './components/Studio'
import { api, type RunSummary, type Space } from './lib/api'
import { pickWorkspaceFolder } from './lib/native'
import { getStoredTheme, setStoredTheme, applyTheme, type ThemeMode } from './lib/theme'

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

  const refresh = useCallback(async () => {
    try {
      const [r, s] = await Promise.all([api.listRuns(), api.listSpaces()])
      setRuns(r)
      setSpaces(s)
      if (!activeSpaceId && s[0]) setActiveSpaceId(s[0].id)
    } catch {
      /* daemon offline — UI still usable */
    }
  }, [activeSpaceId])

  useEffect(() => {
    void refresh()
    const t = window.setInterval(() => void refresh(), 4000)
    return () => window.clearInterval(t)
  }, [refresh])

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
      const s = await api.createSpace({ name, path, default_provider: 'mock', default_model: 'mock-demo' })
      setSpaces((prev) => [...prev, s])
      setActiveSpaceId(s.id)
      setView('studio')
      setCreateOpen(false)
    } catch (e) {
      setCreateError(e instanceof Error ? e.message : String(e))
    } finally {
      setCreateBusy(false)
    }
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
        onViewChange={setView}
        onSelectRun={(id) => {
          setSelectedRunId(id)
          setView('studio')
        }}
        onSelectSpace={setActiveSpaceId}
        onNewSpace={() => void beginCreateSpace()}
      />
      <main className="flex min-w-0 flex-1 flex-col">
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
          />
        )}
        {view === 'connections' && <Connections />}
        {view === 'observability' && (
          <Observability runs={runs} selectedRunId={selectedRunId} />
        )}
        {view === 'guardrails' && <Guardrails />}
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
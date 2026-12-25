import { useCallback, useEffect, useState } from 'react'
import { Connections } from './components/Connections'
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

  const onNewSpace = async () => {
    const path = await pickWorkspaceFolder()
    if (!path) return
    const name = window.prompt('Space name', path.split(/[/\\]/).filter(Boolean).pop() ?? 'Space')
    if (!name) return
    try {
      const s = await api.createSpace({ name, path, default_provider: 'mock', default_model: 'mock-demo' })
      setSpaces((prev) => [...prev, s])
      setActiveSpaceId(s.id)
      setView('studio')
    } catch (e) {
      window.alert(e instanceof Error ? e.message : String(e))
    }
  }

  return (
    <div className="flex h-full">
      <Sidebar
        runs={runs}
        spaces={spaces}
        activeSpaceId={activeSpaceId}
        view={view}
        theme={theme}
        onThemeCycle={cycleTheme}
        onViewChange={setView}
        onSelectRun={(id) => {
          setSelectedRunId(id)
          setView('studio')
        }}
        onSelectSpace={setActiveSpaceId}
        onNewSpace={() => void onNewSpace()}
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
          />
        )}
        {view === 'connections' && <Connections />}
        {view === 'observability' && (
          <Observability runs={runs} selectedRunId={selectedRunId} />
        )}
        {view === 'guardrails' && <Guardrails />}
      </main>
    </div>
  )
}
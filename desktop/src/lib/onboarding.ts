const KEY = 'harnix_setup_guide'
const SKIP_KEY = 'harnix_setup_guide_skipped'

export type SetupStep = 'connect' | 'workspace' | 'chat'

export function isSetupSkipped(): boolean {
  try {
    return localStorage.getItem(SKIP_KEY) === '1'
  } catch {
    return false
  }
}

export function skipSetupGuide(): void {
  try {
    localStorage.setItem(SKIP_KEY, '1')
  } catch {
    /* ignore */
  }
}

export function getCompletedSteps(): SetupStep[] {
  try {
    const raw = localStorage.getItem(KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw) as unknown
    if (!Array.isArray(parsed)) return []
    return parsed.filter((s): s is SetupStep => s === 'connect' || s === 'workspace' || s === 'chat')
  } catch {
    return []
  }
}

export function markSetupStep(step: SetupStep): void {
  const cur = new Set(getCompletedSteps())
  cur.add(step)
  try {
    localStorage.setItem(KEY, JSON.stringify([...cur]))
  } catch {
    /* ignore */
  }
}

export function isSetupComplete(): boolean {
  if (isSetupSkipped()) return true
  const done = new Set(getCompletedSteps())
  return done.has('connect') && done.has('workspace') && done.has('chat')
}

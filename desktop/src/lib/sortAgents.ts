export const AGENT_STATUS_ORDER: Record<string, number> = {
  blocked: 0,
  working: 1,
  done: 2,
  error: 2,
  canceled: 2,
  idle: 3,
}

export function statusSortIndex(status: string): number {
  return AGENT_STATUS_ORDER[status] ?? 99
}

export function sortAgentsByStatus<T extends { status: string; updated_at?: string }>(
  runs: T[],
): T[] {
  return [...runs].sort((a, b) => {
    const diff = statusSortIndex(a.status) - statusSortIndex(b.status)
    if (diff !== 0) return diff
    const ta = a.updated_at ? Date.parse(a.updated_at) : 0
    const tb = b.updated_at ? Date.parse(b.updated_at) : 0
    return tb - ta
  })
}
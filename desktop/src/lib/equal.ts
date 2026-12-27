/** Shallow JSON equality for polling snapshots — skip setState when nothing changed. */
export function sameSnapshot(a: unknown, b: unknown): boolean {
  if (a === b) return true
  try {
    return JSON.stringify(a) === JSON.stringify(b)
  } catch {
    return false
  }
}

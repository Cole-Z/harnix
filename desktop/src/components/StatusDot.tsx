const STATUS_COLOR: Record<string, string> = {
  blocked: 'bg-amber-400',
  working: 'bg-accent animate-pulse',
  done: 'bg-accent',
  idle: 'bg-fg-muted',
  error: 'bg-red-400',
  canceled: 'bg-fg-muted',
}

export function StatusDot({ status }: { status: string }) {
  const color = STATUS_COLOR[status] ?? 'bg-fg-muted'
  return <span className={`inline-block h-2 w-2 shrink-0 rounded-full ${color}`} aria-hidden />
}

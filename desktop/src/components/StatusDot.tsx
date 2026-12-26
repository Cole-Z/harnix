const STATUS_COLOR: Record<string, string> = {
  blocked: 'bg-amber-500',
  working: 'bg-accent animate-pulse',
  done: 'bg-emerald-500',
  idle: 'bg-fg-faint',
  error: 'bg-red-500',
  canceled: 'bg-fg-faint',
}

export function StatusDot({ status }: { status: string }) {
  const color = STATUS_COLOR[status] ?? 'bg-fg-faint'
  return <span className={`inline-block h-2 w-2 shrink-0 rounded-sm ${color}`} aria-hidden />
}
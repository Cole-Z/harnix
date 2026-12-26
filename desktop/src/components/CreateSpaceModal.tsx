import { useEffect, useState } from 'react'

interface CreateSpaceModalProps {
  open: boolean
  defaultPath: string
  defaultName: string
  busy?: boolean
  error?: string | null
  onCancel: () => void
  onSubmit: (name: string, path: string) => void
}

export function CreateSpaceModal({
  open,
  defaultPath,
  defaultName,
  busy,
  error,
  onCancel,
  onSubmit,
}: CreateSpaceModalProps) {
  const [name, setName] = useState(defaultName)
  const [path, setPath] = useState(defaultPath)

  useEffect(() => {
    if (open) {
      setName(defaultName)
      setPath(defaultPath)
    }
  }, [open, defaultName, defaultPath])

  if (!open) return null

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" role="dialog">
      <div className="panel w-full max-w-md p-5 shadow-lg">
        <h3 className="text-base font-semibold text-fg">Create space</h3>
        <p className="mt-1 text-sm text-fg-muted">A space is a workspace folder the agent can use.</p>
        <div className="mt-4 space-y-3">
          <label className="block text-xs font-medium text-fg-muted">
            Name
            <input
              className="input-base mt-1"
              value={name}
              onChange={(e) => setName(e.target.value)}
              autoFocus
            />
          </label>
          <label className="block text-xs font-medium text-fg-muted">
            Path
            <input className="input-base mt-1 font-mono text-xs" value={path} onChange={(e) => setPath(e.target.value)} />
          </label>
          {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
        </div>
        <div className="mt-5 flex justify-end gap-2">
          <button type="button" className="btn-ghost" disabled={busy} onClick={onCancel}>
            Cancel
          </button>
          <button
            type="button"
            className="btn-primary"
            disabled={busy || !name.trim() || !path.trim()}
            onClick={() => onSubmit(name.trim(), path.trim())}
          >
            Create
          </button>
        </div>
      </div>
    </div>
  )
}
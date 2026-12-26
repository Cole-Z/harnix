import {
  DEFAULT_MODELS,
  PROVIDER_LABELS,
  PROVIDERS,
  SUBSCRIPTION_PROVIDERS,
  type ProviderId,
} from '../lib/api'

interface ModelSelectorProps {
  provider: ProviderId
  model: string
  onProviderChange: (p: ProviderId) => void
  onModelChange: (m: string) => void
  compact?: boolean
}

export function ModelSelector({
  provider,
  model,
  onProviderChange,
  onModelChange,
  compact,
}: ModelSelectorProps) {
  const isSub = (SUBSCRIPTION_PROVIDERS as readonly string[]).includes(provider)
  return (
    <div
      className={`inline-flex items-center gap-1 rounded-md border border-border bg-surface px-2 py-1 font-mono text-xs ${compact ? '' : 'text-sm'}`}
    >
      <select
        className="max-w-[11rem] bg-transparent text-fg-muted outline-none"
        value={provider}
        onChange={(e) => {
          const p = e.target.value as ProviderId
          onProviderChange(p)
          onModelChange(DEFAULT_MODELS[p])
        }}
        aria-label="Provider"
      >
        <optgroup label="Subscription agents">
          {PROVIDERS.filter((p) => (SUBSCRIPTION_PROVIDERS as readonly string[]).includes(p)).map(
            (p) => (
              <option key={p} value={p}>
                {PROVIDER_LABELS[p]}
              </option>
            ),
          )}
        </optgroup>
        <optgroup label="API / local">
          {PROVIDERS.filter((p) => !(SUBSCRIPTION_PROVIDERS as readonly string[]).includes(p)).map(
            (p) => (
              <option key={p} value={p}>
                {PROVIDER_LABELS[p]}
              </option>
            ),
          )}
        </optgroup>
      </select>
      {!isSub && (
        <>
          <span className="text-fg-faint">/</span>
          <input
            className="w-28 min-w-0 bg-transparent text-fg outline-none"
            value={model}
            onChange={(e) => onModelChange(e.target.value)}
            aria-label="Model"
          />
        </>
      )}
    </div>
  )
}

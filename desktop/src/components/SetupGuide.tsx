import { markSetupStep, skipSetupGuide, type SetupStep } from '../lib/onboarding'
import type { ProviderId } from '../lib/api'

interface SetupGuideProps {
  completed: SetupStep[]
  hasConnection: boolean
  hasTrustedSpace: boolean
  onConnectSubscription: (id: ProviderId) => void
  onConnectApiKeys: () => void
  onPickWorkspace: () => void
  onStartChat: () => void
  onSkip: () => void
  onDismiss: () => void
}

const STEPS: { id: SetupStep; title: string; body: string }[] = [
  {
    id: 'connect',
    title: 'Connect an agent',
    body: 'Use a subscription CLI you already pay for, or paste an API key / run Ollama.',
  },
  {
    id: 'workspace',
    title: 'Choose & trust a workspace',
    body: 'Pick a project folder (Space) and confirm whether the agent may edit files.',
  },
  {
    id: 'chat',
    title: 'Start your first chat',
    body: 'Open a chat tab, write a message, and press Enter to send.',
  },
]

export function SetupGuide({
  completed,
  hasConnection,
  hasTrustedSpace,
  onConnectSubscription,
  onConnectApiKeys,
  onPickWorkspace,
  onStartChat,
  onSkip,
  onDismiss,
}: SetupGuideProps) {
  const done = new Set(completed)
  if (hasConnection) done.add('connect')
  if (hasTrustedSpace) done.add('workspace')

  const active: SetupStep = !done.has('connect')
    ? 'connect'
    : !done.has('workspace')
      ? 'workspace'
      : 'chat'

  return (
    <div className="flex h-full min-h-0 flex-col overflow-y-auto p-6">
      <div className="mx-auto w-full max-w-2xl">
        <div className="mb-6 flex items-start justify-between gap-4">
          <div>
            <h2 className="text-xl font-semibold tracking-tight text-fg">Welcome to Harnix</h2>
            <p className="mt-1 text-sm text-fg-muted">
              Three quick steps to get Mission Control ready — no API key required if you use a
              subscription CLI.
            </p>
          </div>
          <button
            type="button"
            className="btn-ghost shrink-0 text-xs"
            onClick={() => {
              skipSetupGuide()
              onSkip()
            }}
          >
            Skip for now
          </button>
        </div>

        <ol className="space-y-4">
          {STEPS.map((step, i) => {
            const isDone = done.has(step.id)
            const isActive = active === step.id
            return (
              <li
                key={step.id}
                className={`rounded-lg border px-4 py-4 transition-colors ${
                  isActive
                    ? 'border-accent/50 bg-accent-muted/40'
                    : isDone
                      ? 'border-border bg-surface-raised opacity-80'
                      : 'border-border bg-surface-raised'
                }`}
              >
                <div className="flex items-center gap-3">
                  <span
                    className={`flex h-7 w-7 items-center justify-center rounded-full font-mono text-xs ${
                      isDone
                        ? 'bg-accent text-white'
                        : isActive
                          ? 'bg-accent-muted text-accent ring-1 ring-accent/40'
                          : 'bg-surface-overlay text-fg-faint'
                    }`}
                  >
                    {isDone ? '✓' : i + 1}
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="font-medium text-fg">{step.title}</p>
                    <p className="text-sm text-fg-muted">{step.body}</p>
                  </div>
                </div>

                {isActive && step.id === 'connect' && (
                  <div className="mt-4 space-y-3 pl-10">
                    <p className="text-[10px] font-semibold uppercase tracking-wider text-fg-faint">
                      Recommended · Use your existing subscription
                    </p>
                    <div className="grid gap-2 sm:grid-cols-2">
                      {(
                        [
                          ['claude', 'Claude Code'],
                          ['codex', 'Codex / ChatGPT'],
                          ['gemini', 'Gemini CLI'],
                          ['opencode', 'OpenCode'],
                        ] as const
                      ).map(([id, label]) => (
                        <button
                          key={id}
                          type="button"
                          className="btn-ghost justify-start text-left text-xs"
                          onClick={() => {
                            markSetupStep('connect')
                            onConnectSubscription(id)
                          }}
                        >
                          {label}
                        </button>
                      ))}
                    </div>
                    <button
                      type="button"
                      className="btn-ghost text-xs"
                      onClick={() => {
                        markSetupStep('connect')
                        onConnectApiKeys()
                      }}
                    >
                      Open Agents · API key / Ollama →
                    </button>
                  </div>
                )}

                {isActive && step.id === 'workspace' && (
                  <div className="mt-4 pl-10">
                    <button
                      type="button"
                      className="btn-primary text-xs"
                      onClick={() => {
                        markSetupStep('workspace')
                        onPickWorkspace()
                      }}
                    >
                      Choose folder
                    </button>
                  </div>
                )}

                {isActive && step.id === 'chat' && (
                  <div className="mt-4 pl-10">
                    <button
                      type="button"
                      className="btn-primary text-xs"
                      onClick={() => {
                        markSetupStep('chat')
                        onDismiss()
                        onStartChat()
                      }}
                    >
                      Open chat
                    </button>
                  </div>
                )}
              </li>
            )
          })}
        </ol>
      </div>
    </div>
  )
}

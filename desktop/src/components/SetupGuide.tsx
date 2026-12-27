import { markSetupStep, skipSetupGuide, type SetupStep } from '../lib/onboarding'
import type { ProviderId } from '../lib/api'
import { IconCheck } from './icons'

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
    body: 'Use a subscription CLI you already pay for, or paste an API key.',
  },
  {
    id: 'workspace',
    title: 'Choose & trust a Space',
    body: 'Pick a project folder and confirm whether the agent may edit files.',
  },
  {
    id: 'chat',
    title: 'Chat & run',
    body: 'Open Chat, write a message, and press Enter to send.',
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
    <div className="flex h-full min-h-0 flex-col overflow-y-auto p-8">
      <div className="mx-auto w-full max-w-2xl">
        <div className="mb-8 flex items-start justify-between gap-4">
          <div>
            <p className="text-xs font-semibold uppercase tracking-wider text-accent">Welcome</p>
            <h2 className="mt-1 text-2xl font-semibold tracking-tight text-fg">Get Harnix ready in three steps</h2>
            <p className="mt-2 text-sm text-fg-muted">
              Connect an agent, trust a Space, then chat. You can skip and finish this later.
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

        <ol className="space-y-3">
          {STEPS.map((step, i) => {
            const isDone = done.has(step.id)
            const isActive = active === step.id
            return (
              <li
                key={step.id}
                className={`rounded-xl border px-4 py-4 transition-colors duration-200 ${
                  isActive
                    ? 'border-accent/50 bg-accent-muted'
                    : 'border-border bg-surface-raised'
                }`}
              >
                <div className="flex items-center gap-3">
                  <span
                    className={`flex h-8 w-8 items-center justify-center rounded-full font-mono text-xs ${
                      isDone
                        ? 'bg-accent text-[var(--accent-fg)]'
                        : isActive
                          ? 'bg-accent-muted text-accent ring-1 ring-accent/40'
                          : 'bg-surface-overlay text-fg-muted'
                    }`}
                  >
                    {isDone ? <IconCheck /> : i + 1}
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="font-medium text-fg">{step.title}</p>
                    <p className="text-sm text-fg-muted">{step.body}</p>
                  </div>
                </div>

                {isActive && step.id === 'connect' && (
                  <div className="mt-4 space-y-3 pl-11">
                    <p className="text-[11px] font-semibold uppercase tracking-wider text-fg-muted">
                      Recommended · use your existing subscription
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
                      Open Agents for API keys
                    </button>
                  </div>
                )}

                {isActive && step.id === 'workspace' && (
                  <div className="mt-4 pl-11">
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
                  <div className="mt-4 pl-11">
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

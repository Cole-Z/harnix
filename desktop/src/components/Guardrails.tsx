import { useEffect, useState } from 'react'
import { api, type PolicyView } from '../lib/api'

const TOOLS = ['shell', 'read', 'patch', 'search', 'mcp', 'network']

type Mode = 'allow' | 'ask' | 'deny'

export function Guardrails() {
  const [policy, setPolicy] = useState<PolicyView>({ allow: [], ask: [], deny: [] })
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    api.getPolicy().then(setPolicy).catch(console.error)
  }, [])

  const modeFor = (tool: string): Mode => {
    if (policy.allow.includes(tool)) return 'allow'
    if (policy.deny.includes(tool)) return 'deny'
    return 'ask'
  }

  const setMode = (tool: string, mode: Mode) => {
    setPolicy((prev) => {
      const allow = prev.allow.filter((t) => t !== tool)
      const ask = prev.ask.filter((t) => t !== tool)
      const deny = prev.deny.filter((t) => t !== tool)
      if (mode === 'allow') allow.push(tool)
      if (mode === 'ask') ask.push(tool)
      if (mode === 'deny') deny.push(tool)
      return { allow, ask, deny }
    })
  }

  const save = async () => {
    setSaving(true)
    try {
      const next = await api.putPolicy(policy)
      setPolicy(next)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="h-full overflow-y-auto p-6">
      <GuardrailsHeader />
      <div className="panel mt-6 overflow-hidden">
        <table className="w-full text-left text-sm">
          <thead>
            <tr className="border-b border-border text-xs text-fg-faint">
              <th className="px-4 py-3 font-medium">Tool</th>
              <th className="px-4 py-3 font-medium">Allow</th>
              <th className="px-4 py-3 font-medium">Ask</th>
              <th className="px-4 py-3 font-medium">Deny</th>
            </tr>
          </thead>
          <tbody>
            {TOOLS.map((tool) => {
              const mode = modeFor(tool)
              return (
                <tr key={tool} className="border-b border-border last:border-0">
                  <td className="px-4 py-3 font-mono text-fg">{tool}</td>
                  {(['allow', 'ask', 'deny'] as const).map((m) => (
                    <td key={m} className="px-4 py-3">
                      <input
                        type="radio"
                        name={`policy-${tool}`}
                        checked={mode === m}
                        onChange={() => setMode(tool, m)}
                        className="accent-accent"
                        aria-label={`${tool} ${m}`}
                      />
                    </td>
                  ))}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <button type="button" className="btn-primary mt-4" disabled={saving} onClick={save}>
        Save policy
      </button>
    </div>
  )
}

function GuardrailsHeader() {
  return (
    <>
      <h2 className="text-lg font-semibold tracking-tight">Guardrails</h2>
      <p className="mt-1 max-w-xl text-sm text-fg-muted">
        Control which tools run automatically, require approval, or are blocked for this daemon.
      </p>
    </>
  )
}
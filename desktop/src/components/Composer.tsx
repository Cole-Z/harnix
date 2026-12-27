import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react'
import { IconMic, IconSend, IconStop } from './icons'

interface ComposerProps {
  sessionKey: string
  value: string
  disabled?: boolean
  submitting?: boolean
  canCancel?: boolean
  canceling?: boolean
  recording?: boolean
  placeholder?: string
  focusToken?: number
  onChange: (value: string) => void
  onSend: () => void
  onCancel?: () => void
  onToggleMic?: () => void
}

/**
 * Chat composer that owns the live textarea value.
 * Parent polling / session snapshots must not be able to wipe in-progress typing:
 * we ignore lagging parent echoes of our own keystrokes. Independent parent
 * updates (send-clear, mock demo, voice transcript, session restore) still apply.
 */
export function Composer({
  sessionKey,
  value,
  disabled,
  submitting,
  canCancel,
  canceling,
  recording,
  placeholder = 'Message your agent…',
  focusToken,
  onChange,
  onSend,
  onCancel,
  onToggleMic,
}: ComposerProps) {
  const [inner, setInner] = useState(value)
  const innerRef = useRef(value)
  const sessionRef = useRef(sessionKey)
  const prevValueRef = useRef(value)
  const emittedRef = useRef(value)
  const textareaRef = useRef<HTMLTextAreaElement | null>(null)
  const mountId = useId()

  const replaceInner = (next: string) => {
    innerRef.current = next
    setInner(next)
  }

  useEffect(() => {
    if (sessionRef.current !== sessionKey) {
      sessionRef.current = sessionKey
      prevValueRef.current = value
      emittedRef.current = value
      replaceInner(value)
      return
    }

    if (value === emittedRef.current) {
      prevValueRef.current = value
      return
    }

    const local = innerRef.current
    const parentCleared = value === '' && prevValueRef.current !== ''
    const parentIsLaggingEcho = local.startsWith(value) && local.length > value.length
    if (parentCleared || (value !== '' && !parentIsLaggingEcho)) {
      emittedRef.current = value
      replaceInner(value)
    }
    prevValueRef.current = value
  }, [sessionKey, value])

  useEffect(() => {
    if (focusToken) textareaRef.current?.focus()
  }, [focusToken])

  const emit = (next: string) => {
    emittedRef.current = next
    replaceInner(next)
    onChange(next)
  }

  const handleKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key !== 'Enter') return
    if (e.nativeEvent.isComposing || e.keyCode === 229) return
    if (e.shiftKey) return
    e.preventDefault()
    if (!disabled && inner.trim() && !submitting && !canCancel) onSend()
  }

  return (
    <div className="composer-shell" data-testid="composer" data-mount-id={mountId}>
      <label className="sr-only" htmlFor="harnix-composer">
        Message
      </label>
      <textarea
        id="harnix-composer"
        ref={textareaRef}
        data-testid="composer-input"
        className="composer-input"
        placeholder={placeholder}
        value={inner}
        disabled={disabled}
        rows={3}
        onChange={(e) => emit(e.target.value)}
        onKeyDown={handleKeyDown}
      />
      <div className="composer-actions">
        <p className="composer-hint">Enter to send · Shift+Enter for a new line</p>
        <div className="flex items-center gap-2">
          {canCancel && (
            <button
              type="button"
              className="btn-ghost text-xs text-red-300"
              disabled={canceling}
              onClick={onCancel}
            >
              <IconStop />
              Stop
            </button>
          )}
          {onToggleMic && (
            <button
              type="button"
              className={`btn-ghost text-xs ${recording ? 'border-accent text-accent' : ''}`}
              onClick={onToggleMic}
              aria-pressed={recording}
              aria-label={recording ? 'Stop voice input' : 'Start voice input'}
            >
              <IconMic />
              {recording ? 'Stop' : 'Voice'}
            </button>
          )}
          <button
            type="button"
            className="btn-primary text-xs"
            disabled={disabled || submitting || !inner.trim() || !!canCancel}
            onClick={onSend}
          >
            <IconSend />
            Send
          </button>
        </div>
      </div>
    </div>
  )
}

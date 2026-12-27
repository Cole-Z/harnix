import { fireEvent, render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { Composer } from './Composer'

describe('Composer', () => {
  it('does not remount or drop text when parent rerenders with the same session', () => {
    const onChange = vi.fn()
    const { getByTestId, rerender } = render(
      <Composer sessionKey="s1" value="" onChange={onChange} onSend={vi.fn()} />,
    )
    const input = getByTestId('composer-input') as HTMLTextAreaElement
    const mountId = getByTestId('composer').getAttribute('data-mount-id')
    fireEvent.change(input, { target: { value: 'hello world' } })
    rerender(<Composer sessionKey="s1" value="hello world" onChange={onChange} onSend={vi.fn()} />)
    expect((getByTestId('composer-input') as HTMLTextAreaElement).value).toBe('hello world')
    expect(getByTestId('composer').getAttribute('data-mount-id')).toBe(mountId)
  })

  it('applies parent-driven fills such as mock demo or voice text', () => {
    const onChange = vi.fn()
    const { getByTestId, rerender } = render(
      <Composer sessionKey="s1" value="" onChange={onChange} onSend={vi.fn()} />,
    )
    rerender(
      <Composer
        sessionKey="s1"
        value="Summarize what Harnix Mission Control does in two sentences."
        onChange={onChange}
        onSend={vi.fn()}
      />,
    )
    expect((getByTestId('composer-input') as HTMLTextAreaElement).value).toBe(
      'Summarize what Harnix Mission Control does in two sentences.',
    )
  })

  it('does not clobber in-progress typing with a lagging parent echo', () => {
    const onChange = vi.fn()
    const { getByTestId, rerender } = render(
      <Composer sessionKey="s1" value="" onChange={onChange} onSend={vi.fn()} />,
    )
    const input = getByTestId('composer-input') as HTMLTextAreaElement
    fireEvent.change(input, { target: { value: 'hello world' } })
    rerender(<Composer sessionKey="s1" value="hello" onChange={onChange} onSend={vi.fn()} />)
    expect((getByTestId('composer-input') as HTMLTextAreaElement).value).toBe('hello world')
  })

  it('sends on Enter and keeps Shift+Enter as newline', () => {
    const onSend = vi.fn()
    const { getByTestId } = render(
      <Composer sessionKey="s1" value="hi" onChange={vi.fn()} onSend={onSend} />,
    )
    const input = getByTestId('composer-input')
    fireEvent.keyDown(input, { key: 'Enter', shiftKey: true })
    expect(onSend).not.toHaveBeenCalled()
    fireEvent.keyDown(input, { key: 'Enter', shiftKey: false })
    expect(onSend).toHaveBeenCalled()
  })
})

import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ToolCard } from './ToolCard'

describe('ToolCard', () => {
  it('shows arguments and output_preview fields', () => {
    render(
      <ToolCard
        name="read"
        args={{ path: '/workspace/README.md' }}
        output="file contents…"
        status="done"
      />,
    )
    expect(screen.getByText('read')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button'))
    expect(screen.getByText(/README.md/)).toBeInTheDocument()
    expect(screen.getByText(/file contents/)).toBeInTheDocument()
    expect(screen.getByText('Done')).toBeInTheDocument()
  })
})
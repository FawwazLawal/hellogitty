import { describe, expect, it } from 'vitest'
import { useReducer } from 'react'
import { fireEvent, render, screen } from '@testing-library/react'
import { FoldAllButton } from './FoldAllButton'
import { KNOWN_PANELS, defaultLayout, type LayoutState } from './schema'
import { reduce } from './reducer'

function Harness({ start }: { start: LayoutState }) {
  const [state, dispatch] = useReducer(reduce, start)
  return <><FoldAllButton state={state} dispatch={dispatch} /><output>{state.folded.length}</output></>
}

describe('Collapse all, beside Layout', () => {
  it('collapses every panel, then offers to expand them, and names the key for each', () => {
    render(<Harness start={defaultLayout()} />)
    const button = screen.getByRole('button', { name: 'Collapse all' })
    expect(button.title).toBe('Collapse all panels (c)')
    fireEvent.click(button)
    expect(screen.getByRole('status').textContent).toBe(String(KNOWN_PANELS.length))
    expect(button.textContent).toBe('Expand all')
    expect(button.title).toBe('Expand all panels (e)')
    fireEvent.click(button)
    expect(screen.getByRole('status').textContent).toBe('0')
  })

  it('is not there when every panel is hidden: it would do nothing', () => {
    render(<Harness start={{ ...defaultLayout(), hidden: [...KNOWN_PANELS] }} />)
    expect(screen.queryByRole('button')).toBeNull()
  })
})

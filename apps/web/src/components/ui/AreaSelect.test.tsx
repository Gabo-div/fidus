import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { AreaSelect } from './AreaSelect'

function Harness({ initial = '', onChange = () => {} }: { initial?: string; onChange?: (v: string) => void }) {
  const [value, setValue] = useState(initial)
  return (
    <AreaSelect
      label="Area"
      value={value}
      areas={['personal', 'trabajo', 'universidad']}
      onChange={(v) => {
        setValue(v)
        onChange(v)
      }}
    />
  )
}

describe('AreaSelect', () => {
  it('lists the existing areas and picks one', async () => {
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    await userEvent.click(screen.getByRole('combobox', { name: 'Area' }))
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['No area', 'personal', 'trabajo', 'universidad'])
    await userEvent.click(screen.getByRole('option', { name: 'trabajo' }))
    expect(onChange).toHaveBeenCalledWith('trabajo')
    expect(screen.getByRole('combobox', { name: 'Area' })).toHaveValue('trabajo')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
  })

  it('filters while typing and creates a new area with Enter', async () => {
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    const input = screen.getByRole('combobox', { name: 'Area' })
    await userEvent.type(input, 'sal')
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['Create “sal”'])
    await userEvent.type(input, 'ud{Enter}')
    expect(onChange).toHaveBeenCalledWith('salud')
    expect(input).toHaveValue('salud')
  })

  it('does not offer to create an area that already exists', async () => {
    render(<Harness />)
    await userEvent.type(screen.getByRole('combobox', { name: 'Area' }), 'Personal')
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['personal'])
  })

  it('moves with the arrows and can clear the area', async () => {
    const onChange = vi.fn()
    render(<Harness initial="personal" onChange={onChange} />)
    const input = screen.getByRole('combobox', { name: 'Area' })
    input.focus()
    await userEvent.keyboard('{ArrowDown}')
    await userEvent.keyboard('{Home}{Enter}')
    expect(onChange).toHaveBeenCalledWith('')
    expect(input).toHaveValue('')
  })

  it('Escape and leaving the field keep the chosen area', async () => {
    const onChange = vi.fn()
    render(
      <>
        <Harness initial="trabajo" onChange={onChange} />
        <button type="button">after</button>
      </>,
    )
    const input = screen.getByRole('combobox', { name: 'Area' })
    await userEvent.clear(input)
    await userEvent.type(input, 'xyz{Escape}')
    expect(input).toHaveValue('trabajo')
    await userEvent.type(input, 'abc')
    await userEvent.click(screen.getByRole('button', { name: 'after' }))
    expect(input).toHaveValue('trabajo')
    expect(onChange).not.toHaveBeenCalled()
  })
})

describe('AreaSelect in a dialog', () => {
  it('opens its list outside the field so a dialog cannot clip it', async () => {
    const onChange = vi.fn()
    render(
      <div data-testid="body" style={{ overflow: 'auto' }}>
        <Harness onChange={onChange} />
      </div>,
    )
    await userEvent.click(screen.getByRole('combobox', { name: 'Area' }))
    const list = screen.getByRole('listbox')
    expect(screen.getByTestId('body').contains(list)).toBe(false)
    expect(list.style.position).toBe('fixed')
    await userEvent.click(screen.getByRole('option', { name: /trabajo/ }))
    expect(onChange).toHaveBeenCalledWith('trabajo')
  })
})

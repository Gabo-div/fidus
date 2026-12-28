import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { Dialog } from './Dialog'
import { OtpInput } from './OtpInput'
import { Select } from './Select'
import { Switch } from './Switch'

function Otp({ onChange = () => {} }: { onChange?: (v: string) => void }) {
  const [value, setValue] = useState('')
  return (
    <OtpInput
      value={value}
      onChange={(v) => {
        setValue(v)
        onChange(v)
      }}
    />
  )
}

describe('OtpInput', () => {
  it('moves to the next box while typing and keeps only digits', async () => {
    const onChange = vi.fn()
    render(<Otp onChange={onChange} />)
    await userEvent.click(screen.getByLabelText('Digit 1'))
    await userEvent.keyboard('4a81')
    expect(onChange).toHaveBeenLastCalledWith('481')
    expect(screen.getByLabelText('Digit 4')).toHaveFocus()
  })

  it('spreads a pasted code over the boxes', async () => {
    const onChange = vi.fn()
    render(<Otp onChange={onChange} />)
    await userEvent.click(screen.getByLabelText('Digit 1'))
    await userEvent.paste('123 456')
    expect(onChange).toHaveBeenLastCalledWith('123456')
    expect(screen.getByLabelText('Digit 6')).toHaveValue('6')
  })

  it('goes back with backspace on an empty box', async () => {
    const onChange = vi.fn()
    render(<Otp onChange={onChange} />)
    await userEvent.click(screen.getByLabelText('Digit 1'))
    await userEvent.keyboard('12{Backspace}{Backspace}')
    expect(onChange).toHaveBeenLastCalledWith('1')
    expect(screen.getByLabelText('Digit 2')).toHaveFocus()
  })

  it('lets password managers fill the first box', () => {
    render(<Otp />)
    expect(screen.getByLabelText('Digit 1')).toHaveAttribute('autocomplete', 'one-time-code')
    expect(screen.getByLabelText('Digit 1')).toHaveAttribute('inputmode', 'numeric')
  })
})

describe('Select', () => {
  const options = [
    { value: 'none', label: 'No agent' },
    { value: '1', label: 'Claude' },
    { value: '2', label: 'OpenRouter' },
  ]

  it('opens, moves with the keyboard and picks an option', async () => {
    const onChange = vi.fn()
    render(<Select label="Agent" value="none" options={options} onChange={onChange} />)
    const trigger = screen.getByRole('combobox', { name: 'Agent' })
    expect(trigger).toHaveTextContent('No agent')
    trigger.focus()
    await userEvent.keyboard('{ArrowDown}')
    expect(screen.getByRole('listbox')).toBeInTheDocument()
    await userEvent.keyboard('{ArrowDown}{ArrowDown}{Enter}')
    expect(onChange).toHaveBeenCalledWith('2')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
    expect(trigger).toHaveFocus()
  })

  it('closes with Escape without changing anything', async () => {
    const onChange = vi.fn()
    render(<Select label="Agent" value="1" options={options} onChange={onChange} />)
    await userEvent.click(screen.getByRole('combobox', { name: 'Agent' }))
    expect(screen.getByRole('option', { name: 'Claude' })).toHaveAttribute('aria-selected', 'true')
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
    expect(onChange).not.toHaveBeenCalled()
  })

  it('picks with the mouse', async () => {
    const onChange = vi.fn()
    render(<Select label="Agent" value="1" options={options} onChange={onChange} />)
    await userEvent.click(screen.getByRole('combobox', { name: 'Agent' }))
    await userEvent.click(screen.getByRole('option', { name: 'OpenRouter' }))
    expect(onChange).toHaveBeenCalledWith('2')
  })
})

describe('Select inside a Dialog', () => {
  const options = [
    { value: 'all', label: 'Every agent' },
    { value: '1', label: 'Only Claude' },
  ]

  function Harness({ onChange = () => {}, onClose = () => {} }: { onChange?: (v: string) => void; onClose?: () => void }) {
    const [value, setValue] = useState('all')
    return (
      <Dialog open onClose={onClose} title="New mode">
        <Select
          label="Tell"
          value={value}
          options={options}
          onChange={(v) => {
            setValue(v)
            onChange(v)
          }}
        />
      </Dialog>
    )
  }

  it('opens its list outside the scrolling body so the dialog cannot clip it', async () => {
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    await userEvent.click(screen.getByRole('combobox', { name: 'Tell' }))
    const list = screen.getByRole('listbox')
    expect(screen.getByRole('dialog').contains(list)).toBe(false)
    expect(list.style.position).toBe('fixed')
    await userEvent.click(screen.getByRole('option', { name: 'Only Claude' }))
    expect(onChange).toHaveBeenCalledWith('1')
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('closes only the list with Escape', async () => {
    const onClose = vi.fn()
    render(<Harness onClose={onClose} />)
    await userEvent.click(screen.getByRole('combobox', { name: 'Tell' }))
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
    expect(onClose).not.toHaveBeenCalled()
  })
})

describe('Dialog', () => {
  it('keeps Tab inside while nothing in it can take focus', async () => {
    render(
      <>
        <button type="button">Behind</button>
        <Dialog open title="Waiting">
          <button type="button" disabled>
            Confirm
          </button>
        </Dialog>
      </>,
    )
    await userEvent.tab()
    await userEvent.tab({ shift: true })
    expect(screen.getByRole('button', { name: 'Behind' })).not.toHaveFocus()
    expect(screen.getByRole('dialog')).toContainElement(document.activeElement as HTMLElement)
  })

  function Harness() {
    const [open, setOpen] = useState(false)
    return (
      <>
        <button type="button" onClick={() => setOpen(true)}>
          Open
        </button>
        <Dialog open={open} onClose={() => setOpen(false)} title="New task" description="It goes to To do.">
          <input aria-label="Title" />
          <button type="button">Create</button>
        </Dialog>
      </>
    )
  }

  it('focuses inside, traps Tab, closes with Escape and returns focus', async () => {
    render(<Harness />)
    const opener = screen.getByRole('button', { name: 'Open' })
    await userEvent.click(opener)
    const dialog = screen.getByRole('dialog', { name: 'New task' })
    expect(dialog).toHaveAttribute('aria-modal', 'true')
    expect(dialog).toHaveAccessibleDescription('It goes to To do.')
    expect(screen.getByLabelText('Title')).toHaveFocus()
    await userEvent.tab()
    await userEvent.tab()
    await userEvent.tab()
    expect(dialog.contains(document.activeElement)).toBe(true)
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(opener).toHaveFocus()
  })

  it('closes from its close button', async () => {
    render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'Open' }))
    await userEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})

describe('Switch', () => {
  it('toggles and can be disabled', async () => {
    const onChange = vi.fn()
    const { rerender } = render(<Switch label="On" checked={false} onChange={onChange} />)
    await userEvent.click(screen.getByRole('switch', { name: 'On' }))
    expect(onChange).toHaveBeenCalledWith(true)
    rerender(<Switch label="On" checked={false} onChange={onChange} disabled />)
    expect(screen.getByRole('switch', { name: 'On' })).toBeDisabled()
  })
})

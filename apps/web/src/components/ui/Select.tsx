import { ChevronDown, Check } from 'lucide-react'
import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { place } from './floating'
import { cn } from '@/lib/utils'

export type SelectOption = { value: string; label: string; icon?: ReactNode; hint?: string }

type Props = {
  value: string
  options: SelectOption[]
  onChange: (value: string) => void
  label: string
  id?: string
  placeholder?: string
  disabled?: boolean
  className?: string
}

// Select is a button plus a listbox, following the WAI-ARIA select-only combobox pattern.
export function Select({ value, options, onChange, label, id, placeholder = 'Choose…', disabled, className }: Props) {
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  const root = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const list = useRef<HTMLUListElement>(null)
  const [position, setPosition] = useState<CSSProperties>({ position: 'fixed' })
  const listId = useId()
  const current = options.find((o) => o.value === value)

  useEffect(() => {
    if (!open) return
    const onDown = (e: PointerEvent) => {
      const target = e.target as Node
      if (!root.current?.contains(target) && !list.current?.contains(target)) setOpen(false)
    }
    document.addEventListener('pointerdown', onDown)
    return () => document.removeEventListener('pointerdown', onDown)
  }, [open])

  useLayoutEffect(() => {
    if (!open || !trigger.current) return
    const button = trigger.current
    const follow = () => setPosition(place(button))
    follow()
    window.addEventListener('resize', follow)
    window.addEventListener('scroll', follow, true)
    return () => {
      window.removeEventListener('resize', follow)
      window.removeEventListener('scroll', follow, true)
    }
  }, [open])

  function show() {
    setActive(
      Math.max(
        0,
        options.findIndex((o) => o.value === value),
      ),
    )
    setOpen(true)
  }

  function pick(i: number) {
    const option = options[i]
    setOpen(false)
    trigger.current?.focus()
    if (option && option.value !== value) onChange(option.value)
  }

  function onKeyDown(e: KeyboardEvent) {
    if (!open) {
      if (['ArrowDown', 'ArrowUp', 'Enter', ' '].includes(e.key)) {
        e.preventDefault()
        show()
      }
      return
    }
    const last = options.length - 1
    const moves: Record<string, () => void> = {
      ArrowDown: () => setActive((i) => Math.min(last, i + 1)),
      ArrowUp: () => setActive((i) => Math.max(0, i - 1)),
      Home: () => setActive(0),
      End: () => setActive(last),
      Enter: () => pick(active),
      ' ': () => pick(active),
      Escape: () => {
        e.stopPropagation()
        setOpen(false)
      },
      Tab: () => setOpen(false),
    }
    const move = moves[e.key]
    if (move) {
      if (e.key !== 'Tab') e.preventDefault()
      move()
    }
  }

  return (
    <div ref={root} className={cn('relative min-w-0', className)}>
      <button
        ref={trigger}
        id={id}
        type="button"
        role="combobox"
        aria-label={label}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        aria-activedescendant={open ? `${listId}-${active}` : undefined}
        disabled={disabled}
        onClick={() => (open ? setOpen(false) : show())}
        onKeyDown={onKeyDown}
        className={cn(
          'flex h-10.5 w-full items-center justify-between gap-2.5 rounded-xl border border-line-2 bg-[#121212] px-3.5 text-left text-sm text-ink',
          'hover:border-[#383838] disabled:opacity-50',
          open && 'border-ink-3',
        )}
      >
        <span className="flex min-w-0 items-center gap-2.5 truncate">
          {current?.icon && (
            <span aria-hidden className="flex">
              {current.icon}
            </span>
          )}
          <span className={cn('truncate', !current && 'text-faint')}>{current?.label ?? placeholder}</span>
        </span>
        <ChevronDown aria-hidden className="size-4 text-muted" />
      </button>
      {open &&
        createPortal(
          <ul
            ref={list}
            id={listId}
            role="listbox"
            aria-label={label}
            style={position}
            className="z-[70] overflow-auto rounded-2xl border border-[#2E2E2E] bg-raised p-1.5 shadow-[0_20px_48px_rgba(0,0,0,0.6)]"
          >
            {options.map((o, i) => (
              <li
                key={o.value}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={o.value === value}
                onPointerDown={(e) => e.preventDefault()}
                onClick={() => pick(i)}
                onMouseEnter={() => setActive(i)}
                className={cn(
                  'flex min-h-9 cursor-pointer items-center gap-2.5 rounded-lg px-2.5 text-[13.5px] text-ink-2',
                  i === active && 'bg-hover text-ink',
                )}
              >
                {o.icon && (
                  <span aria-hidden className="flex">
                    {o.icon}
                  </span>
                )}
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate">{o.label}</span>
                  {o.hint && <span className="truncate text-xs text-muted">{o.hint}</span>}
                </span>
                {o.value === value && <Check aria-hidden className="size-4" />}
              </li>
            ))}
          </ul>,
          document.body,
        )}
    </div>
  )
}

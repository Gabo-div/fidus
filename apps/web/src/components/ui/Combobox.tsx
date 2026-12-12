import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { cn } from '@/lib/utils'
import { place } from './floating'
import { Input } from './Input'

export type ComboboxOption = { value: string; label: string }

type Props = {
  id?: string
  label: string
  value: string
  options: ComboboxOption[]
  onChange: (value: string) => void
  placeholder?: string
  required?: boolean
  maxLength?: number
  className?: string
}

const LIMIT = 80

// Combobox is a text field with a filtered list of suggestions (WAI-ARIA combobox with list autocomplete).
// Anything typed is a valid value; the list only helps to find one.
export function Combobox({ id, label, value, options, onChange, placeholder, required, maxLength, className }: Props) {
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLUListElement>(null)
  const [position, setPosition] = useState<CSSProperties>({ position: 'fixed' })
  const listId = useId()

  const q = value.trim().toLowerCase()
  const exact = options.some((o) => o.value === value)
  const matches = exact || !q ? options : options.filter((o) => o.value.toLowerCase().includes(q) || o.label.toLowerCase().includes(q))
  const shown = matches.slice(0, LIMIT)
  const visible = open && shown.length > 0

  useEffect(() => {
    if (!open) return
    const onDown = (e: PointerEvent) => {
      const target = e.target as Node
      if (!input.current?.contains(target) && !list.current?.contains(target)) setOpen(false)
    }
    document.addEventListener('pointerdown', onDown)
    return () => document.removeEventListener('pointerdown', onDown)
  }, [open])

  useLayoutEffect(() => {
    if (!visible || !input.current) return
    const anchor = input.current
    const follow = () => setPosition(place(anchor))
    follow()
    window.addEventListener('resize', follow)
    window.addEventListener('scroll', follow, true)
    return () => {
      window.removeEventListener('resize', follow)
      window.removeEventListener('scroll', follow, true)
    }
  }, [visible])

  function pick(option: ComboboxOption) {
    onChange(option.value)
    setOpen(false)
    input.current?.focus()
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!open) {
        setOpen(true)
        setActive(0)
        return
      }
      const last = shown.length - 1
      setActive((i) => (e.key === 'ArrowDown' ? Math.min(last, i + 1) : Math.max(0, i - 1)))
    } else if (e.key === 'Enter' && visible && shown[active]) {
      e.preventDefault()
      pick(shown[active])
    } else if (e.key === 'Escape' && visible) {
      e.stopPropagation()
      setOpen(false)
    }
  }

  return (
    <>
      <Input
        ref={input}
        id={id}
        role="combobox"
        aria-label={label}
        aria-expanded={visible}
        aria-controls={visible ? listId : undefined}
        aria-autocomplete="list"
        aria-activedescendant={visible && shown[active] ? `${listId}-${active}` : undefined}
        autoComplete="off"
        spellCheck={false}
        required={required}
        maxLength={maxLength}
        value={value}
        placeholder={placeholder}
        onChange={(e) => {
          onChange(e.target.value)
          setActive(0)
          setOpen(true)
        }}
        onFocus={() => setOpen(true)}
        onKeyDown={onKeyDown}
        className={className}
      />
      {visible &&
        createPortal(
          <ul
            ref={list}
            id={listId}
            role="listbox"
            aria-label={label}
            style={position}
            className="z-[70] overflow-auto rounded-2xl border border-[#2E2E2E] bg-raised p-1.5 shadow-[0_20px_48px_rgba(0,0,0,0.6)]"
          >
            {shown.map((o, i) => (
              <li
                key={o.value}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={o.value === value}
                onPointerDown={(e) => e.preventDefault()}
                onClick={() => pick(o)}
                onMouseEnter={() => setActive(i)}
                className={cn('flex min-h-9 cursor-pointer flex-col justify-center rounded-lg px-2.5 py-1', i === active && 'bg-hover')}
              >
                <span className="truncate font-mono text-[12.5px] text-ink">{o.value}</span>
                {o.label !== o.value && <span className="truncate text-xs text-muted">{o.label}</span>}
              </li>
            ))}
            {matches.length > shown.length && (
              <li aria-hidden className="px-2.5 py-1.5 text-xs text-muted">
                {matches.length - shown.length} more; keep typing to narrow them down.
              </li>
            )}
          </ul>,
          document.body,
        )}
    </>
  )
}

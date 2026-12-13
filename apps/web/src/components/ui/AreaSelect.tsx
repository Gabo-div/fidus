import { Check, ChevronDown, Plus } from 'lucide-react'
import { useId, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { areaColor } from '@/lib/areas'
import { cn } from '@/lib/utils'
import { place } from './floating'

type Props = { value: string; areas: string[]; onChange: (area: string) => void; label: string; id?: string; className?: string }
type Option = { kind: 'none' | 'area' | 'create'; value: string }

const norm = (s: string) => s.trim().toLowerCase()

// AreaSelect is an editable combobox: pick an existing area, type to filter, or create a new one with Enter.
// Typing never changes the value by itself; leaving the field or Escape restores the chosen area.
export function AreaSelect({ value, areas, onChange, label, id, className }: Props) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState<string | null>(null)
  const [active, setActive] = useState(0)
  const root = useRef<HTMLDivElement>(null)
  const field = useRef<HTMLDivElement>(null)
  const [position, setPosition] = useState<CSSProperties>({ position: 'fixed' })
  const listId = useId()

  const options = useMemo<Option[]>(() => {
    const unique = [...new Set(areas.map((a) => a.trim()).filter(Boolean))].sort((a, b) => a.localeCompare(b, 'en'))
    const q = query?.trim() ?? ''
    if (!q) return [{ kind: 'none', value: '' }, ...unique.map((a) => ({ kind: 'area' as const, value: a }))]
    const matches = unique.filter((a) => norm(a).includes(norm(q)))
    const exact = matches.some((a) => norm(a) === norm(q))
    return [...matches.map((a) => ({ kind: 'area' as const, value: a })), ...(exact ? [] : [{ kind: 'create' as const, value: q }])]
  }, [areas, query])

  const visible = open && options.length > 0

  useLayoutEffect(() => {
    if (!visible || !field.current) return
    const anchor = field.current
    const follow = () => setPosition(place(anchor))
    follow()
    window.addEventListener('resize', follow)
    window.addEventListener('scroll', follow, true)
    return () => {
      window.removeEventListener('resize', follow)
      window.removeEventListener('scroll', follow, true)
    }
  }, [visible])

  function close() {
    setOpen(false)
    setQuery(null)
  }

  function choose(o: Option | undefined) {
    if (!o) return
    close()
    if (o.value !== value) onChange(o.value)
  }

  function show() {
    setActive(
      Math.max(
        0,
        options.findIndex((o) => o.value === value),
      ),
    )
    setOpen(true)
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    const last = options.length - 1
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      if (!open) show()
      else setActive((i) => Math.min(last, i + 1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActive((i) => Math.max(0, i - 1))
    } else if (e.key === 'Home' && open) {
      e.preventDefault()
      setActive(0)
    } else if (e.key === 'End' && open) {
      e.preventDefault()
      setActive(last)
    } else if (e.key === 'Enter' && open) {
      e.preventDefault()
      choose(options[active])
    } else if (e.key === 'Escape' && open) {
      e.preventDefault()
      e.stopPropagation()
      close()
    }
  }

  const color = value ? areaColor(value) : null
  return (
    <div
      ref={root}
      className={cn('relative min-w-0', className)}
      onBlur={(e) => {
        if (!root.current?.contains(e.relatedTarget as Node)) close()
      }}
    >
      <div
        ref={field}
        className={cn('flex h-10.5 items-center gap-2 rounded-xl border border-line-2 bg-[#121212] pr-2 pl-3.5 hover:border-[#383838]', open && 'border-ink-3')}
      >
        {color && query === null && <span aria-hidden className="size-2.5 shrink-0 rounded-full" style={{ background: color.fg }} />}
        <input
          id={id}
          role="combobox"
          aria-label={label}
          aria-autocomplete="list"
          aria-expanded={open}
          aria-controls={open ? listId : undefined}
          aria-activedescendant={open && options[active] ? `${listId}-${active}` : undefined}
          autoComplete="off"
          maxLength={100}
          value={query ?? value}
          placeholder="No area"
          onChange={(e) => {
            setQuery(e.target.value)
            setActive(0)
            setOpen(true)
          }}
          onClick={() => (open ? null : show())}
          onKeyDown={onKeyDown}
          className="h-full min-w-0 flex-1 bg-transparent text-sm text-ink outline-none placeholder:text-faint"
        />
        <ChevronDown aria-hidden className="size-4 shrink-0 text-muted" />
      </div>
      {visible &&
        createPortal(
          <ul
            id={listId}
            role="listbox"
            aria-label={label}
            style={position}
            onPointerDown={(e) => e.preventDefault()}
            className="z-[70] overflow-auto rounded-2xl border border-[#2E2E2E] bg-raised p-1.5 shadow-[0_20px_48px_rgba(0,0,0,0.6)]"
          >
            {options.map((o, i) => {
              const c = areaColor(o.value)
              return (
                <li
                  key={`${o.kind}-${o.value}`}
                  id={`${listId}-${i}`}
                  role="option"
                  aria-selected={o.kind !== 'create' && o.value === value}
                  onClick={() => choose(o)}
                  onMouseEnter={() => setActive(i)}
                  className={cn(
                    'flex min-h-9 cursor-pointer items-center gap-2.5 rounded-lg px-2.5 text-[13.5px] text-ink-2',
                    i === active && 'bg-hover text-ink',
                  )}
                >
                  {o.kind === 'create' ? (
                    <>
                      <Plus aria-hidden className="size-3.5 text-muted" />
                      <span className="flex-1">Create “{o.value}”</span>
                    </>
                  ) : o.kind === 'none' ? (
                    <span className="flex-1 text-muted">No area</span>
                  ) : (
                    <span className="flex-1">
                      <span className="inline-flex items-center rounded-[5px] px-2 text-xs leading-[18px]" style={{ background: c.bg, color: c.fg }}>
                        {o.value}
                      </span>
                    </span>
                  )}
                  {o.kind !== 'create' && o.value === value && <Check aria-hidden className="size-4" />}
                </li>
              )
            })}
          </ul>,
          document.body,
        )}
    </div>
  )
}

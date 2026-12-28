import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { cn } from '@/lib/utils'

export type MenuItem = { label: string; icon?: LucideIcon; hint?: ReactNode; danger?: boolean; run: () => void }

type Props = {
  label: string
  at: { x: number; y: number }
  groups: MenuItem[][]
  onClose: () => void
  returnFocus?: HTMLElement | null
}

const EDGE = 8

// ContextMenu is a WAI-ARIA menu opened at a point: it takes focus, moves with the arrow keys, Home and End, and
// closes on Escape, Tab, a click outside, a scroll or a resize, giving focus back to what opened it.
export function ContextMenu({ label, at, groups, onClose, returnFocus }: Props) {
  const menu = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState(at)

  useLayoutEffect(() => {
    const el = menu.current
    if (!el) return
    const { width, height } = el.getBoundingClientRect()
    setPos({
      x: Math.max(EDGE, Math.min(at.x, window.innerWidth - width - EDGE)),
      y: Math.max(EDGE, at.y + height > window.innerHeight - EDGE ? at.y - height : at.y),
    })
    el.querySelector<HTMLElement>('[role=menuitem]')?.focus()
  }, [at])

  useEffect(() => {
    const close = () => onClose()
    const onDown = (e: PointerEvent) => {
      if (!menu.current?.contains(e.target as Node)) close()
    }
    document.addEventListener('pointerdown', onDown, true)
    window.addEventListener('resize', close)
    window.addEventListener('scroll', close, true)
    return () => {
      document.removeEventListener('pointerdown', onDown, true)
      window.removeEventListener('resize', close)
      window.removeEventListener('scroll', close, true)
    }
  }, [onClose])

  const dismiss = () => {
    onClose()
    returnFocus?.focus()
  }

  function onKey(e: KeyboardEvent<HTMLDivElement>) {
    const items = [...(menu.current?.querySelectorAll<HTMLElement>('[role=menuitem]') ?? [])]
    const i = items.indexOf(document.activeElement as HTMLElement)
    const go = (n: number) => items[(n + items.length) % items.length]?.focus()
    if (e.key === 'ArrowDown') go(i + 1)
    else if (e.key === 'ArrowUp') go(i - 1)
    else if (e.key === 'Home') go(0)
    else if (e.key === 'End') go(items.length - 1)
    else if (e.key === 'Escape' || e.key === 'Tab') dismiss()
    else return
    e.preventDefault()
  }

  return (
    <div
      ref={menu}
      role="menu"
      aria-label={label}
      onKeyDown={onKey}
      onContextMenu={(e) => e.preventDefault()}
      style={{ left: pos.x, top: pos.y }}
      className="fixed z-50 flex min-w-56 animate-[pop_120ms_ease-out] flex-col rounded-xl border border-[#2E2E2E] bg-raised p-1 shadow-[0_20px_48px_rgba(0,0,0,0.6)]"
    >
      {groups
        .filter((g) => g.length)
        .map((group, g) => (
          <div key={g} role="group" className={cn('flex flex-col', g > 0 && 'mt-1 border-t border-line-2 pt-1')}>
            {group.map(({ label, icon: Icon, hint, danger, run }) => (
              <button
                key={label}
                type="button"
                role="menuitem"
                tabIndex={-1}
                onClick={() => {
                  onClose()
                  run()
                }}
                className={cn(
                  'flex items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-[13px] outline-none hover:bg-hover focus-visible:bg-hover',
                  danger ? 'text-accent-ink' : 'text-ink-2 hover:text-ink focus-visible:text-ink',
                )}
              >
                {Icon && <Icon aria-hidden className="size-4 shrink-0 text-muted" strokeWidth={1.8} />}
                <span className="flex-1">{label}</span>
                {hint && <span className="text-xs text-muted">{hint}</span>}
              </button>
            ))}
          </div>
        ))}
    </div>
  )
}

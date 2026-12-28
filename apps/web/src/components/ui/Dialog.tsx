import { X } from 'lucide-react'
import { useEffect, useId, useRef, type ReactNode, useLayoutEffect } from 'react'
import { createPortal } from 'react-dom'
import { cn } from '@/lib/utils'
import { Button } from './Button'

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select, textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

type Props = {
  open: boolean
  // Without it there is no way out but what the content offers, for what must not be lost by accident.
  onClose?: () => void
  title: ReactNode
  description?: ReactNode
  children: ReactNode
  footer?: ReactNode
  side?: boolean
  size?: 'md' | 'lg' | 'xl'
  header?: ReactNode
  labelledBy?: string
}

// Dialog is a modal (or a side sheet with `side`): it traps focus, closes on Escape or a backdrop click and gives focus back on close.
export function Dialog({ open, onClose, title, description, children, footer, side, size = 'md', header }: Props) {
  if (!open) return null
  return createPortal(
    <Panel onClose={onClose} title={title} description={description} footer={footer} side={side} size={size} header={header}>
      {children}
    </Panel>,
    document.body,
  )
}

function Panel({ onClose, title, description, children, footer, side, size, header }: Omit<Props, 'open'>) {
  const ref = useRef<HTMLDivElement>(null)
  const titleId = useId()
  const descId = useId()
  const close = useRef(onClose)
  useLayoutEffect(() => {
    close.current = onClose
  })

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null
    const node = ref.current!
    const first = node.querySelector<HTMLElement>('[data-autofocus]') ?? [...node.querySelectorAll<HTMLElement>(FOCUSABLE)].find((el) => !el.dataset.close)
    ;(first ?? node).focus()
    const overflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation()
        close.current?.()
      } else if (e.key === 'Tab') {
        const items = [...node.querySelectorAll<HTMLElement>(FOCUSABLE)]
        if (!items.length) {
          e.preventDefault()
          node.focus()
          return
        }
        const [head, tail] = [items[0], items[items.length - 1]]
        if (e.shiftKey && document.activeElement === head) {
          e.preventDefault()
          tail.focus()
        } else if (!e.shiftKey && document.activeElement === tail) {
          e.preventDefault()
          head.focus()
        }
      }
    }
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('keydown', onKey)
      document.body.style.overflow = overflow
      previous?.focus()
    }
  }, [])

  return (
    <div className="fixed inset-0 z-50">
      <div aria-hidden className="absolute inset-0 bg-black/60 backdrop-blur-[2px] animate-[fade_120ms_ease-out]" onClick={() => close.current?.()} />
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={description ? descId : undefined}
        tabIndex={-1}
        className={cn(
          'absolute flex flex-col border border-[#2A2A2A] bg-[#1A1A1A] text-ink shadow-[0_40px_100px_rgba(0,0,0,0.7)] outline-none',
          side
            ? 'inset-y-3 right-3 w-[min(520px,calc(100%-24px))] rounded-3xl animate-[slide_160ms_ease-out]'
            : cn(
                'top-1/2 left-1/2 max-h-[calc(100%-32px)] w-[calc(100%-32px)] -translate-x-1/2 -translate-y-1/2 rounded-3xl animate-[pop_140ms_ease-out]',
                size === 'xl' ? 'max-w-[1120px]' : size === 'lg' ? 'max-w-[680px]' : 'max-w-[600px]',
              ),
        )}
      >
        <div className={cn('flex items-start justify-between gap-4', side ? 'border-b border-[#262626] px-5 py-4' : 'px-6 pt-6')}>
          <div className="flex min-w-0 flex-col gap-1.5">
            {header}
            <h2 id={titleId} className={cn('font-semibold tracking-[-0.02em]', side ? 'sr-only' : 'text-xl leading-[26px]')}>
              {title}
            </h2>
            {description && (
              <p id={descId} className="text-sm leading-5 text-muted">
                {description}
              </p>
            )}
          </div>
          {onClose && (
            <Button variant="secondary" size="icon" aria-label="Close" data-close="true" onClick={onClose}>
              <X className="size-4" />
            </Button>
          )}
        </div>
        <div className={cn('flex min-h-0 flex-1 flex-col gap-[18px] overflow-auto', side ? 'px-6 py-5' : 'px-6 py-[22px]')}>{children}</div>
        {footer && <div className="flex flex-wrap items-center justify-end gap-2.5 border-t border-[#262626] px-6 py-4">{footer}</div>}
      </div>
    </div>
  )
}

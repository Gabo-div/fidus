import { useEffect, useId, useRef, type HTMLAttributes, type ReactNode } from 'react'
import { Button } from '@/components/ui/Button'
import { cn } from '@/lib/utils'

// Focused takes the focus when it appears, so that it is not lost when one step of the sheet replaces another.
export function Focused({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    ref.current?.focus({ preventScroll: true })
    ref.current?.scrollIntoView?.({ block: 'start' })
  }, [])
  return <div ref={ref} tabIndex={-1} className={cn('flex min-w-0 flex-col gap-[18px] outline-none', className)} {...props} />
}

export function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={id} className="flex min-w-0 flex-col gap-2.5 border-t border-line pt-4">
      <h3 id={id} className="text-[15px] font-semibold">
        {title}
      </h3>
      {children}
    </section>
  )
}

export function Failure({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="text-[13px] break-words text-accent-ink first-letter:uppercase">
      {children}
    </p>
  )
}

// A bot is in a group but sees next to nothing there while Telegram's privacy mode is on.
export const GROUP_PRIVACY =
  'Telegram shows a bot almost nothing of a group until its privacy is off: send @BotFather /setprivacy, choose the bot, then Disable. Do it before adding the bot to the group, or remove it and add it again.'

export function AccountsError({ onRetry }: { onRetry: () => void }) {
  return (
    <div className="flex flex-wrap items-center gap-3">
      <Failure>Could not load the accounts.</Failure>
      <Button size="sm" onClick={onRetry}>
        Retry
      </Button>
    </div>
  )
}

// Notice says what happened without the owner doing it here, or what their answer did.
export function Notice({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLParagraphElement>(null)
  // What it replaced may have held the focus.
  useEffect(() => {
    if (document.activeElement === document.body) ref.current?.focus()
  }, [])
  return (
    <p ref={ref} tabIndex={-1} role="status" className="rounded-xl border border-line-2 bg-surface px-3 py-2.5 text-[13px] leading-[18px] break-words">
      {children}
    </p>
  )
}

type ConfirmProps = { children: ReactNode; label: string; pending?: boolean; onConfirm: () => void }

export function Confirm({ children, label, pending, onConfirm }: ConfirmProps) {
  return (
    <>
      <p className="text-sm leading-5 text-ink-2">{children}</p>
      <div className="flex justify-end">
        <Button variant="accent" disabled={pending} onClick={onConfirm}>
          {label}
        </Button>
      </div>
    </>
  )
}

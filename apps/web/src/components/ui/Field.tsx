import type { ReactNode } from 'react'

type Props = { id: string; label: ReactNode; hint?: ReactNode; error?: ReactNode; children: ReactNode }

export function Field({ id, label, hint, error, children }: Props) {
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <label htmlFor={id} className="text-[13px] font-medium text-ink-3">
        {label}
      </label>
      {children}
      {error ? (
        <span id={`${id}-error`} className="text-[12.5px] text-accent-ink">
          {error}
        </span>
      ) : hint ? (
        <span id={`${id}-hint`} className="text-[12.5px] leading-4 text-muted">
          {hint}
        </span>
      ) : null}
    </div>
  )
}

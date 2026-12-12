import type { ReactNode } from 'react'

export function Empty({ icon, title, children, action }: { icon?: ReactNode; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 rounded-[20px] border border-dashed border-line-2 px-6 py-12 text-center">
      {icon && <span className="flex size-11 items-center justify-center rounded-xl bg-card text-ink-2">{icon}</span>}
      <p className="text-[15px] font-medium">{title}</p>
      {children && <p className="max-w-sm text-[13.5px] leading-5 text-muted">{children}</p>}
      {action}
    </div>
  )
}

export function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden className={`animate-pulse rounded-xl bg-card ${className ?? ''}`} />
}

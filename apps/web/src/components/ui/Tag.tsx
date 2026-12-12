import { areaColor } from '@/lib/areas'
import { cn } from '@/lib/utils'

export function AreaTag({ area, className }: { area: string; className?: string }) {
  if (!area) return null
  const c = areaColor(area)
  return (
    <span className={cn('inline-flex items-center rounded-[5px] px-2 text-xs leading-[18px]', className)} style={{ background: c.bg, color: c.fg }}>
      {area}
    </span>
  )
}

export function Count({ value, tone = 'neutral' }: { value: number; tone?: 'neutral' | 'accent' }) {
  return (
    <span
      className={cn(
        'inline-flex h-5 min-w-5 items-center justify-center rounded-full px-1.5 text-[11px] font-semibold',
        tone === 'accent' ? 'bg-accent text-white' : 'bg-[#2A2A2A] text-ink-2',
      )}
    >
      {value}
    </span>
  )
}

export function Kbd({ children }: { children: string }) {
  return (
    <kbd className="inline-flex h-[22px] min-w-[22px] items-center justify-center rounded-md bg-[#2A2A2A] px-1.5 font-sans text-[11px] font-medium text-ink-2">
      {children}
    </kbd>
  )
}

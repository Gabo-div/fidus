import { ChevronDown } from 'lucide-react'
import type { ReactNode } from 'react'
import { Popover } from '@/components/ui/Popover'
import { cn } from '@/lib/utils'

export type FilterOption = { value: string; label: string; display?: ReactNode; count: number }

// FilterMenu is one always-visible filter: nothing checked shows everything, checking options keeps only those.
export function FilterMenu({
  id,
  label,
  options,
  selected,
  onChange,
}: {
  id: string
  label: string
  options: FilterOption[]
  selected: string[] | null
  onChange: (next: string[] | null) => void
}) {
  const chosen = selected ?? []
  const names = options.filter((o) => chosen.includes(o.value)).map((o) => o.label)
  const toggle = (value: string) => {
    const next = chosen.includes(value) ? chosen.filter((v) => v !== value) : [...chosen, value]
    onChange(next.length ? next : null)
  }
  return (
    <Popover
      id={id}
      label={`Filter by ${label.toLowerCase()}`}
      trigger={({ open, toggle: t, id: panel }) => (
        <button
          type="button"
          aria-expanded={open}
          aria-controls={panel}
          onClick={t}
          className={cn(
            'inline-flex h-8 max-w-64 items-center gap-1.5 rounded-full border px-3 text-[13px] font-medium',
            names.length ? 'border-[#4A4A4A] bg-hover text-ink' : 'border-line-2 text-[#B8B8B8] hover:text-ink',
          )}
        >
          <span className="truncate">{names.length ? `${label}: ${names.join(', ')}` : label}</span>
          <ChevronDown aria-hidden className="size-3.5 shrink-0 text-muted" />
        </button>
      )}
    >
      {() =>
        options.length === 0 ? (
          <p className="px-2 py-1.5 text-[13px] text-muted">Nothing to filter yet.</p>
        ) : (
          options.map((o) => (
            <label key={o.value || 'none'} className="flex h-[34px] cursor-pointer items-center gap-2.5 rounded-lg px-2 text-[13px] hover:bg-hover">
              <input type="checkbox" className="size-[15px] accent-ink" checked={chosen.includes(o.value)} onChange={() => toggle(o.value)} />
              {o.display ?? o.label}
              <span className="ml-auto text-xs text-muted">{o.count}</span>
            </label>
          ))
        )
      }
    </Popover>
  )
}

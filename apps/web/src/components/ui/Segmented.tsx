import { cn } from '@/lib/utils'

type Props<V extends string> = { value: V; options: { value: V; label: string }[]; onChange: (v: V) => void; label: string; size?: 'sm' | 'md' }

export function Segmented<V extends string>({ value, options, onChange, label, size = 'md' }: Props<V>) {
  return (
    <div role="group" aria-label={label} className="flex gap-0.5 rounded-full bg-surface p-[3px]">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={o.value === value}
          onClick={() => onChange(o.value)}
          className={cn(
            'rounded-full px-3 font-medium transition-colors',
            size === 'sm' ? 'h-7 text-xs' : 'h-[30px] text-[12.5px]',
            o.value === value ? 'bg-ink font-semibold text-canvas' : 'text-muted hover:text-ink',
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  )
}

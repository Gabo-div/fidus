import { cn } from '@/lib/utils'

type Props = { checked: boolean; onChange: (checked: boolean) => void; label: string; disabled?: boolean; className?: string }

export function Switch({ checked, onChange, label, disabled, className }: Props) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn(
        'relative inline-flex h-[22px] w-9 shrink-0 items-center rounded-full p-[3px] transition-colors',
        checked ? 'bg-accent' : 'bg-[#3A3A3A]',
        'disabled:cursor-not-allowed disabled:opacity-40',
        className,
      )}
    >
      <span className={cn('size-4 rounded-full bg-white shadow-sm transition-transform', checked && 'translate-x-3.5')} />
    </button>
  )
}

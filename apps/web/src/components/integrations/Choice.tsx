import { useId } from 'react'
import { CAPABILITIES, type Capability } from '@/lib/integrations'
import { cn } from '@/lib/utils'

type Props = {
  type: 'checkbox' | 'radio'
  name?: string
  label: string
  hint?: string
  checked: boolean
  disabled?: boolean
  onChange: () => void
}

// Choice is one option with its explanation, which describes it without becoming part of its name.
export function Choice({ type, name, label, hint, checked, disabled, onChange }: Props) {
  const id = useId()
  return (
    <div className={cn('flex min-w-0 items-start gap-2.5', disabled && 'opacity-50')}>
      <input
        id={id}
        type={type}
        name={name}
        checked={checked}
        disabled={disabled}
        onChange={onChange}
        aria-describedby={hint ? `${id}-hint` : undefined}
        className="mt-[3px] size-4 shrink-0 accent-accent"
      />
      <span className="flex min-w-0 flex-col">
        <label htmlFor={id} className="text-sm font-medium">
          {label}
        </label>
        {hint && (
          <span id={`${id}-hint`} className="text-[12.5px] leading-[17px] text-muted">
            {hint}
          </span>
        )}
      </span>
    </div>
  )
}

export const legend = 'pb-2 text-[13px] font-medium text-ink-3'

type CapabilitiesProps = {
  offered: readonly string[]
  chosen: string[]
  disabled?: (c: Capability) => boolean
  onToggle: (c: Capability) => void
}

// Capabilities lists the ones offered, grouped by what they let a program do.
export function Capabilities({ offered, chosen, disabled, onToggle }: CapabilitiesProps) {
  return (['Receives', 'Sends', 'Sees'] as const).map((group) => {
    const list = CAPABILITIES.filter((c) => c.group === group && offered.includes(c.id))
    return (
      list.length > 0 && (
        <fieldset key={group} className="flex min-w-0 flex-col gap-2.5">
          <legend className={legend}>{group}</legend>
          {list.map((c) => (
            <Choice
              key={c.id}
              type="checkbox"
              label={c.label}
              hint={c.hint}
              checked={chosen.includes(c.id)}
              disabled={disabled?.(c.id)}
              onChange={() => onToggle(c.id)}
            />
          ))}
        </fieldset>
      )
    )
  })
}

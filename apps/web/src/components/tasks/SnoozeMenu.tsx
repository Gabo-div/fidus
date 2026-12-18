import { Moon } from 'lucide-react'
import { useState } from 'react'
import { Popover } from '@/components/ui/Popover'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { dueLabel, fromLocalInput } from '@/lib/dates'
import { snoozeOptions } from '@/lib/snooze'

// SnoozeMenu picks when a task comes back: a quick choice or a date of the owner's own.
export function SnoozeMenu({ id, onSnooze }: { id: string; onSnooze: (until: Date) => void }) {
  const [custom, setCustom] = useState('')
  const [now] = useState(() => new Date())
  const picked = fromLocalInput(custom)
  const valid = !!picked && new Date(picked) > now
  return (
    <Popover
      id={id}
      label="Snooze until"
      align="end"
      trigger={({ open, toggle, id }) => (
        <button
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={toggle}
          className="inline-flex items-center gap-1.5 rounded-[7px] bg-hover px-2.5 py-1 text-[13px] font-medium text-ink-3 hover:text-ink"
        >
          <Moon aria-hidden className="size-3.5" />
          Snooze
        </button>
      )}
    >
      {(close) => (
        <>
          {snoozeOptions(now).map((o) => (
            <button
              key={o.label}
              type="button"
              onClick={() => {
                close()
                onSnooze(o.at)
              }}
              className="flex items-center justify-between rounded-xl px-3 py-2 text-left text-[13.5px] hover:bg-hover"
            >
              {o.label}
              <span className="text-xs text-muted">{dueLabel(o.at.toISOString(), now)}</span>
            </button>
          ))}
          <form
            className="mt-1 flex flex-col gap-2 border-t border-line px-1 pt-2"
            onSubmit={(e) => {
              e.preventDefault()
              if (!valid || !picked) return
              close()
              onSnooze(new Date(picked))
            }}
          >
            <label className="text-xs text-muted" htmlFor={`${id}-at`}>
              Pick a date
            </label>
            <Input id={`${id}-at`} type="datetime-local" value={custom} onChange={(e) => setCustom(e.target.value)} />
            <Button type="submit" size="sm" disabled={!valid}>
              Snooze until then
            </Button>
          </form>
        </>
      )}
    </Popover>
  )
}

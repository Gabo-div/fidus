import { Minus, Plus } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { ApiError, type Output } from '@/api/client'
import { useCreateOutput, useUpdateOutput } from '@/api/queries'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { DAYS } from '@/lib/schedule'
import { cn } from '@/lib/utils'

const MAX_TIMES = 8

type Props = { output?: Output; onClose: () => void; onCreated?: (o: Output) => void }

// OutputDialog creates a Telegram bot output or edits an existing one's name and schedule.
export function OutputDialog({ output, onClose, onCreated }: Props) {
  const create = useCreateOutput()
  const update = useUpdateOutput()
  const [name, setName] = useState(output?.name ?? '')
  const [token, setToken] = useState('')
  const [times, setTimes] = useState<string[]>(output?.times ?? ['08:00'])
  const [days, setDays] = useState<number[]>(output?.days ?? [0, 1, 2, 3, 4, 5, 6])
  const [error, setError] = useState('')
  const pending = create.isPending || update.isPending
  const valid = name.trim() && (output || token.trim()) && times.length > 0 && times.every(Boolean) && new Set(times).size === times.length && days.length > 0

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!valid) return
    const schedule = { times, days: [...days].sort((a, b) => a - b) }
    const failed = (err: unknown) => setError(err instanceof ApiError ? err.message : 'Could not save the output.')
    if (output) {
      update.mutate({ id: output.id, body: { name: name.trim(), ...schedule } }, { onSuccess: onClose, onError: failed })
    } else {
      create.mutate({ name: name.trim(), token: token.trim(), ...schedule }, { onSuccess: (o) => onCreated?.(o), onError: failed })
    }
  }

  const setTime = (i: number, v: string) => setTimes((t) => t.map((x, j) => (j === i ? v : x)))
  const toggleDay = (d: number) => setDays((list) => (list.includes(d) ? list.filter((x) => x !== d) : [...list, d]))

  return (
    <Dialog
      open
      onClose={onClose}
      title={output ? `Edit ${output.name}` : 'New output'}
      description={output ? 'Change when the summary arrives.' : 'Fidus sends a summary to your own Telegram bot at the times you choose.'}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="output-form" disabled={pending || !valid}>
            Save output
          </Button>
        </>
      }
    >
      <form id="output-form" onSubmit={submit} className="flex flex-col gap-[18px]">
        <Field id="out-name" label="Name">
          <Input id="out-name" data-autofocus required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} placeholder="Morning briefing" />
        </Field>
        {!output && (
          <Field
            id="out-token"
            label="Bot token"
            hint="In Telegram, talk to @BotFather, send /newbot and paste the token it gives you. Use a bot only Fidus uses."
          >
            <Input
              id="out-token"
              type="password"
              autoComplete="off"
              required
              maxLength={200}
              value={token}
              onChange={(e) => setToken(e.target.value)}
              placeholder="123456:ABC…"
            />
          </Field>
        )}
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-2 text-[13px] font-medium text-ink-3">Times</legend>
          {times.map((t, i) => (
            <div key={i} className="flex items-center gap-2">
              <Input aria-label={`Time ${i + 1}`} type="time" required value={t} onChange={(e) => setTime(i, e.target.value)} className="w-36" />
              {times.length > 1 && (
                <Button size="icon-sm" variant="ghost" aria-label={`Remove time ${i + 1}`} onClick={() => setTimes((list) => list.filter((_, j) => j !== i))}>
                  <Minus aria-hidden className="size-3.5" />
                </Button>
              )}
            </div>
          ))}
          {times.length < MAX_TIMES && (
            <Button size="sm" variant="ghost" className="self-start" onClick={() => setTimes((list) => [...list, '12:00'])}>
              <Plus aria-hidden className="size-3.5" />
              Add time
            </Button>
          )}
        </fieldset>
        <fieldset>
          <legend className="mb-2 text-[13px] font-medium text-ink-3">Days</legend>
          <div className="flex gap-1.5">
            {DAYS.map((d) => (
              <button
                key={d.value}
                type="button"
                aria-label={d.name}
                aria-pressed={days.includes(d.value)}
                onClick={() => toggleDay(d.value)}
                className={cn(
                  'size-9 rounded-full border text-[13px] font-medium',
                  days.includes(d.value) ? 'border-ink bg-ink text-canvas' : 'border-line-2 text-muted hover:border-[#3A3A3A]',
                )}
              >
                {d.short}
              </button>
            ))}
          </div>
        </fieldset>
        {error && (
          <p role="alert" className="text-[12.5px] text-accent-ink">
            {error}
          </p>
        )}
      </form>
    </Dialog>
  )
}

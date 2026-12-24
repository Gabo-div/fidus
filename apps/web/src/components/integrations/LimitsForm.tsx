import { useId, useState, type FormEvent } from 'react'
import { useSetIntegrationLimits } from '@/api/queries'
import type { Integration, IntegrationLimits, SetLimitsRequest } from '@/api/types/api'
import { Button } from '@/components/ui/Button'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { CodeStep } from './CodeStep'
import { Failure, Focused } from './parts'
import { useWithCode } from './useWithCode'

// The server's bounds.
const FIELDS: { key: keyof IntegrationLimits; label: string; lowest: number; highest: number }[] = [
  { key: 'per_minute', label: 'Messages a minute', lowest: 1, highest: 60 },
  { key: 'per_day', label: 'Messages a day', lowest: 1, highest: 5000 },
  { key: 'per_chat_minute', label: 'Messages to one chat a minute', lowest: 1, highest: 30 },
  { key: 'new_chats_per_hour', label: 'New chats an hour', lowest: 0, highest: 20 },
]

export function LimitsForm({ integration, onSaved }: { integration: Integration; onSaved: () => void }) {
  const id = useId()
  const save = useSetIntegrationLimits()
  const flow = useWithCode(async (body: SetLimitsRequest) => {
    await save.mutateAsync({ id: integration.id, body })
    onSaved()
  })
  const [typed, setTyped] = useState<Partial<Record<keyof IntegrationLimits, string>>>({})
  // A field left alone follows what is saved, so that an older value is not sent back.
  const values = FIELDS.map((f) => typed[f.key] ?? String(integration.limits[f.key]))
  const wrong = FIELDS.map((f, i) => !/^\d+$/.test(values[i]) || Number(values[i]) < f.lowest || Number(values[i]) > f.highest)

  function submit(e: FormEvent) {
    e.preventDefault()
    if (wrong.includes(true)) return
    const limits = { ...integration.limits }
    FIELDS.forEach((f, i) => (limits[f.key] = Number(values[i])))
    flow.send(limits)
  }

  if (flow.code.open) return <CodeStep error={flow.code.error} pending={flow.pending} onSubmit={flow.code.submit} onCancel={flow.code.cancel} />

  return (
    <Focused>
      <form noValidate onSubmit={submit} className="flex flex-col gap-[18px]">
        {FIELDS.map((f, i) => (
          <Field key={f.key} id={`${id}-${f.key}`} label={f.label} error={wrong[i] && `A whole number from ${f.lowest} to ${f.highest}.`}>
            <Input
              id={`${id}-${f.key}`}
              type="number"
              inputMode="numeric"
              min={f.lowest}
              max={f.highest}
              value={values[i]}
              aria-invalid={wrong[i] || undefined}
              aria-describedby={wrong[i] ? `${id}-${f.key}-error` : undefined}
              onChange={(e) => setTyped((all) => ({ ...all, [f.key]: e.target.value }))}
            />
          </Field>
        ))}
        <p className="text-[12.5px] leading-[17px] text-muted">
          Raising a limit asks for a code. Each account also takes at most 30 messages a minute from all integrations together.
        </p>
        {flow.error && <Failure>{flow.error}</Failure>}
        <div className="flex justify-end">
          <Button variant="primary" type="submit" disabled={flow.pending || wrong.includes(true)}>
            Save limits
          </Button>
        </div>
      </form>
    </Focused>
  )
}

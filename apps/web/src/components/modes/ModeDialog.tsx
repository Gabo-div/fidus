import { useState, type FormEvent } from 'react'
import { ApiError, type Mode, type Provider } from '@/api/client'
import { useCreateMode, useUpdateMode } from '@/api/queries'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Input, Textarea } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'

type Props = { mode?: Mode; agents: Provider[]; onClose: () => void }

const EVERY = 'all'

// ModeDialog creates a mode or edits its name, its text and which agent hears it.
export function ModeDialog({ mode, agents, onClose }: Props) {
  const create = useCreateMode()
  const update = useUpdateMode()
  const [name, setName] = useState(mode?.name ?? '')
  const [instructions, setInstructions] = useState(mode?.instructions ?? '')
  const [agent, setAgent] = useState(mode?.provider_id ? String(mode.provider_id) : EVERY)
  const [error, setError] = useState('')
  const valid = name.trim() && instructions.trim()

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!valid) return
    const failed = (err: unknown) => setError(err instanceof ApiError ? err.message : 'Could not save the mode.')
    const provider = agent === EVERY ? undefined : Number(agent)
    if (mode) {
      const body = { name: name.trim(), instructions: instructions.trim(), ...(provider ? { provider_id: provider } : { clear_provider: true }) }
      update.mutate({ id: mode.id, body }, { onSuccess: onClose, onError: failed })
    } else {
      create.mutate(
        { name: name.trim(), instructions: instructions.trim(), ...(provider ? { provider_id: provider } : {}) },
        { onSuccess: onClose, onError: failed },
      )
    }
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title={mode ? `Edit ${mode.name}` : 'New mode'}
      description="While a mode is on, Fidus tells your agents about it every time they read your messages."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="mode-form" disabled={create.isPending || update.isPending || !valid}>
            Save
          </Button>
        </>
      }
    >
      <form id="mode-form" onSubmit={submit} className="flex flex-col gap-[18px]">
        <Field id="mode-name" label="Name">
          <Input id="mode-name" data-autofocus required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} placeholder="Support rotation" />
        </Field>
        <Field id="mode-text" label="What Fidus should know" hint="Write it as you would tell an assistant, for example which messages come first this week.">
          <Textarea
            id="mode-text"
            required
            maxLength={2000}
            value={instructions}
            onChange={(e) => setInstructions(e.target.value)}
            className="min-h-24"
            placeholder="I am on support this week: tickets from the support channel come first."
          />
        </Field>
        <Field id="mode-agent" label="Tell">
          <Select
            id="mode-agent"
            label="Tell"
            value={agent}
            onChange={setAgent}
            options={[{ value: EVERY, label: 'Every agent' }, ...agents.map((a) => ({ value: String(a.id), label: `Only ${a.name}` }))]}
          />
        </Field>
        {error && (
          <p role="alert" className="text-[12.5px] text-accent-ink">
            {error}
          </p>
        )}
      </form>
    </Dialog>
  )
}

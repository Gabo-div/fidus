import { useState } from 'react'
import type { Source } from '@/api/client'
import type { UpdateSourceRequest } from '@/api/types/api'
import { useDefaultSync, useProviders, useUpdateSource } from '@/api/queries'
import { BrandIcon } from '@/components/brand/Brand'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Input, Textarea } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { useToast } from '@/components/ui/toast-context'
import { agentBrand } from '@/lib/agents'
import { syncOptions } from '@/lib/intervals'

const agentValue = (s: Source) => (s.provider_id ? String(s.provider_id) : 'none')
const syncValue = (s: Source) => (s.sync_minutes ? String(s.sync_minutes) : 'default')
const keepValue = (s: Source) => String(s.archive_days ?? 0)

const KEEP = [
  { value: '0', label: 'Keep nothing' },
  { value: '7', label: '7 days' },
  { value: '30', label: '30 days' },
  { value: '90', label: '90 days' },
  { value: '180', label: '180 days' },
  { value: '365', label: '1 year' },
]

// changes turns the form into a patch with only the fields that differ from the saved source.
function changes(source: Source, f: { name: string; agent: string; sync: string; keep: string; instructions: string }): UpdateSourceRequest {
  const body: UpdateSourceRequest = {}
  if (f.name.trim() !== source.name) body.name = f.name.trim()
  if (f.agent !== agentValue(source)) Object.assign(body, f.agent === 'none' ? { clear_provider: true, enabled: false } : { provider_id: Number(f.agent) })
  if (f.sync !== syncValue(source)) Object.assign(body, f.sync === 'default' ? { clear_sync_minutes: true } : { sync_minutes: Number(f.sync) })
  if (f.keep !== keepValue(source)) body.archive_days = Number(f.keep)
  if (f.instructions.trim() !== source.instructions) body.instructions = f.instructions.trim()
  return body
}

export function EditSourceDialog({ source, onClose }: { source: Source; onClose: () => void }) {
  const update = useUpdateSource()
  const providers = useProviders()
  const defaultSync = useDefaultSync()
  const toast = useToast()
  const [form, setForm] = useState({
    name: source.name,
    agent: agentValue(source),
    sync: syncValue(source),
    keep: keepValue(source),
    instructions: source.instructions,
  })
  const set = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) => setForm((f) => ({ ...f, [k]: v }))
  const body = changes(source, form)
  const ready = form.name.trim() !== '' && Object.keys(body).length > 0

  return (
    <Dialog
      open
      onClose={onClose}
      title={`Edit ${source.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="edit-source" disabled={!ready || update.isPending}>
            Save
          </Button>
        </>
      }
    >
      <form
        id="edit-source"
        className="flex flex-col gap-[18px]"
        onSubmit={(e) => {
          e.preventDefault()
          if (!ready) return
          update.mutate(
            { id: source.id, body },
            {
              onSuccess: () => {
                toast.show('Source saved')
                onClose()
              },
              onError: () => toast.show('Could not save the source.', { tone: 'error' }),
            },
          )
        }}
      >
        <Field id="src-name" label="Name">
          <Input id="src-name" data-autofocus required maxLength={100} value={form.name} onChange={(e) => set('name', e.target.value)} />
        </Field>
        <div className="grid gap-3.5 sm:grid-cols-2">
          <Field id="src-agent" label="Agent" hint={form.agent === 'none' ? 'Without an agent the source is turned off.' : undefined}>
            <Select
              id="src-agent"
              label="Agent"
              value={form.agent}
              onChange={(v) => set('agent', v)}
              options={[
                { value: 'none', label: 'No agent' },
                ...(providers.data ?? []).map((p) => ({ value: String(p.id), label: p.name, icon: <BrandIcon brand={agentBrand(p)} size={16} /> })),
              ]}
            />
          </Field>
          <Field id="src-sync" label="Read every">
            <Select id="src-sync" label="Read every" value={form.sync} onChange={(v) => set('sync', v)} options={syncOptions(defaultSync)} />
          </Field>
        </div>
        <Field
          id="src-keep"
          label="Keep messages for the chat"
          hint="Encrypted, and only this source's agent can search them in a chat. Older ones are deleted, and so are all when you delete the source."
        >
          <Select
            id="src-keep"
            label="Keep messages for the chat"
            value={form.keep}
            onChange={(v) => set('keep', v)}
            options={KEEP.some((k) => k.value === form.keep) ? KEEP : [...KEEP, { value: form.keep, label: `${form.keep} days` }]}
          />
        </Field>
        <Field
          id="src-instructions"
          label="Instructions"
          hint="Only this source's agent reads them, and messages can't change them. For example: “This week I'm on support: HPC tickets first.”"
        >
          <Textarea id="src-instructions" maxLength={2000} rows={4} value={form.instructions} onChange={(e) => set('instructions', e.target.value)} />
        </Field>
      </form>
    </Dialog>
  )
}

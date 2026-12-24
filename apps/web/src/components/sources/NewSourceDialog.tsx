import { Check, Eye } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import type { Provider, Source } from '@/api/client'
import { useConnectSource, useCreateSource, useDefaultSync } from '@/api/queries'
import { BrandIcon, BrandTile } from '@/components/brand/Brand'
import { SOURCE_KINDS } from '@/components/tasks/sourceMeta'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { useToast } from '@/components/ui/toast-context'
import { agentBrand } from '@/lib/agents'
import { syncOptions } from '@/lib/intervals'
import { redirect } from '@/lib/redirect'
import { ApiError } from '@/api/client'
import { cn } from '@/lib/utils'

type Kind = Exclude<keyof typeof SOURCE_KINDS, 'telegram_bot'>

// A bot is set on its integration, never added as a source.
const KINDS = (Object.keys(SOURCE_KINDS) as (keyof typeof SOURCE_KINDS)[]).filter((k): k is Kind => k !== 'telegram_bot')

export function Steps({ current }: { current: number }) {
  const steps = ['Type', 'Details', 'Connect']
  return (
    <ol className="flex flex-wrap items-center gap-2 text-[13px]" aria-label="Steps">
      {steps.map((label, i) => {
        const n = i + 1
        return (
          <li key={label} className="flex items-center gap-2" aria-current={n === current ? 'step' : undefined}>
            <span
              className={cn(
                'flex size-[22px] items-center justify-center rounded-full text-xs font-semibold',
                n < current ? 'bg-ink text-canvas' : n === current ? 'bg-accent text-white' : 'bg-hover text-muted',
              )}
            >
              {n < current ? <Check aria-hidden className="size-3" strokeWidth={3} /> : n}
            </span>
            <span className={n <= current ? 'text-ink' : 'text-muted'}>{label}</span>
            {n < steps.length && <span aria-hidden className="h-px w-6 bg-[#333]" />}
          </li>
        )
      })}
    </ol>
  )
}

export function NewSourceDialog({ providers, onClose, onLink }: { providers: Provider[]; onClose: () => void; onLink: (source: Source) => void }) {
  const create = useCreateSource()
  const connect = useConnectSource()
  const [created, setCreated] = useState<Source | null>(null)
  const toast = useToast()
  const [step, setStep] = useState(1)
  const [kind, setKind] = useState<Kind>('gmail')
  const [name, setName] = useState('')
  const [provider, setProvider] = useState('none')
  const [every, setEvery] = useState('default')
  const defaultSync = useDefaultSync()

  function submit(e: FormEvent) {
    e.preventDefault()
    if (step === 1) return setStep(2)
    if (!name.trim()) return
    create.mutate(
      {
        kind,
        name: name.trim(),
        ...(provider !== 'none' && { provider_id: Number(provider) }),
        ...(every !== 'default' && { sync_minutes: Number(every) }),
      },
      {
        onSuccess: (src) => {
          setCreated(src)
          setStep(3)
        },
        onError: () => toast.show('Could not create the source.', { tone: 'error' }),
      },
    )
  }

  return (
    <Dialog
      open
      size="lg"
      onClose={onClose}
      title="New source"
      description="Choose what to read and which agent handles it."
      footer={
        step < 3 ? (
          <>
            {step === 2 && (
              <Button variant="ghost" className="mr-auto" onClick={() => setStep(1)}>
                Back
              </Button>
            )}
            <Button onClick={onClose}>Cancel</Button>
            <Button variant="primary" type="submit" form="new-source" disabled={create.isPending || (step === 2 && !name.trim())}>
              {step === 1 ? 'Continue' : 'Save source'}
            </Button>
          </>
        ) : kind === 'gmail' && created ? (
          <>
            <Button onClick={onClose}>Later</Button>
            <Button
              variant="primary"
              disabled={connect.isPending}
              onClick={() =>
                connect.mutate(created.id, {
                  onSuccess: (r) => r.auth_url && redirect(r.auth_url),
                  onError: (e) =>
                    toast.show(
                      e instanceof ApiError && e.status === 503
                        ? 'Google sign-in is not set up. Add ASSISTANT_PUBLIC_URL, GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET to .env and restart Fidus.'
                        : 'Could not start the connection.',
                      { tone: 'error' },
                    ),
                })
              }
            >
              Connect with Google
            </Button>
          </>
        ) : created ? (
          <>
            <Button onClick={onClose}>Later</Button>
            <Button variant="primary" onClick={() => onLink(created)}>
              {kind === 'whatsapp' ? 'Link WhatsApp' : kind === 'telegram' ? 'Sign in to Telegram' : `Connect ${SOURCE_KINDS[kind].label}`}
            </Button>
          </>
        ) : (
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        )
      }
    >
      <Steps current={step} />
      <form id="new-source" onSubmit={submit} className="flex flex-col gap-[18px]">
        {step === 1 && (
          <fieldset className="grid gap-2.5 sm:grid-cols-3">
            <legend className="sr-only">Source type</legend>
            {KINDS.map((k) => (
              <label
                key={k}
                className={cn(
                  'relative flex cursor-pointer flex-col items-start gap-3 rounded-2xl border p-4 has-focus-visible:outline-2 has-focus-visible:outline-ink',
                  kind === k ? 'border-[1.5px] border-ink bg-raised' : 'border-line-2 bg-surface hover:border-[#3A3A3A]',
                )}
              >
                <input type="radio" name="kind" value={k} checked={kind === k} onChange={() => setKind(k)} className="sr-only" />
                {kind === k && (
                  <span className="absolute top-3 right-3 flex size-5 items-center justify-center rounded-full bg-ink text-canvas">
                    <Check aria-hidden className="size-3" strokeWidth={3} />
                  </span>
                )}
                <BrandTile brand={k} size={44} />
                <span className="flex flex-col gap-0.5">
                  <span className="text-[15px] font-semibold">{SOURCE_KINDS[k].label}</span>
                  <span className="text-[12.5px] leading-[17px] text-muted">{SOURCE_KINDS[k].hint}</span>
                </span>
              </label>
            ))}
          </fieldset>
        )}
        {step === 2 && (
          <>
            <div className="flex items-center gap-3">
              <BrandTile brand={kind} size={40} />
              <span className="text-[15px] font-semibold">{SOURCE_KINDS[kind].label}</span>
            </div>
            <Field id="ns-name" label="Name">
              <Input
                id="ns-name"
                data-autofocus
                required
                maxLength={100}
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={`Personal ${SOURCE_KINDS[kind].label}`}
              />
            </Field>
            <Field id="ns-agent" label="Agent that reads it" hint="Messages from this source only go to this agent.">
              <Select
                id="ns-agent"
                label="Agent that reads it"
                value={provider}
                onChange={setProvider}
                options={[
                  { value: 'none', label: 'Choose later' },
                  ...providers.map((p) => ({ value: String(p.id), label: p.name, hint: p.model, icon: <BrandIcon brand={agentBrand(p)} size={16} /> })),
                ]}
              />
            </Field>
            <Field
              id="ns-every"
              label="Read every"
              hint={
                kind === 'whatsapp' || kind === 'telegram'
                  ? 'Messages arrive live; this is how often they go to the agent.'
                  : `How often Fidus checks ${SOURCE_KINDS[kind].label}.`
              }
            >
              <Select id="ns-every" label="Read every" value={every} onChange={setEvery} options={syncOptions(defaultSync)} />
            </Field>
            <p className="flex gap-2.5 rounded-xl border border-hover bg-surface px-3.5 py-3 text-[13px] leading-[18px] text-ink-3">
              <Eye aria-hidden className="mt-px size-4 shrink-0" />
              {kind === 'whatsapp' || kind === 'telegram' ? (
                <span>Fidus and its agents only read; only an integration you create can send, within what you allow.</span>
              ) : (
                <span>
                  Fidus asks for <b className="font-medium text-ink">read-only</b> access. It never sends, deletes or marks messages.
                </span>
              )}
            </p>
          </>
        )}
        {step === 3 && (
          <div className="flex flex-col items-center gap-3 py-6 text-center">
            <BrandTile brand={kind} size={52} />
            <p className="text-[15px] font-semibold">“{name}” is saved</p>
            <p className="max-w-md text-[13.5px] leading-5 text-muted">
              {kind === 'gmail'
                ? 'Connect it with Google to start reading. You will be asked for read-only access.'
                : kind === 'whatsapp'
                  ? 'Link it by scanning a QR code from WhatsApp › Linked devices. Then choose which chats it reads.'
                  : kind === 'telegram'
                    ? 'Sign in with your number and the code Telegram sends you. Then choose which chats it reads.'
                    : `Connect it with the details ${SOURCE_KINDS[kind].label} gives you. Then choose what it reads.`}
            </p>
          </div>
        )}
      </form>
    </Dialog>
  )
}

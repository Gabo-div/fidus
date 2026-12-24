import { useEffect, useRef, useState } from 'react'
import type { Source } from '@/api/client'
import { useCreateIntegration, useSourceChats, useSources } from '@/api/queries'
import type { CreateIntegrationRequest, GrantChoice } from '@/api/types/api'
import type { Manifest } from '@/api/types/integrations'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Skeleton } from '@/components/ui/Empty'
import type { Capability } from '@/lib/integrations'
import { CodeStep } from './CodeStep'
import { emptyGrant, emptyManifest, grantable, grantChoice, grantProblem, manifestProblem, pasteError, sameSet, warnsFullAccess } from './drafts'
import { FullAccessWarning } from './FullAccessWarning'
import { GrantForm } from './GrantForm'
import { ManifestForm } from './ManifestForm'
import { AccountsError } from './parts'
import { SecretStep } from './SecretStep'
import { unsure, useWithCode } from './useWithCode'

const SAYS: Record<Capability, string> = {
  'events.commands': 'receives the messages that are its commands',
  'events.mine': 'reads what you write',
  'events.messages': "reads everyone's messages",
  'media.read': 'downloads files from the messages it receives',
  'history.read': 'reads older messages',
  'send.reply': 'replies within 10 minutes',
  'send.start': 'starts conversations',
  'send.media': 'sends files and media',
  react: 'reacts to messages it received',
  'own.edit': 'edits or deletes its own messages',
  'identity.read': 'sees phone numbers and usernames',
}

const and = new Intl.ListFormat('en')

// accessSentences says in plain words what one account's grant lets the program do.
function accessSentences(grant: GrantChoice, account: string, chats: string) {
  const has = (c: string) => grant.capabilities.includes(c)
  const say = (ids: Capability[], otherwise: string) => {
    const said = ids.filter(has).map((c) => SAYS[c])
    return said.length ? `It ${and.format(said)}.` : otherwise
  }
  return [
    `On ${account}, in ${chats}.`,
    "It sees the account's name in Fidus.",
    say(['events.commands', 'events.mine', 'events.messages'], 'It receives no messages.'),
    say(['send.reply', 'send.start', 'send.media', 'react', 'own.edit'], 'It cannot send anything.'),
    say(['media.read', 'history.read', 'identity.read'], ''),
    has('identity.read') ? '' : 'It sees names, not phone numbers or usernames.',
  ].filter(Boolean)
}

type AccessProps = { grant: GrantChoice; source: Source; full: boolean }

function Access({ grant, source, full }: AccessProps) {
  const { data } = useSourceChats(source.id)
  const names = (refs: string[] = []) => refs.map((ref) => data?.chats.find((c) => c.ref === ref)?.name ?? ref)
  const count = grant.chats?.length ?? 0
  const chats = grant.all_chats ? 'every chat, new ones included' : `${count === 1 ? 'this chat' : `these ${count} chats`}: ${and.format(names(grant.chats))}`
  const who =
    grant.commands_from === 'anyone'
      ? 'Anyone in those chats can use its commands.'
      : grant.commands_from === 'people'
        ? `${and.format(['You', ...names(grant.people)])} can use its commands.`
        : 'Only you can use its commands.'

  return (
    <>
      {accessSentences(grant, source.name, chats).map((s) => (
        <p key={s}>{s}</p>
      ))}
      {grant.capabilities.includes('events.commands') && <p>{who}</p>}
      {grant.capabilities.includes('send.start') && (
        <p>{grant.ask_first ? 'It asks you before it starts a conversation.' : 'It starts conversations without asking you.'}</p>
      )}
      {full && <FullAccessWarning />}
    </>
  )
}

type ReviewProps = { name: string; manifest: Manifest; grant?: GrantChoice; source?: Source; full: boolean }

function Review({ name, manifest, grant, source, full }: ReviewProps) {
  return (
    <div className="flex flex-col gap-2 text-sm leading-5 break-words text-ink-2">
      <p className="text-[15px] font-semibold text-ink">{name}</p>
      {manifest.description && <p className="whitespace-pre-wrap text-muted">{manifest.description}</p>}
      {manifest.commands.length > 0 && <p>Its commands: {manifest.commands.map((c) => c.name).join(', ')}.</p>}
      {grant && source ? <Access grant={grant} source={source} full={full} /> : <p>It gets no access to any account yet.</p>}
    </div>
  )
}

const STEPS = { what: 'What it is', where: 'Where and what', review: 'Review', code: 'Confirm it is you', key: '' }

export function NewIntegrationDialog({ onClose }: { onClose: () => void }) {
  const sources = useSources()
  const create = useCreateIntegration()
  const flow = useWithCode((body: CreateIntegrationRequest) => create.mutateAsync(body))
  const [step, setStep] = useState<'what' | 'where' | 'review'>('what')
  const [draft, setDraft] = useState(emptyManifest)
  const [grant, setGrant] = useState(emptyGrant)
  const content = useRef<HTMLDivElement>(null)

  const made = create.data
  const screen = made ? 'key' : flow.code.open ? 'code' : step
  const accounts = sources.data && grantable(sources.data)
  // Without an account there is nothing to choose, and it is created with no access.
  const source = accounts?.find((s) => s.id === grant.source_id)
  const choice = source && grantChoice(grant, draft.manifest)
  const grantStep = accounts?.length ? (source ? grantProblem(grant, draft.manifest) : 'Choose an account.') : undefined
  const problem = step === 'what' ? manifestProblem(draft) : step === 'where' ? grantStep : undefined
  const blocked = step === 'what' ? !!pasteError(draft) || !!problem : !accounts || !!problem
  // The server creates nothing without a code.
  const maybeMade = unsure(create.error, create.variables?.code)

  // Each step starts at its top and where it is read from; the code and key steps place their own focus.
  useEffect(() => {
    if (screen === 'what') content.current?.querySelector('textarea')?.focus()
    else if (screen === 'where' || screen === 'review') content.current?.focus()
    // The dialog's body scrolls, and it is the same one for every step.
    const scroller = content.current?.parentElement
    if (scroller) scroller.scrollTop = 0
  }, [screen])

  function submit() {
    flow.send({
      name: draft.name.trim(),
      manifest: draft.manifest,
      grants: source && choice ? [{ source_id: source.id, ...choice }] : [],
    })
  }

  function back(to: 'what' | 'where') {
    flow.code.cancel()
    setStep(to)
  }

  const footer =
    screen === 'what' || screen === 'where' || screen === 'review' ? (
      <>
        {screen !== 'review' && problem && <span className="mr-auto text-[12.5px] text-muted">{problem}</span>}
        {screen === 'review' && flow.error && (
          <p role="alert" className="w-full text-[13px] break-words text-accent-ink first-letter:uppercase">
            {flow.error}
            {maybeMade && ' The integration may already exist: look at the list before trying again. A new key can be issued from it.'}
          </p>
        )}
        {screen === 'what' ? (
          <Button onClick={onClose}>Cancel</Button>
        ) : (
          <Button disabled={flow.pending} onClick={() => back(screen === 'where' ? 'what' : 'where')}>
            Back
          </Button>
        )}
        {screen === 'review' ? (
          <Button variant="primary" disabled={flow.pending} onClick={submit}>
            Create integration
          </Button>
        ) : (
          <Button variant="primary" disabled={blocked} onClick={() => setStep(screen === 'what' ? 'where' : 'review')}>
            Next
          </Button>
        )}
      </>
    ) : undefined

  return (
    <Dialog
      open
      size="lg"
      // The key cannot be shown again, and a request on its way may be bringing it.
      onClose={made || flow.pending ? undefined : onClose}
      title={made ? 'Copy the key now' : 'New integration'}
      description={STEPS[screen] || undefined}
      footer={footer}
    >
      <div ref={content} tabIndex={-1} className="flex flex-col gap-[18px] outline-none">
        {screen === 'what' && (
          <ManifestForm
            value={draft}
            onChange={(next) => {
              // A preset stands for what it chose among what is asked for.
              if (!sameSet(draft.manifest.capabilities, next.manifest.capabilities)) setGrant((g) => ({ ...g, preset: undefined }))
              setDraft(next)
            }}
          />
        )}
        {screen === 'where' &&
          (sources.data ? (
            <GrantForm manifest={draft.manifest} sources={sources.data} value={grant} onChange={setGrant} />
          ) : sources.isError ? (
            <AccountsError onRetry={() => sources.refetch()} />
          ) : (
            <Skeleton className="h-40" />
          ))}
        {screen === 'review' && (
          <Review name={draft.name.trim()} manifest={draft.manifest} grant={choice} source={source} full={warnsFullAccess(grant, draft.manifest)} />
        )}
        {screen === 'code' && <CodeStep error={flow.code.error} pending={flow.pending} onSubmit={flow.code.submit} onCancel={flow.code.cancel} />}
        {made && (
          <SecretStep
            name={made.integration.name}
            secret={made.secret}
            onDone={() => {
              create.reset()
              onClose()
            }}
          />
        )}
      </div>
    </Dialog>
  )
}

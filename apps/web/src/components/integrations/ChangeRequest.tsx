import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import type { Source } from '@/api/client'
import { useDecideChange } from '@/api/queries'
import type { DecideChangeRequest, Integration } from '@/api/types/api'
import type { Manifest } from '@/api/types/integrations'
import { Button } from '@/components/ui/Button'
import { capabilityLabel, changes } from '@/lib/integrations'
import { CodeStep } from './CodeStep'
import { Failure } from './parts'
import { useWithCode } from './useWithCode'

const and = new Intl.ListFormat('en')

const NEW_COMMANDS = 'New commands work at once on the accounts that receive commands.'

const addsCommands = (from: Manifest, to: Manifest) => to.commands.some((c) => !from.commands.some((old) => old.name === c.name))

// givenBack says, per account, what a request adds that the account still holds from before: approving turns it on
// there without anything else.
function givenBack({ manifest, grants }: Integration, next: Manifest, verb: 'gets' | 'got', sources?: Source[]) {
  const added = next.capabilities.filter((c) => !manifest.capabilities.includes(c))
  return grants.flatMap((g) => {
    // Starting conversations goes last, so that "without asking first" reads as being about it.
    const had = added.filter((c) => g.capabilities.includes(c)).sort((a, b) => Number(a === 'send.start') - Number(b === 'send.start'))
    if (!had.length) return []
    const account = accountName(g.source_id, sources) ?? 'An account'
    const unasked = had.includes('send.start') && !g.ask_first ? ', without asking first' : ''
    return [{ source: g.source_id, text: `${account} ${verb} ${and.format(had.map(capabilityLabel))} back${unasked}.` }]
  })
}

const accountName = (id: number, sources?: Source[]) => sources?.find((s) => s.id === id)?.name

// otherUsers says, per account, who besides the owner gets to use the commands a request brings.
function otherUsers({ manifest, grants }: Integration, next: Manifest, sources?: Source[]) {
  // A request that starts receiving commands adds them all, so this covers a restored capability too.
  if (!addsCommands(manifest, next)) return []
  return grants.flatMap((g) => {
    if (!g.capabilities.includes('events.commands') || g.commands_from === 'owner') return []
    const account = accountName(g.source_id, sources) ?? 'an account'
    const text = g.commands_from === 'anyone' ? `Anyone in the chats of ${account} can use them.` : `You and the people chosen on ${account} can use them.`
    return [{ source: g.source_id, text }]
  })
}

function approvedNotice(integration: Integration, seen: Manifest, sources?: Source[]) {
  const { manifest, grants } = integration
  const widens = seen.capabilities.some((c) => !manifest.capabilities.includes(c))
  return [
    'Approved.',
    ...givenBack(integration, seen, 'got', sources).map((b) => b.text),
    addsCommands(manifest, seen) && NEW_COMMANDS,
    widens &&
      (grants.length
        ? "The accounts' permissions did not change by themselves: to turn on a new permission, use Edit next to an account under Permissions."
        : 'It has no access to any account yet: give it with Add account under Permissions.'),
  ]
    .filter(Boolean)
    .join(' ')
}

// Entries are a change's capabilities and commands, each as its own line.
function Entries({ title, ids, manifest }: { title: string; ids: string[]; manifest: Manifest }) {
  return (
    <Group title={title} empty={!ids.length}>
      {ids.map((id) => {
        const command = manifest.commands.find((c) => c.name === id)
        return (
          <li key={id} className="flex min-w-0 flex-col break-words">
            <span className={command ? 'font-mono text-[13px]' : 'text-[13.5px] font-medium'}>{command ? command.name : capabilityLabel(id)}</span>
            {command?.help && <span className="text-[12.5px] text-ink-3">{command.help}</span>}
          </li>
        )
      })}
    </Group>
  )
}

function Group({ title, empty, children }: { title: string; empty: boolean; children: ReactNode }) {
  const id = useId()
  if (empty) return null
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <h4 id={id} className="text-[12.5px] font-medium text-muted">
        {title}
      </h4>
      <ul aria-labelledby={id} className="flex flex-col gap-2">
        {children}
      </ul>
    </div>
  )
}

function Wording({ when, text }: { when: string; text: string }) {
  return (
    <span className="text-[13px] leading-[18px]">
      <span className="text-muted">{when}: </span>
      <span className="whitespace-pre-wrap text-ink-2">{text || '(nothing)'}</span>
    </span>
  )
}

type Props = {
  integration: Integration
  // pending is the request on screen, and the only one an approval can be for.
  pending: Manifest
  sources?: Source[]
  // changed says it replaced one the owner was reading.
  changed: boolean
  // onAnswering says the owner's own answer is on its way, or that it was refused.
  onAnswering: (answering: boolean) => void
  onDecided: (notice: string) => void
}

export function ChangeRequest({ integration, pending, sources, changed, onAnswering, onDecided }: Props) {
  const titleId = useId()
  const card = useRef<HTMLElement>(null)
  const decide = useDecideChange()
  const flow = useWithCode(async ({ approve, ...body }: DecideChangeRequest & { approve: boolean }) => {
    const notice = approve ? approvedNotice(integration, body.seen, sources) : 'Rejected. Nothing changed.'
    onAnswering(true)
    try {
      await decide.mutateAsync({ id: integration.id, approve, body })
    } catch (e) {
      onAnswering(false)
      throw e
    }
    onDecided(notice)
  })
  // A newer request appears where the old one was, so its buttons wait until the owner says they have read it.
  const [read, setRead] = useState(false)
  const held = changed && !read
  const { added, removed, changed: reworded } = changes(integration.manifest, pending)

  // The card it replaced may have held the focus.
  useEffect(() => {
    if (changed && document.activeElement === document.body) card.current?.focus()
  }, [changed])
  const help = (m: Manifest, name: string) => (name === 'description' ? m.description : (m.commands.find((c) => c.name === name)?.help ?? ''))

  return (
    <section
      ref={card}
      tabIndex={-1}
      aria-labelledby={titleId}
      className="flex min-w-0 flex-col gap-3.5 rounded-2xl border border-accent/35 bg-accent/8 p-4 outline-none"
    >
      <h3 id={titleId} className="text-[15px] font-semibold text-accent-ink">
        It asks for changes
      </h3>
      {changed && (
        <div className="flex flex-wrap items-center gap-2.5">
          <p role="status" className="text-[13px] font-medium text-accent-ink">
            It changed while you were reading. This is the new request.
          </p>
          {held && (
            <Button
              size="sm"
              onClick={() => {
                setRead(true)
                card.current?.focus()
              }}
            >
              I have read it
            </Button>
          )}
        </div>
      )}
      <Entries title="Added" ids={added} manifest={pending} />
      <Entries title="Removed" ids={removed} manifest={integration.manifest} />
      <Group title="Reworded" empty={!reworded.length}>
        {reworded.map((name) => (
          <li key={name} className="flex min-w-0 flex-col break-words">
            <span className={name === 'description' ? 'text-[13.5px] font-medium' : 'font-mono text-[13px]'}>
              {name === 'description' ? 'Description' : name}
            </span>
            <Wording when="Before" text={help(integration.manifest, name)} />
            <Wording when="Now" text={help(pending, name)} />
          </li>
        ))}
      </Group>
      {givenBack(integration, pending, 'gets', sources).map((b) => (
        <p key={b.source} className="text-[13px] leading-[18px] font-medium break-words">
          {b.text}
        </p>
      ))}
      {addsCommands(integration.manifest, pending) && <p className="text-[12.5px] leading-[17px] text-ink-3">{NEW_COMMANDS}</p>}
      {otherUsers(integration, pending, sources).map((u) => (
        <p key={u.source} className="text-[13px] leading-[18px] font-medium break-words">
          {u.text}
        </p>
      ))}
      {flow.error && <Failure>{flow.error}</Failure>}
      {flow.code.open ? (
        <CodeStep
          error={flow.code.error}
          pending={flow.pending}
          onSubmit={flow.code.submit}
          onCancel={() => {
            flow.code.cancel()
            card.current?.focus()
          }}
        />
      ) : (
        <div className="flex flex-wrap justify-end gap-2.5">
          <Button disabled={held || flow.pending} onClick={() => flow.send({ approve: false, seen: pending })}>
            Reject
          </Button>
          <Button variant="primary" disabled={held || flow.pending} onClick={() => flow.send({ approve: true, seen: pending })}>
            Approve
          </Button>
        </div>
      )}
    </section>
  )
}

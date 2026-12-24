import { ArrowLeft, Pause, Play, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router'
import { ApiError, type Source } from '@/api/client'
import { useRemoveBot, useRemoveGrant, useRevokeKeys, useSetGrant, useSources } from '@/api/queries'
import type { GrantRequest, Integration, IntegrationGrant } from '@/api/types/api'
import type { Manifest } from '@/api/types/integrations'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Skeleton } from '@/components/ui/Empty'
import { useToast } from '@/components/ui/toast-context'
import { capabilityLabel, deleteWarning, grantSummary, isFullAccess } from '@/lib/integrations'
import { ActivityList } from './ActivityList'
import { Approvals } from './Approvals'
import { BotAccount, TokenForm } from './BotAccount'
import { ChangeRequest } from './ChangeRequest'
import { CodeStep } from './CodeStep'
import { emptyGrant, grantable, grantChoice, grantProblem, manifestFor, withBot, withSendable, type GrantDraft } from './drafts'
import { GrantForm } from './GrantForm'
import { KeysPanel, NewKey } from './KeysPanel'
import { LimitsForm } from './LimitsForm'
import { AccountsError, Confirm, Failure, Focused, Notice, Section } from './parts'
import { useBotLink } from './useBotLink'
import { useWithCode } from './useWithCode'

type View =
  | { kind: 'overview' | 'limits' | 'new-key' | 'revoke' | 'delete' | 'bot-token' }
  | { kind: 'grant'; source?: number }
  | { kind: 'remove'; source: number; account: string }
  | { kind: 'remove-bot'; account: string }

const manifestKey = (m?: Manifest | null) =>
  m ? JSON.stringify([m.description, [...m.capabilities].sort(), m.commands.map((c) => [c.name, c.help]).sort()]) : ''

const and = new Intl.ListFormat('en')

// useReadRequest notices what happens to a change request while the owner reads it, wherever they are in the sheet:
// another one takes its place, or it goes away without their answer.
function useReadRequest(pending?: Manifest | null) {
  const key = manifestKey(pending)
  // answering is the request the owner's answer is sent for, and answered the one it was accepted for.
  const [read, setRead] = useState({ key, answering: '', answered: '', changed: false })
  // Another request replaces the one on screen, also while the owner's answer to that one is on its way.
  if (key && key !== read.key) setRead({ ...read, key, changed: read.key !== '' })
  // The owner's own answer took it away, so whatever comes next is a new request.
  else if (!key && read.key && read.key === read.answered) setRead({ key: '', answering: '', answered: '', changed: false })
  return {
    key,
    changed: read.changed,
    gone: !key && read.key !== '' && read.key !== read.answering,
    answering: (yes: boolean) => setRead((r) => ({ ...r, answering: yes ? r.key : '' })),
    answered: () => setRead((r) => ({ ...r, answered: r.answering })),
  }
}

// What the server holds for one account; its lists come sorted.
const grantKey = (g?: IntegrationGrant) => (g ? JSON.stringify([g.all_chats, g.chats, g.capabilities, g.commands_from, g.people, g.ask_first]) : '')

type EditorProps = { integration: Integration; sources: Source[]; source?: number; onSaved: () => void }

// GrantEditor starts over when the access it edits is changed elsewhere, so that saving does not bring back, unseen,
// what was taken away there.
function GrantEditor(props: EditorProps) {
  const key = grantKey(props.integration.grants.find((g) => g.source_id === props.source))
  const [from, setFrom] = useState({ key, restarts: 0 })
  if (key !== from.key) setFrom({ key, restarts: from.restarts + 1 })
  return <GrantFields key={from.restarts} {...props} restarted={from.restarts > 0} />
}

// GrantFields changes what it has on one account, or gives it one more when no source is named.
function GrantFields({ integration: { id, manifest, grants }, sources, source, onSaved, restarted }: EditorProps & { restarted: boolean }) {
  const [draft, setDraft] = useState<GrantDraft>(() => grants.find((g) => g.source_id === source) ?? emptyGrant)
  const save = useSetGrant()
  const flow = useWithCode(async ({ account, ...body }: GrantRequest & { account: number }) => {
    await save.mutateAsync({ id, source: account, body })
    onSaved()
  })
  const offered = source === undefined ? sources.filter((s) => !grants.some((g) => g.source_id === s.id)) : sources
  const chosen = offered.find((s) => s.id === draft.source_id)
  const problem = chosen ? grantProblem(draft, manifestFor(manifest, chosen)) : 'Choose an account.'
  const held = grants.find((g) => g.source_id === source)?.capabilities ?? []
  const asked = held.filter((c) => manifest.capabilities.includes(c))
  const unasked = held.filter((c) => !asked.includes(c))
  // Still asked for, but dropped along with the only way it had of being sent.
  const carried = asked.filter((c) => !withSendable(asked).includes(c))

  if (flow.code.open) return <CodeStep error={flow.code.error} pending={flow.pending} onSubmit={flow.code.submit} onCancel={flow.code.cancel} />

  return (
    <Focused>
      {restarted && <Notice>Its access was changed elsewhere, so this starts again from what is saved now.</Notice>}
      <GrantForm manifest={manifest} sources={offered} value={draft} onChange={setDraft} lockSource={source !== undefined} integration={id} />
      {unasked.length > 0 && (
        <p className="text-[13px] leading-[18px] text-accent-ink">
          Saving also removes {and.format(unasked.map(capabilityLabel))}, which the program no longer asks for.
          {carried.length > 0 && ` ${and.format(carried.map(capabilityLabel))} goes too, with nothing left to send it with.`}
        </p>
      )}
      {flow.error && <Failure>{flow.error}</Failure>}
      <div className="flex flex-wrap items-center justify-end gap-2.5">
        {problem && <span className="mr-auto text-[12.5px] text-muted">{problem}</span>}
        <Button
          variant="primary"
          disabled={!!problem || flow.pending}
          onClick={() => chosen && flow.send({ account: chosen.id, ...grantChoice(draft, manifestFor(manifest, chosen)) })}
        >
          Save access
        </Button>
      </div>
    </Focused>
  )
}

type PermissionsProps = { integration: Integration; sources: ReturnType<typeof useSources>; go: (view: View) => void }

function Permissions({ integration: { manifest, grants, bot }, sources, go }: PermissionsProps) {
  const all = sources.data && withBot(sources.data, bot)
  const accounts = all && grantable(all)
  return (
    <Section title="Permissions">
      {!all ? (
        sources.isError ? (
          <AccountsError onRetry={() => sources.refetch()} />
        ) : (
          <Skeleton className="h-16" />
        )
      ) : (
        <>
          {!grants.length && <p className="text-[13px] text-ink-2">No access to any account.</p>}
          {grants.map((g) => {
            const source = all.find((s) => s.id === g.source_id)
            const account = source?.name ?? 'Removed account'
            return (
              <div key={g.source_id} className="flex flex-col gap-2 rounded-xl border border-line-2 px-3 py-2.5">
                <span className="text-[13px] leading-[18px] break-words">{grantSummary(g, manifest, source)}</span>
                {isFullAccess(g, manifest) && <span className="text-xs text-accent-ink">Full access</span>}
                <span className="flex flex-wrap gap-2">
                  {source && (
                    <Button size="sm" aria-label={`Edit access to ${account}`} onClick={() => go({ kind: 'grant', source: g.source_id })}>
                      Edit
                    </Button>
                  )}
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={`Remove access to ${account}`}
                    onClick={() => go({ kind: 'remove', source: g.source_id, account })}
                  >
                    Remove
                  </Button>
                </span>
              </div>
            )
          })}
          {accounts?.some((s) => !grants.some((g) => g.source_id === s.id)) && (
            <Button size="sm" className="self-start" onClick={() => go({ kind: 'grant' })}>
              Add account
            </Button>
          )}
          {!accounts?.length && (
            <p className="text-[13px] text-muted">
              Link a WhatsApp or Telegram account in{' '}
              <Link to="/sources" className="underline underline-offset-2 hover:text-ink">
                Sources
              </Link>{' '}
              to give it access.
            </p>
          )}
        </>
      )}
    </Section>
  )
}

const TITLES = { limits: 'Limits', 'new-key': 'New key', revoke: 'Revoke all keys?', 'bot-token': 'Replace token' }

type Props = { integration: Integration; onClose: () => void; onTogglePause: () => void; onDelete: () => void }

// IntegrationSheet is everything about one integration. Its steps replace the content, so that no second dialog
// shares its Escape key.
export function IntegrationSheet({ integration, onClose, onTogglePause, onDelete }: Props) {
  const { id, name, manifest, pending, paused, pause_reason, limits, bot } = integration
  const sources = useSources()
  const accounts = sources.data && withBot(sources.data, bot)
  const removeGrant = useRemoveGrant()
  const removeBot = useRemoveBot()
  const botLink = useBotLink(bot)
  const revoke = useRevokeKeys()
  const toast = useToast()
  const read = useReadRequest(pending)
  const [view, setView] = useState<View>({ kind: 'overview' })
  const [notice, setNotice] = useState('')
  const [locked, setLocked] = useState(false)

  // A step about access that was removed elsewhere has nothing left to act on. The sheet's own removal also takes
  // it away, and says so itself.
  const missing = (source: number) => !integration.grants.some((g) => g.source_id === source)
  const lost =
    view.kind === 'grant' && view.source !== undefined && missing(view.source)
      ? 'edit'
      : view.kind === 'remove' && missing(view.source) && !(removeGrant.variables?.source === view.source && !removeGrant.isError)
        ? 'remove'
        : undefined
  if (lost) {
    setNotice(`Its access to that account was removed, so there is nothing left to ${lost}.`)
    setView({ kind: 'overview' })
  }

  // The same for its bot, which can be removed elsewhere while a step about it is open.
  if ((view.kind === 'bot-token' || view.kind === 'remove-bot') && !bot && !(removeBot.variables === id && !removeBot.isError)) {
    setNotice('Its bot was removed, so there is nothing left to do with it.')
    setView({ kind: 'overview' })
  }

  function go(next: View) {
    removeGrant.reset()
    removeBot.reset()
    setNotice('')
    setView(next)
  }
  const back = () => go({ kind: 'overview' })
  // A save can be answered after its step was left, and must not then take the owner out of another one.
  const done = (step: View['kind'], said: string) => {
    toast.show(said)
    setView((v) => (v.kind === step ? { kind: 'overview' } : v))
  }
  // Said in a toast, which is still there when the owner has left the step.
  const failed = (what: string) => (e: Error) =>
    toast.show(`Could not ${what}: ${e instanceof ApiError ? e.message : 'could not reach the server.'}`, { tone: 'error' })

  const title =
    view.kind === 'grant'
      ? view.source === undefined
        ? 'Add account'
        : 'Edit access'
      : view.kind === 'remove'
        ? `Remove its access to ${view.account}?`
        : view.kind === 'remove-bot'
          ? `Remove ${view.account}?`
          : view.kind === 'delete'
            ? `Delete ${name}?`
            : view.kind !== 'overview' && TITLES[view.kind]
  const Toggle = paused ? Play : Pause

  return (
    <Dialog
      open
      side
      onClose={locked ? undefined : onClose}
      title={name}
      header={
        <span aria-hidden className="text-lg leading-6 font-semibold break-words">
          {name}
        </span>
      }
      footer={
        view.kind === 'overview' && (
          <>
            <Button variant="ghost" className="mr-auto text-accent-ink" onClick={() => go({ kind: 'delete' })}>
              <Trash2 aria-hidden className="size-4" /> Delete
            </Button>
            <Button onClick={onTogglePause}>
              <Toggle aria-hidden className="size-4" /> {paused ? 'Resume' : 'Pause'}
            </Button>
          </>
        )
      }
    >
      {view.kind === 'overview' ? (
        <Focused key="overview" data-autofocus>
          <Approvals integrationId={id} />
          {pending && (
            <ChangeRequest
              // A newer request starts over: a code typed for the old one must not approve it.
              key={read.key}
              integration={integration}
              pending={pending}
              sources={accounts}
              changed={read.changed}
              onAnswering={read.answering}
              onDecided={(said) => {
                read.answered()
                setNotice(said)
              }}
            />
          )}
          {read.gone && <Notice>The request is no longer waiting: it was withdrawn, or already answered.</Notice>}
          {notice && <Notice key={notice}>{notice}</Notice>}
          {paused && <p className="text-[13px] break-words text-accent-ink">{pause_reason ? `Paused: ${pause_reason}` : 'Paused'}</p>}
          {manifest.description && <p className="text-sm leading-5 break-words whitespace-pre-wrap text-ink-2">{manifest.description}</p>}
          {manifest.commands.length > 0 && (
            <ul aria-label="Commands" className="flex flex-col gap-1">
              {manifest.commands.map((c) => (
                <li key={c.name} className="text-[13px] break-words text-muted">
                  <span className="font-mono text-ink-2">{c.name}</span> {c.help}
                </li>
              ))}
            </ul>
          )}
          <Permissions integration={integration} sources={sources} go={go} />
          <BotAccount
            integration={integration}
            link={botLink}
            onReplace={() => go({ kind: 'bot-token' })}
            onRemove={(account) => go({ kind: 'remove-bot', account })}
          />
          <Section title="Limits">
            <p className="text-[13px] leading-[18px] text-ink-2">
              Messages: {limits.per_minute} a minute, {limits.per_day} a day, {limits.per_chat_minute} a minute to one chat. New chats:{' '}
              {limits.new_chats_per_hour} an hour.
            </p>
            <Button size="sm" className="self-start" onClick={() => go({ kind: 'limits' })}>
              Edit limits
            </Button>
          </Section>
          <KeysPanel integration={integration} onNew={() => go({ kind: 'new-key' })} onRevoke={() => go({ kind: 'revoke' })} />
          <ActivityList id={id} sources={accounts} />
        </Focused>
      ) : (
        <Focused key={view.kind}>
          {!locked && (
            <Button size="sm" variant="ghost" className="self-start" onClick={back}>
              <ArrowLeft aria-hidden className="size-4" /> Back
            </Button>
          )}
          <h3 className="text-[15px] font-semibold break-words">{title}</h3>
          {view.kind === 'grant' &&
            (accounts ? (
              <GrantEditor integration={integration} sources={accounts} source={view.source} onSaved={() => done('grant', 'Access saved')} />
            ) : (
              <Skeleton className="h-40" />
            ))}
          {view.kind === 'remove' && (
            <Confirm
              label="Remove access"
              pending={removeGrant.isPending}
              onConfirm={() => removeGrant.mutateAsync({ id, source: view.source }).then(() => done('remove', 'Access removed'), failed('remove the access'))}
            >
              It can no longer receive or send anything on this account. Giving it access again needs a code.
            </Confirm>
          )}
          {view.kind === 'bot-token' && (
            <TokenForm
              id={id}
              replacing
              onSaved={(answer) => {
                botLink.start(answer.start)
                done('bot-token', 'Token replaced')
              }}
            />
          )}
          {view.kind === 'remove-bot' && (
            <Confirm
              label="Remove bot"
              pending={removeBot.isPending}
              onConfirm={() => removeBot.mutateAsync(id).then(() => done('remove-bot', 'Bot removed'), failed('remove the bot'))}
            >
              Fidus forgets its token, who is connected to it, its chats and the access this integration has through it. The bot itself stays in Telegram.
            </Confirm>
          )}
          {view.kind === 'limits' && <LimitsForm integration={integration} onSaved={() => done('limits', 'Limits saved')} />}
          {view.kind === 'new-key' && <NewKey integration={integration} onLock={setLocked} onDone={back} />}
          {view.kind === 'revoke' && (
            <Confirm
              label="Revoke keys"
              pending={revoke.isPending}
              onConfirm={() => revoke.mutateAsync(id).then(() => done('revoke', 'Keys revoked'), failed('revoke the keys'))}
            >
              The program can no longer connect until you give it a new key.
            </Confirm>
          )}
          {view.kind === 'delete' && (
            <Confirm label="Delete integration" onConfirm={onDelete}>
              {deleteWarning(integration)}
            </Confirm>
          )}
        </Focused>
      )}
    </Dialog>
  )
}

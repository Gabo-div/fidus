import { useQueryClient } from '@tanstack/react-query'
import type { api, Source } from '@/api/client'
import { keys, useIntegrationLog } from '@/api/queries'
import type { IntegrationLogEntry } from '@/api/types/api'
import { Button } from '@/components/ui/Button'
import { Skeleton } from '@/components/ui/Empty'
import { formatDue } from '@/lib/dates'
import { Failure, Section } from './parts'

// What the server writes in the log of an integration, besides what a program asks to do.
const EVENTS: Record<string, string> = {
  created: 'Created',
  deleted: 'Deleted',
  paused: 'Paused',
  resumed: 'Resumed',
  all_paused: 'All integrations paused',
  all_resumed: 'All integrations resumed',
  limits_changed: 'Limits changed',
  change_requested: 'It asked for changes',
  change_withdrawn: 'It stopped asking for changes',
  change_approved: 'Changes approved',
  change_rejected: 'Changes rejected',
  key_issued: 'New key issued',
  keys_revoked: 'All keys revoked',
  granted: 'Access to an account saved',
  grant_removed: 'Access to an account removed',
  bot_set: 'Its bot account was set',
  bot_linked: 'You connected yourself to its bot',
  bot_removed: 'Its bot account was removed',
  bot_start_code: 'New link to connect to its bot',
}

// What writes to an account is finished later, so "ok" says it happened; for the reads it says it was allowed.
const CALLS: Record<string, { to: string; results: Record<string, string> }> = {
  send: {
    to: 'send a message',
    results: {
      asked: 'Asked you before sending a message',
      approved: 'You approved a message',
      rejected: 'You refused a message',
      expired: 'A message expired before you answered',
      ok: 'Sent a message',
      reserved: 'A send has not finished',
      unknown: 'Fidus cannot tell whether a message was sent',
      failed: 'A message could not be sent',
    },
  },
  confirmation: {
    to: 'ask for a confirmation',
    results: {
      asked: 'Asked you for a confirmation',
      approved: 'You approved what it asked to do',
      rejected: 'You refused what it asked to do',
      expired: 'A confirmation expired',
    },
  },
  delivered: { to: 'receive a message', results: { ok: 'Received a message' } },
  react: {
    to: 'react to a message',
    results: {
      ok: 'Reacted to a message',
      reserved: 'A reaction has not finished',
      unknown: 'Fidus cannot tell whether a reaction was made',
      failed: 'A reaction could not be made',
    },
  },
  edit_own: {
    to: 'edit or delete one of its messages',
    results: {
      ok: 'Edited or deleted one of its messages',
      reserved: 'An edit or deletion has not finished',
      unknown: 'Fidus cannot tell whether a message was edited or deleted',
      failed: 'A message could not be edited or deleted',
    },
  },
  read_history: { to: 'read older messages', results: { ok: 'Allowed to read older messages' } },
  read_file: { to: 'download a file', results: { ok: 'Allowed to download a file' } },
  upload: { to: 'upload a file', results: {} },
  list_chats: { to: 'list its chats', results: {} },
}

const NO_ACCOUNT = ['list_chats', 'upload', 'confirmation']

const REFUSALS: Record<string, string> = {
  paused: 'it was paused',
  source_off: 'the account was paused or not connected',
  chat_not_granted: 'it has no access to that chat',
  capability: 'it does not have that permission',
  expired: 'the 10 minutes to reply had passed',
  rate: 'it reached a limit per minute',
  daily: 'it reached its limit per day',
  source_rate: 'the account reached its limit per minute for all integrations together',
  new_chats: 'it reached its limit of new chats per hour',
  approval: 'it needed your approval first',
  approvals: 'too many requests were already waiting',
}

// Why older messages were not read.
const READ_FAILURES: Record<string, string> = {
  timeout: 'the platform did not answer in time',
  'not connected': 'the account was not connected',
  platform: 'the platform would not give them',
  database: 'Fidus could not read its own data',
}

// What ends something that waits for the owner before they answer.
const DROPPED: Record<string, string> = { paused: 'it was paused', restart: 'Fidus restarted', shutdown: 'Fidus was stopped' }
const WAITED: Record<string, string> = { send: 'A message', confirmation: 'A confirmation' }

function sentence({ action, result, reason }: IntegrationLogEntry) {
  const call = CALLS[action]
  if (!call) {
    const event = EVENTS[action] ?? action
    return reason ? `${event}: ${reason}` : event
  }
  if (result === 'refused') {
    // Confirmations are limited by the hour.
    const why = action === 'confirmation' && reason === 'rate' ? 'it reached its limit of confirmations per hour' : (REFUSALS[reason] ?? reason)
    return `Not allowed to ${call.to}: ${why}`
  }
  if (action === 'read_history' && result === 'failed') {
    const why = READ_FAILURES[reason]
    return why ? `Older messages could not be read: ${why}` : 'Older messages could not be read'
  }
  // A send that started a chat keeps "first" before the reason.
  const dropped = DROPPED[reason.replace(/^first /, '')]
  if (dropped && WAITED[action] && (result === 'expired' || result === 'failed')) return `${WAITED[action]} was dropped: ${dropped}`
  const done = call.results[result] ?? `${action}: ${result}`
  // "first" marks the send that opened a conversation.
  return reason === 'first' && result === 'ok' ? `${done}, starting a conversation` : done
}

export function ActivityList({ id, sources }: { id: number; sources?: Source[] }) {
  const log = useIntegrationLog(id)
  const client = useQueryClient()

  function where({ action, source_id, chat_ref, chat_name, at }: IntegrationLogEntry) {
    // The log forgets which account it was once that one is deleted.
    // Listing chats, uploading a file or asking for a confirmation is not about one account.
    const aboutOne = (action in CALLS && !NO_ACCOUNT.includes(action)) || action === 'granted' || action === 'grant_removed'
    const account = source_id == null ? aboutOne && 'Removed account' : sources && (sources.find((s) => s.id === source_id)?.name ?? 'Removed account')
    // Named from what is already loaded, and left out otherwise: a ref says nothing to the owner.
    const listed = source_id == null ? undefined : client.getQueryData<Awaited<ReturnType<typeof api.sourceChats>>>(keys.chats(source_id))
    const chat = chat_name || (chat_ref && listed?.chats.find((c) => c.ref === chat_ref)?.name)
    return [account, chat, formatDue(at)].filter(Boolean).join(' · ')
  }

  return (
    <Section title="Activity">
      {log.isPending ? (
        <Skeleton className="h-24" />
      ) : !log.data ? (
        <div className="flex flex-wrap items-center gap-3">
          <Failure>Could not load the activity.</Failure>
          <Button size="sm" onClick={() => log.refetch()}>
            Retry
          </Button>
        </div>
      ) : !log.data.length ? (
        <p className="text-[13px] text-muted">Nothing yet.</p>
      ) : (
        <ul aria-label="Activity" className="flex flex-col">
          {log.data.map((e) => (
            <li key={e.id} className="flex flex-col border-b border-line py-2 break-words last:border-0">
              <span className="text-[13.5px]">{sentence(e)}</span>
              <span className="text-xs text-muted">{where(e)}</span>
            </li>
          ))}
        </ul>
      )}
    </Section>
  )
}

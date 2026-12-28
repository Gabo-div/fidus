import { useId } from 'react'
import { Link } from 'react-router'
import type { Source } from '@/api/client'
import { useSourceChats } from '@/api/queries'
import type { Manifest } from '@/api/types/integrations'
import { BrandIcon } from '@/components/brand/Brand'
import { ChatPicker } from '@/components/sources/ChatPicker'
import { useChatListing } from '@/components/sources/useChatListing'
import { SOURCE_KINDS } from '@/components/tasks/sourceMeta'
import { Button } from '@/components/ui/Button'
import { Field } from '@/components/ui/Field'
import { Select } from '@/components/ui/Select'
import { Switch } from '@/components/ui/Switch'
import { PRESETS } from '@/lib/integrations'
import { Capabilities, Choice, legend } from './Choice'
import { canSend, grantable, grantChoice, manifestFor, MAX_CHATS, presetCapabilities, toggled, warnsFullAccess, withSendable, type GrantDraft } from './drafts'
import { FullAccessWarning } from './FullAccessWarning'
import { GROUP_PRIVACY } from './parts'

const ASK = 'Ask me before it starts a conversation'
const RECEIVES = ['events.commands', 'events.mine', 'events.messages']

const WHO = [
  { value: 'owner', label: 'Only me' },
  { value: 'people', label: 'Me and people I choose' },
  { value: 'anyone', label: 'Anyone in the chats where it works' },
] as const

function state(source: Source) {
  if (!source.enabled) return 'Paused'
  if (source.status === 'connected') return undefined
  return source.status === 'error' ? 'Not working' : 'Disconnected'
}

type ChatsProps = { source: Source; value: GrantDraft; onChange: (v: GrantDraft) => void; people: boolean; botOf?: number }

// Chats chooses the chats it works in and the people who may command it, from one reading of the account's chats.
function Chats({ source, value, onChange, people, botOf }: ChatsProps) {
  const query = useSourceChats(source.id, { botOf })
  // Channels are left out: hardly anyone can write in one.
  const listing = useChatListing(source, { channels: false, botOf })
  // The server refuses a grant that holds one of these.
  const offered = listing.chats?.filter((c) => !query.data?.closed?.includes(c.ref))
  const botInGroup = source.kind === 'telegram_bot' && offered?.some((c) => c.kind === 'group' && value.chats.includes(c.ref))

  if (query.isError && !query.data)
    return (
      <div className="flex flex-wrap items-center gap-3">
        <p className="text-[13px] text-accent-ink">Could not load the chats.</p>
        <Button size="sm" onClick={() => query.refetch()}>
          Retry
        </Button>
      </div>
    )

  return (
    <>
      {!value.all_chats && (
        <fieldset className="flex min-w-0 flex-col gap-2">
          <legend className={legend}>Chats</legend>
          <ChatPicker
            source={source}
            listing={{ ...listing, chats: offered }}
            picked={new Set(value.chats)}
            onToggle={(ref) => onChange({ ...value, chats: toggled(value.chats, ref) })}
            full={value.chats.length >= MAX_CHATS}
          />
          <span className="text-[12.5px] text-muted">
            {value.chats.length} of at most {MAX_CHATS} chosen
          </span>
          {botInGroup && <p className="text-[12.5px] leading-[17px] text-muted">{GROUP_PRIVACY}</p>}
        </fieldset>
      )}
      {people && (
        <fieldset className="flex min-w-0 flex-col gap-2">
          <legend className={legend}>People who may use its commands</legend>
          <ChatPicker
            source={source}
            listing={{ ...listing, chats: offered?.filter((c) => c.kind === 'person') }}
            kinds={['person']}
            picked={new Set(value.people)}
            onToggle={(ref) => onChange({ ...value, people: toggled(value.people, ref) })}
          />
        </fieldset>
      )}
    </>
  )
}

type Props = {
  manifest: Manifest
  sources: Source[]
  value: GrantDraft
  onChange: (v: GrantDraft) => void
  // lockSource keeps the account of a grant that already exists.
  lockSource?: boolean
  // integration is whose bot is among the sources.
  integration?: number
}

// GrantForm chooses what an integration gets on one account.
export function GrantForm({ manifest: asked, sources, value, onChange, lockSource, integration }: Props) {
  // A page may show one form for each account, and their radios must not share a group.
  const id = useId()
  const accounts = grantable(sources)
  const source = accounts.find((s) => s.id === value.source_id)
  const bot = source?.kind === 'telegram_bot'
  const manifest = manifestFor(asked, source)
  const choice = grantChoice(value, manifest)
  const has = (c: string) => choice.capabilities.includes(c)

  if (!accounts.length && !lockSource)
    return (
      <p className="text-sm leading-5 text-ink-2">
        No WhatsApp or Telegram account yet. Link one in{' '}
        <Link to="/sources" className="underline underline-offset-2 hover:text-ink">
          Sources
        </Link>
        , or go on and give it access later.
      </p>
    )

  return (
    <div className="flex flex-col gap-[18px]">
      <Field
        id={`${id}-account`}
        label="Account"
        // Said here too, since a long name cuts the list's own text short.
        hint={[source && state(source) && `${state(source)} now.`, "The program sees the account's name in Fidus."].filter(Boolean).join(' ')}
      >
        <Select
          id={`${id}-account`}
          label="Account"
          disabled={lockSource}
          value={source ? String(source.id) : ''}
          placeholder={lockSource ? 'Removed account' : 'Choose an account'}
          options={accounts.map((s) => ({
            value: String(s.id),
            label: `${s.name} (${SOURCE_KINDS[s.kind].label})`,
            hint: state(s),
            icon: <BrandIcon brand={s.kind} size={16} />,
          }))}
          onChange={(account) => {
            const next = { ...value, source_id: Number(account), chats: [], people: [] }
            const toBot = accounts.some((s) => s.id === next.source_id && s.kind === 'telegram_bot')
            // A bot is never given every chat, so neither that choice nor the preset that makes it is carried over.
            onChange(toBot ? { ...next, all_chats: false, preset: undefined } : next)
          }}
        />
      </Field>
      {source && (
        <>
          {bot ? (
            <p className="text-[12.5px] leading-[17px] text-muted">People and groups that wrote to it appear here. They get nothing until you choose them.</p>
          ) : (
            <div className="flex flex-col gap-2.5">
              <fieldset className="flex min-w-0 flex-col gap-2.5">
                <legend className={legend}>Where it works</legend>
                {[false, true].map((all) => (
                  <Choice
                    key={String(all)}
                    type="radio"
                    name={`${id}-scope`}
                    label={all ? 'Every chat' : 'Only some chats'}
                    hint={all ? 'New ones included.' : undefined}
                    checked={value.all_chats === all}
                    onChange={() => onChange({ ...value, all_chats: all, preset: undefined })}
                  />
                ))}
              </fieldset>
              <p className="text-[12.5px] leading-[17px] text-muted">These chats are separate from the ones Fidus's agents read.</p>
            </div>
          )}
          <fieldset className="flex min-w-0 flex-col gap-2.5">
            <legend className={legend}>Preset</legend>
            {PRESETS.filter((p) => !bot || !p.all_chats).map((p) => {
              const capabilities = presetCapabilities(p, manifest)
              return (
                <Choice
                  key={p.id}
                  type="radio"
                  name={`${id}-preset`}
                  label={p.label}
                  hint={capabilities.length ? p.hint : 'Not available: the program asks for nothing in it.'}
                  disabled={!capabilities.length}
                  checked={value.preset === p.id}
                  onChange={() =>
                    onChange({
                      ...value,
                      preset: p.id,
                      capabilities,
                      all_chats: p.all_chats,
                      chats: p.all_chats ? [] : value.chats,
                      // Full access widens where and what, never who may command it or whether it asks first.
                      ...(p.id === 'full' && { commands_from: 'owner', people: [], ask_first: true }),
                    })
                  }
                />
              )
            })}
          </fieldset>
          {warnsFullAccess(value, manifest) && <FullAccessWarning />}
          {(!value.all_chats || choice.commands_from === 'people') && (
            <Chats
              key={source.id}
              source={source}
              value={value}
              onChange={onChange}
              people={choice.commands_from === 'people'}
              botOf={bot ? integration : undefined}
            />
          )}
          <div role="group" aria-label="Permissions" className="flex flex-col gap-3">
            <span className="text-[15px] font-semibold">Permissions</span>
            <Capabilities
              offered={manifest.capabilities}
              chosen={choice.capabilities}
              disabled={(c) => c === 'send.media' && !canSend(choice.capabilities)}
              onToggle={(c) => onChange({ ...value, capabilities: withSendable(toggled(choice.capabilities, c)), preset: undefined })}
            />
          </div>
          {has('events.commands') && (
            <fieldset className="flex min-w-0 flex-col gap-2.5">
              <legend className={legend}>Who may use its commands</legend>
              {WHO.map((w) => (
                <Choice
                  key={w.value}
                  type="radio"
                  name={`${id}-commands-from`}
                  label={w.label}
                  checked={value.commands_from === w.value}
                  onChange={() => onChange({ ...value, commands_from: w.value })}
                />
              ))}
            </fieldset>
          )}
          {has('send.start') && (
            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between gap-3">
                <span aria-hidden className="text-sm font-medium">
                  {ASK}
                </span>
                <Switch label={ASK} checked={value.ask_first} onChange={(ask_first) => onChange({ ...value, ask_first })} />
              </div>
              <p className="text-[12.5px] leading-[17px] text-muted">
                While it is on, a message that starts a conversation waits in Integrations until you send it, for up to 10 minutes. A reply skips the wait only
                with the permission to reply and within 10 minutes of the message it answers.
                {bot && ' Messages to you never wait.'}
              </p>
            </div>
          )}
          {(has('send.start') || RECEIVES.some(has)) && (
            <p className="text-[12.5px] leading-[17px] text-muted">
              If this program acts on other systems when you write to it, keep commands to yourself, give it one chat of its own, and have it ask for
              confirmations.
            </p>
          )}
        </>
      )}
    </div>
  )
}

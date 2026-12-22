import { AlertTriangle, Copy, KeyRound, Plus, Trash2 } from 'lucide-react'
import { useMemo, useState, type FormEvent } from 'react'
import { ApiError } from '@/api/client'
import { useAccessTokens, useCreateAccessToken, useProviders, useRevokeAccessToken, useSources } from '@/api/queries'
import type { AccessToken, AccessTokenChat, CreatedAccessToken } from '@/api/types/api'
import type { Source } from '@/api/types/sources'
import { BrandTile } from '@/components/brand/Brand'
import { PageHeader } from '@/components/layout/PageHeader'
import { ChatPicker } from '@/components/sources/ChatPicker'
import { useChatListing } from '@/components/sources/useChatListing'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { Switch } from '@/components/ui/Switch'
import { useToast } from '@/components/ui/toast-context'
import { timeAgo } from '@/lib/dates'
import { claudeCommand, configJson } from '@/lib/mcpSnippets'
import { cn } from '@/lib/utils'

const MAX_TOKENS = 20
const MAX_WRITE_CHATS = 50
const COLS = 'grid-cols-[minmax(160px,1.2fr)_minmax(130px,0.9fr)_minmax(150px,1.1fr)_96px_116px_48px]'
const RISK =
  "The outside agent's own provider receives what it reads here, including names and phone numbers. Message text can try to steer an agent that has other tools, so give each agent the narrowest view that works."
const WRITE_RISK =
  'Only enable sending for trusted agents. This token can send messages, media, and reactions or read/download media only on the exact chats chosen below (max 20 write actions/min), is audited in Activity, and cannot be edited after creation.'

const address = () => `${window.location.origin}/mcp`

function created(iso: string) {
  return new Date(iso).toLocaleDateString('en', { month: 'short', day: 'numeric' })
}

function chatKey(sourceId: number, ref: string) {
  return `${sourceId}:${ref}`
}

function CopyButton({ text, what }: { text: string; what: string }) {
  const toast = useToast()
  return (
    <Button
      size="icon-sm"
      variant="ghost"
      aria-label={`Copy ${what}`}
      onClick={() =>
        navigator.clipboard.writeText(text).then(
          () => toast.show(`${what} copied`),
          () => toast.show('Could not copy. Select the text and copy it.', { tone: 'error' }),
        )
      }
    >
      <Copy aria-hidden className="size-3.5" />
    </Button>
  )
}

function Snippet({ id, label, text, rows = 1 }: { id: string; label: string; text: string; rows?: number }) {
  return (
    <Field id={id} label={label}>
      <div className="flex items-start gap-2">
        <textarea
          id={id}
          readOnly
          rows={rows}
          value={text}
          onFocus={(e) => e.currentTarget.select()}
          className="min-w-0 flex-1 resize-none rounded-xl border border-line-2 bg-surface px-3 py-2 font-mono text-[12px] leading-4 text-ink-3"
        />
        <CopyButton text={text} what={label} />
      </div>
    </Field>
  )
}

function SourceChats({ source, picked, onToggle, full }: { source: Source; picked: ReadonlySet<string>; onToggle: (ref: string) => void; full: boolean }) {
  // Nobody can write to a WhatsApp channel through Fidus, so those are not offered.
  const listing = useChatListing(source, { channels: source.kind !== 'whatsapp' })
  return <ChatPicker source={source} listing={listing} picked={picked} onToggle={onToggle} full={full} />
}

// WriteAllowlist picks the chats a token may write to, one source at a time, with the same list as the Sources page.
function WriteAllowlist({
  sources,
  selected,
  shown,
  onShow,
  onToggle,
}: {
  sources: Source[]
  selected: Map<string, AccessTokenChat>
  shown: number | null
  onShow: (sourceId: number) => void
  onToggle: (sourceId: number, ref: string) => void
}) {
  const source = sources.find((s) => s.id === shown) ?? sources[0]
  const refs = (id: number) => [...selected.values()].filter((c) => c.source_id === id).map((c) => c.chat_ref)

  return (
    <fieldset className="flex min-w-0 flex-col gap-2.5">
      <legend className="pb-2.5 text-[13px] font-medium text-ink-3">Which chats may it write to?</legend>
      <div className="grid gap-2 sm:grid-cols-2">
        {sources.map((s) => {
          const on = s.id === source.id
          const count = refs(s.id).length
          return (
            <label
              key={s.id}
              className={cn(
                'flex min-w-0 cursor-pointer items-center gap-3 rounded-[14px] border px-3.5 py-3 has-focus-visible:outline-2 has-focus-visible:outline-ink',
                on ? 'border-[1.5px] border-ink bg-raised' : 'border-line-2 bg-surface',
              )}
            >
              <input type="radio" name="write-source" checked={on} onChange={() => onShow(s.id)} className="sr-only" />
              <BrandTile brand={s.kind} size={36} />
              <span className="flex min-w-0 flex-col gap-0.5">
                <span className="truncate text-sm font-medium">{s.name}</span>
                <span className="text-[12.5px] text-muted">{count === 0 ? 'None chosen' : `${count} chosen`}</span>
              </span>
            </label>
          )
        })}
      </div>
      <SourceChats
        key={source.id}
        source={source}
        picked={new Set(refs(source.id))}
        onToggle={(ref) => onToggle(source.id, ref)}
        full={selected.size >= MAX_WRITE_CHATS}
      />
      <span className="text-[12.5px] leading-[17px] text-muted">
        New chats are never added on their own. To change the list later, revoke the token and create another.
      </span>
    </fieldset>
  )
}

// NewTokenDialog asks for a name, scope, and optional explicit write allowlist, then shows the secret once.
function NewTokenDialog({ onClose }: { onClose: () => void }) {
  const providers = useProviders()
  const sourcesQuery = useSources()
  const create = useCreateAccessToken()
  const [name, setName] = useState('')
  const [sees, setSees] = useState('')
  const [allowWA, setAllowWA] = useState(false)
  const [allowTG, setAllowTG] = useState(false)
  const [selectedChats, setSelectedChats] = useState<Map<string, AccessTokenChat>>(() => new Map())
  const [shown, setShown] = useState<number | null>(null)
  const [error, setError] = useState('')
  const [made, setMade] = useState<CreatedAccessToken | null>(null)

  const options = [{ value: '', label: 'Everything' }, ...(providers.data ?? []).map((p) => ({ value: String(p.id), label: `${p.name} (lane)` }))]

  const scopedSources = useMemo(() => {
    const laneId = sees ? Number(sees) : null
    return (sourcesQuery.data ?? []).filter((s) => (laneId === null ? true : s.provider_id === laneId))
  }, [sourcesQuery.data, sees])

  const waSources = useMemo(() => scopedSources.filter((s) => s.kind === 'whatsapp'), [scopedSources])
  const tgSources = useMemo(() => scopedSources.filter((s) => s.kind === 'telegram'), [scopedSources])
  const activeWriteSources = useMemo(() => [...(allowWA ? waSources : []), ...(allowTG ? tgSources : [])], [allowWA, allowTG, waSources, tgSources])
  const picks = [...selectedChats.values()]
  const lacks = (allowed: boolean, sources: Source[]) => allowed && !picks.some((c) => sources.some((s) => s.id === c.source_id))
  const missing = [lacks(allowWA, waSources) && 'WhatsApp', lacks(allowTG, tgSources) && 'Telegram'].filter(Boolean)
  const missingChats = missing.length > 0

  function handleScopeChange(next: string) {
    setSees(next)
    setAllowWA(false)
    setAllowTG(false)
    setSelectedChats(new Map())
  }

  // Turning a platform on shows its chats; turning it off drops what was chosen there, so the count never includes hidden picks.
  function allow(sources: Source[], set: (on: boolean) => void) {
    return (on: boolean) => {
      set(on)
      if (on) setShown(sources[0].id)
      else setSelectedChats((prev) => new Map([...prev].filter(([, c]) => !sources.some((s) => s.id === c.source_id))))
    }
  }

  function toggleChat(sourceId: number, ref: string) {
    const key = chatKey(sourceId, ref)
    setSelectedChats((prev) => {
      const next = new Map(prev)
      if (next.has(key)) next.delete(key)
      else if (next.size < MAX_WRITE_CHATS) next.set(key, { source_id: sourceId, chat_ref: ref })
      return next
    })
  }

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!name.trim() || missingChats) return
    const body =
      allowWA || allowTG
        ? {
            name: name.trim(),
            provider_id: sees ? Number(sees) : null,
            allow_whatsapp_send: allowWA,
            allow_telegram_send: allowTG,
            write_chats: picks,
          }
        : { name: name.trim(), provider_id: sees ? Number(sees) : null }
    create.mutate(body, {
      onSuccess: setMade,
      onError: (err) => setError(err instanceof ApiError ? err.message : 'Could not create the token.'),
    })
  }

  if (made) {
    return (
      <Dialog
        open
        onClose={onClose}
        title="Copy the token now"
        description={`Fidus shows it only this once. Paste it into ${made.token.name}'s MCP settings.`}
        footer={
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        }
      >
        <div className="flex flex-col gap-[18px]">
          <Snippet id="token-secret" label="Token" text={made.secret} />
          <Snippet id="token-claude" label="Claude Code" text={claudeCommand(address(), made.secret)} rows={3} />
          <Snippet id="token-json" label="Other clients (mcpServers)" text={configJson(address(), made.secret)} rows={9} />
        </div>
      </Dialog>
    )
  }

  return (
    <Dialog
      open
      size="lg"
      onClose={onClose}
      title="New token"
      description="An outside agent reads Fidus with it. Sending messages stays off unless you explicitly enable it below."
      footer={
        <>
          {(allowWA || allowTG) && (
            <span className="mr-auto text-[13.5px] text-ink-3">
              {missingChats ? `Choose at least one ${missing.join(' and one ')} chat` : `${picks.length} of ${MAX_WRITE_CHATS} chats chosen`}
            </span>
          )}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="token-form" disabled={create.isPending || !name.trim() || missingChats}>
            Create token
          </Button>
        </>
      }
    >
      <form id="token-form" onSubmit={submit} className="flex flex-col gap-[18px]">
        <Field id="token-name" label="Name" error={error || undefined}>
          <Input id="token-name" data-autofocus required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} placeholder="Claude Code" />
        </Field>
        <Field id="token-sees" label="Sees" hint={RISK}>
          <Select id="token-sees" label="Sees" value={sees} options={options} onChange={handleScopeChange} />
        </Field>

        <div className="flex flex-col gap-3 rounded-xl border border-line bg-[#181818] p-3.5">
          <div className="flex flex-col gap-0.5">
            <span className="text-xs font-medium text-ink">Write access (opt-in)</span>
            <span className="text-xs text-muted">Off by default. Choose specific allowlisted chats if you enable sending.</span>
          </div>
          <div className="flex items-center justify-between gap-3">
            <div className="flex flex-col">
              <span className="text-[13px] text-ink-2">Allow sending on WhatsApp</span>
              {waSources.length === 0 && <span className="text-[11px] text-muted">No WhatsApp source in this scope</span>}
            </div>
            <Switch checked={allowWA} onChange={allow(waSources, setAllowWA)} label="Allow sending on WhatsApp" disabled={waSources.length === 0} />
          </div>
          <div className="flex items-center justify-between gap-3">
            <div className="flex flex-col">
              <span className="text-[13px] text-ink-2">Allow sending on Telegram</span>
              {tgSources.length === 0 && <span className="text-[11px] text-muted">No Telegram source in this scope</span>}
            </div>
            <Switch checked={allowTG} onChange={allow(tgSources, setAllowTG)} label="Allow sending on Telegram" disabled={tgSources.length === 0} />
          </div>

          {(allowWA || allowTG) && (
            <div className="flex items-start gap-2 rounded-lg border border-accent/30 bg-accent/10 px-3 py-2 text-xs text-accent-ink">
              <AlertTriangle aria-hidden className="mt-0.5 size-3.5 shrink-0" />
              <span>{WRITE_RISK}</span>
            </div>
          )}
        </div>
      </form>
      {/* Outside the form, so Enter in the search box does not create the token. */}
      {activeWriteSources.length > 0 && (
        <WriteAllowlist sources={activeWriteSources} selected={selectedChats} shown={shown} onShow={setShown} onToggle={toggleChat} />
      )}
    </Dialog>
  )
}

function PermissionBadges({ token, sourcesById }: { token: AccessToken; sourcesById: Map<number, Source> }) {
  if (!token.allow_whatsapp_send && !token.allow_telegram_send) {
    return <span className="inline-flex w-fit items-center rounded-full border border-line px-2.5 py-0.5 text-[11px] text-ink-3">Read-only</span>
  }
  const waCount = (token.write_chats ?? []).filter((c) => sourcesById.get(c.source_id)?.kind === 'whatsapp').length
  const tgCount = (token.write_chats ?? []).filter((c) => sourcesById.get(c.source_id)?.kind === 'telegram').length
  return (
    <div className="flex flex-wrap gap-1.5">
      {token.allow_whatsapp_send && (
        <span className="inline-flex items-center rounded-full border border-accent/40 bg-accent/10 px-2.5 py-0.5 text-[11px] text-accent-ink">
          WhatsApp send ({waCount || token.write_chats.length})
        </span>
      )}
      {token.allow_telegram_send && (
        <span className="inline-flex items-center rounded-full border border-accent/40 bg-accent/10 px-2.5 py-0.5 text-[11px] text-accent-ink">
          Telegram send ({tgCount || token.write_chats.length})
        </span>
      )}
    </div>
  )
}

function TokenRow({ token, sees, sourcesById, onRevoke }: { token: AccessToken; sees: string; sourcesById: Map<number, Source>; onRevoke: () => void }) {
  return (
    <li aria-label={token.name} className={`grid ${COLS} min-h-[56px] items-center gap-4 border-b border-line px-5 last:border-0`}>
      <span className="truncate text-[15px] font-medium">{token.name}</span>
      <span className="truncate text-[13px] text-ink-2">{sees}</span>
      <PermissionBadges token={token} sourcesById={sourcesById} />
      <span className="text-[13px] text-ink-3">{created(token.created_at)}</span>
      <span className="text-[13px] text-ink-3">{token.last_used_at ? timeAgo(token.last_used_at) : 'never'}</span>
      <div className="flex justify-end">
        <Button size="icon-sm" variant="ghost" aria-label={`Revoke ${token.name}`} onClick={onRevoke}>
          <Trash2 aria-hidden className="size-3.5" />
        </Button>
      </div>
    </li>
  )
}

export default function AccessPage() {
  const tokens = useAccessTokens()
  const providers = useProviders()
  const sources = useSources()
  const revoke = useRevokeAccessToken()
  const toast = useToast()
  const [adding, setAdding] = useState(false)
  const [revoking, setRevoking] = useState<AccessToken | null>(null)
  const list = tokens.data ?? []
  const full = list.length >= MAX_TOKENS
  const agentName = (id: number) => providers.data?.find((p) => p.id === id)?.name ?? `Agent ${id}`
  const sees = (t: AccessToken) => (t.provider_id == null ? 'Everything' : `${agentName(t.provider_id)} (lane)`)
  const sourcesById = useMemo(() => new Map((sources.data ?? []).map((s) => [s.id, s])), [sources.data])
  const add = (
    <Button variant="primary" disabled={full} onClick={() => setAdding(true)}>
      <Plus aria-hidden className="size-4" strokeWidth={2.2} />
      New token
    </Button>
  )

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader title="Access" subtitle={tokens.data ? `${list.length} of ${MAX_TOKENS} tokens` : undefined} actions={add} />
      <p className="text-[13px] text-ink-3">
        Outside agents that connect to Fidus through MCP. Tokens are read-only unless WhatsApp or Telegram sending is explicitly activated.
      </p>
      <div className="flex items-center gap-3 rounded-2xl border border-line bg-[#1A1A1A] px-5 py-3">
        <KeyRound aria-hidden className="size-4 text-muted" />
        <span className="text-[13px] text-ink-3">Address</span>
        <code className="min-w-0 flex-1 truncate font-mono text-[13px]">{address()}</code>
        <CopyButton text={address()} what="Address" />
      </div>
      {full && <p className="text-[13px] text-accent-ink">20 tokens is the limit. Revoke one to add another.</p>}
      {tokens.isPending ? (
        <Skeleton className="h-40" />
      ) : tokens.isError ? (
        <Empty title="Could not load the tokens" action={<Button onClick={() => tokens.refetch()}>Retry</Button>} />
      ) : list.length === 0 ? (
        <Empty title="No tokens yet" action={add}>
          Create one for each outside agent, so you can revoke it on its own.
        </Empty>
      ) : (
        <div className="overflow-x-auto rounded-2xl border border-line bg-[#1A1A1A]">
          <div className="min-w-[820px]">
            <div aria-hidden className={`grid ${COLS} h-10 items-center gap-4 border-b border-line bg-[#181818] px-5 text-xs font-medium text-muted`}>
              <span>Name</span>
              <span>Sees</span>
              <span>Permissions</span>
              <span>Created</span>
              <span>Last used</span>
              <span />
            </div>
            <ul aria-label="Tokens">
              {list.map((t) => (
                <TokenRow key={t.id} token={t} sees={sees(t)} sourcesById={sourcesById} onRevoke={() => setRevoking(t)} />
              ))}
            </ul>
          </div>
        </div>
      )}

      {adding && <NewTokenDialog onClose={() => setAdding(false)} />}
      {revoking && (
        <Dialog
          open
          onClose={() => setRevoking(null)}
          title={`Revoke ${revoking.name}?`}
          description="Its next request fails. Create a new token to let it in again."
          footer={
            <>
              <Button onClick={() => setRevoking(null)}>Cancel</Button>
              <Button
                variant="accent"
                onClick={() => {
                  const target = revoking
                  setRevoking(null)
                  revoke.mutate(target.id, {
                    onSuccess: () => toast.show(`${target.name} revoked`),
                    onError: () => toast.show('Could not revoke the token.', { tone: 'error' }),
                  })
                }}
              >
                Revoke token
              </Button>
            </>
          }
        >
          <span className="sr-only">Confirm</span>
        </Dialog>
      )}
    </div>
  )
}

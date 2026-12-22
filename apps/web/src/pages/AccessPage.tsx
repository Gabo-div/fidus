import { Copy, KeyRound, Plus, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { ApiError } from '@/api/client'
import { useAccessTokens, useCreateAccessToken, useProviders, useRevokeAccessToken } from '@/api/queries'
import type { AccessToken, CreatedAccessToken } from '@/api/types/api'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { useToast } from '@/components/ui/toast-context'
import { timeAgo } from '@/lib/dates'
import { claudeCommand, configJson } from '@/lib/mcpSnippets'

const MAX_TOKENS = 20
const COLS = 'grid-cols-[minmax(180px,1.4fr)_minmax(140px,1fr)_110px_140px_56px]'
const RISK =
  "The outside agent's own provider receives what it reads here, including names and phone numbers. Message text can try to steer an agent that has other tools, so give each agent the narrowest view that works."

const address = () => `${window.location.origin}/mcp`

function created(iso: string) {
  return new Date(iso).toLocaleDateString('en', { month: 'short', day: 'numeric' })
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

// NewTokenDialog asks for a name and a scope, then shows the secret once with ready-made client settings.
function NewTokenDialog({ onClose }: { onClose: () => void }) {
  const providers = useProviders()
  const create = useCreateAccessToken()
  const [name, setName] = useState('')
  const [sees, setSees] = useState('')
  const [error, setError] = useState('')
  const [made, setMade] = useState<CreatedAccessToken | null>(null)
  const options = [{ value: '', label: 'Everything' }, ...(providers.data ?? []).map((p) => ({ value: String(p.id), label: `${p.name} (lane)` }))]

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!name.trim()) return
    create.mutate(
      { name: name.trim(), provider_id: sees ? Number(sees) : null },
      { onSuccess: setMade, onError: (err) => setError(err instanceof ApiError ? err.message : 'Could not create the token.') },
    )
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
      onClose={onClose}
      title="New token"
      description="An outside agent reads Fidus with it. It can never change anything."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="token-form" disabled={create.isPending || !name.trim()}>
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
          <Select id="token-sees" label="Sees" value={sees} options={options} onChange={setSees} />
        </Field>
      </form>
    </Dialog>
  )
}

function TokenRow({ token, sees, onRevoke }: { token: AccessToken; sees: string; onRevoke: () => void }) {
  return (
    <li aria-label={token.name} className={`grid ${COLS} min-h-[56px] items-center gap-4 border-b border-line px-5 last:border-0`}>
      <span className="truncate text-[15px] font-medium">{token.name}</span>
      <span className="truncate text-[13px] text-ink-2">{sees}</span>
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
  const revoke = useRevokeAccessToken()
  const toast = useToast()
  const [adding, setAdding] = useState(false)
  const [revoking, setRevoking] = useState<AccessToken | null>(null)
  const list = tokens.data ?? []
  const full = list.length >= MAX_TOKENS
  const agentName = (id: number) => providers.data?.find((p) => p.id === id)?.name ?? `Agent ${id}`
  const sees = (t: AccessToken) => (t.provider_id == null ? 'Everything' : `${agentName(t.provider_id)} (lane)`)
  const add = (
    <Button variant="primary" disabled={full} onClick={() => setAdding(true)}>
      <Plus aria-hidden className="size-4" strokeWidth={2.2} />
      New token
    </Button>
  )

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader title="Access" subtitle={tokens.data ? `${list.length} of ${MAX_TOKENS} tokens` : undefined} actions={add} />
      <p className="text-[13px] text-ink-3">Outside agents that can read Fidus through MCP. They only read.</p>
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
          <div className="min-w-[700px]">
            <div aria-hidden className={`grid ${COLS} h-10 items-center gap-4 border-b border-line bg-[#181818] px-5 text-xs font-medium text-muted`}>
              <span>Name</span>
              <span>Sees</span>
              <span>Created</span>
              <span>Last used</span>
              <span />
            </div>
            <ul aria-label="Tokens">
              {list.map((t) => (
                <TokenRow key={t.id} token={t} sees={sees(t)} onRevoke={() => setRevoking(t)} />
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

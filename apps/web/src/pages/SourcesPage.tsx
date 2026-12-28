import { Eye, Link2, MessagesSquare, Pencil, Plus, RefreshCw, Trash2, Unplug } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router'
import { ApiError, type Source } from '@/api/client'
import {
  useConnectSource,
  useDefaultSync,
  useDeleteSource,
  useDisconnectSource,
  useIntegrations,
  useProviders,
  useSources,
  useSyncSource,
  useUpdateSource,
} from '@/api/queries'
import { BrandIcon, BrandTile } from '@/components/brand/Brand'
import { PageHeader } from '@/components/layout/PageHeader'
import { ChatsDialog } from '@/components/sources/ChatsDialog'
import { EditSourceDialog } from '@/components/sources/EditSourceDialog'
import { LinkDialog } from '@/components/sources/LinkDialog'
import { TokenDialog } from '@/components/sources/TokenDialog'
import { isTokenKind } from '@/lib/tokenSources'
import { FeedDialog } from '@/components/sources/FeedDialog'
import { NewSourceDialog } from '@/components/sources/NewSourceDialog'
import { SOURCE_KINDS, sourceItems } from '@/components/tasks/sourceMeta'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Switch } from '@/components/ui/Switch'
import { useToast } from '@/components/ui/toast-context'
import { agentBrand } from '@/lib/agents'
import { canWrite } from '@/lib/integrations'
import { minutesLabel } from '@/lib/intervals'
import { redirect } from '@/lib/redirect'

const COLS = 'grid-cols-[minmax(200px,1.3fr)_minmax(170px,1fr)_minmax(170px,1fr)_150px_140px_168px]'

function chatsLabel(s: Source) {
  if (s.filter_mode === 'all') return `All ${sourceItems(s.kind).many}`
  return `${s.filter_mode === 'allow' ? 'Only' : 'All but'} ${s.selected_chats}`
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

function SourceRow({
  source,
  onChats,
  onConnect,
  onDelete,
  onEdit,
}: {
  source: Source
  onChats: () => void
  onConnect: () => void
  onDelete: () => void
  onEdit: () => void
}) {
  const providers = useProviders()
  const update = useUpdateSource()
  const sync = useSyncSource()
  const disconnect = useDisconnectSource()
  const defaultSync = useDefaultSync()
  const toast = useToast()
  const failed = () => toast.show('Could not save the source.', { tone: 'error' })
  const agent = providers.data?.find((p) => p.id === source.provider_id)
  return (
    <li aria-label={source.name} className={`grid ${COLS} min-h-[64px] items-center gap-4 border-b border-line px-5 last:border-0`}>
      <div className="flex min-w-0 items-center gap-3">
        <BrandTile brand={source.kind} size={36} />
        <span className="flex min-w-0 flex-col">
          <span className="truncate text-[15px] font-medium">{source.name}</span>
          <span className="truncate text-[12.5px] text-muted">{SOURCE_KINDS[source.kind].label}</span>
        </span>
      </div>
      {source.status === 'disconnected' ? (
        <Button size="sm" onClick={onConnect} aria-label={`Connect ${source.name}`} className="justify-self-start">
          <Link2 aria-hidden className="size-3.5" />
          Connect
        </Button>
      ) : (
        <span className="flex min-w-0 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-2 text-[13px] text-ink-2">
            <span
              className={
                source.status === 'error'
                  ? 'size-[7px] shrink-0 rounded-full bg-accent'
                  : 'size-[7px] shrink-0 rounded-full bg-ink shadow-[0_0_0_3px_rgba(242,242,242,0.12)]'
              }
            />
            <span className="truncate">{source.account || (source.status === 'error' ? 'Not working' : 'Connected')}</span>
          </span>
          {source.status === 'error' && (
            <span className="flex items-center gap-2 text-xs text-accent-ink">
              <span className="truncate" title={source.last_error}>
                {source.last_error}
              </span>
              <button type="button" onClick={onConnect} className="shrink-0 underline underline-offset-2">
                Reconnect
              </button>
            </span>
          )}
        </span>
      )}
      <span className="flex min-w-0 items-center gap-2 text-[13px] text-ink-2">
        {agent ? (
          <>
            <BrandIcon brand={agentBrand(agent)} size={16} />
            <span className="truncate">{agent.name}</span>
          </>
        ) : (
          <span className="text-muted">No agent</span>
        )}
      </span>
      <span className="text-[13px] text-ink-2">
        {source.sync_minutes ? minutesLabel(source.sync_minutes) : defaultSync ? `Default (${minutesLabel(defaultSync)})` : 'Default'}
      </span>
      {source.kind === 'gmail' ? (
        <span className="text-[13px] text-muted">Whole inbox</span>
      ) : (
        <Button size="sm" variant="ghost" className="justify-self-start" onClick={onChats}>
          <MessagesSquare aria-hidden className="size-3.5" />
          {chatsLabel(source)}
        </Button>
      )}
      <div className="flex items-center justify-end gap-1">
        <Button size="icon-sm" variant="ghost" aria-label={`Edit ${source.name}`} onClick={onEdit}>
          <Pencil aria-hidden className="size-3.5" />
        </Button>
        {source.status !== 'disconnected' && (
          <>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={`Sync ${source.name} now`}
              disabled={sync.isPending}
              onClick={() =>
                sync.mutate(source.id, {
                  onSuccess: (r) =>
                    toast.show(
                      `${count(r.new, 'new message', 'new messages')} · ${count(r.tasks, 'task', 'tasks')} · ${count(r.facts, 'fact', 'facts')} suggested`,
                    ),
                  onError: (e) => toast.show(e instanceof ApiError ? `Sync failed: ${e.message}` : 'Sync failed.', { tone: 'error' }),
                })
              }
            >
              <RefreshCw aria-hidden className={sync.isPending ? 'size-3.5 animate-spin' : 'size-3.5'} />
            </Button>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={`Disconnect ${source.name}`}
              onClick={() => disconnect.mutate(source.id, { onSuccess: () => toast.show(`${source.name} disconnected`), onError: failed })}
            >
              <Unplug aria-hidden className="size-3.5" />
            </Button>
          </>
        )}
        <Switch
          label={`${source.name} on`}
          checked={source.enabled}
          disabled={!source.provider_id || update.isPending}
          onChange={(enabled) => update.mutate({ id: source.id, body: { enabled } }, { onError: failed })}
        />
        <Button size="icon-sm" variant="ghost" aria-label={`Delete ${source.name}`} onClick={onDelete}>
          <Trash2 aria-hidden className="size-3.5" />
        </Button>
      </div>
    </li>
  )
}

export default function SourcesPage() {
  const sources = useSources()
  const providers = useProviders()
  const remove = useDeleteSource()
  const toast = useToast()
  const [adding, setAdding] = useState(false)
  const [chats, setChats] = useState<Source | null>(null)
  const [linking, setLinking] = useState<Source | null>(null)
  const [editing, setEditing] = useState<Source | null>(null)
  const [deleting, setDeleting] = useState<Source | null>(null)
  const [params, setParams] = useSearchParams()
  const connect = useConnectSource()
  const integrations = useIntegrations()
  // Not said while an integration can send, nor when there is no telling.
  const readOnly = !!integrations.data && !(integrations.data.enabled && integrations.data.integrations.some(canWrite))
  const list = sources.data ?? []

  useEffect(() => {
    const connected = Number(params.get('connected'))
    const error = params.get('error')
    if ((!connected && !error) || !sources.data) return
    const name = sources.data.find((s) => s.id === connected)?.name ?? 'The source'
    const messages: Record<string, string> = {
      denied: 'Google sign-in was cancelled.',
      expired: 'The sign-in expired or was already used. Try again.',
      account_in_use: 'That account is already connected to another source.',
      failed: 'Could not save the connection.',
    }
    if (connected) toast.show(`${name} is connected`)
    else toast.show(messages[error!] ?? 'Could not connect the source.', { tone: 'error' })
    setParams({}, { replace: true })
  }, [params, sources.data, setParams, toast])

  function startConnect(source: Source) {
    if (source.kind !== 'gmail') return setLinking(source)
    connect.mutate(source.id, {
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

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader
        title="Sources"
        subtitle={sources.data ? `${list.filter((s) => s.enabled).length} of ${list.length} on` : undefined}
        actions={
          <Button variant="primary" onClick={() => setAdding(true)}>
            <Plus aria-hidden className="size-4" strokeWidth={2.2} />
            Add source
          </Button>
        }
      />
      <p className="flex items-center gap-2.5 text-[13px] text-ink-3">
        {readOnly && (
          <span className="inline-flex items-center gap-1.5 rounded-full border border-line-2 px-2.5 py-1 text-xs text-ink">
            <Eye aria-hidden className="size-3" />
            Read-only
          </span>
        )}
        Fidus and its agents only read, and never mark messages as read. Only an integration you create can send, within what you allow; integrations are off by
        default.
      </p>
      {sources.isPending ? (
        <Skeleton className="h-60" />
      ) : sources.isError ? (
        <Empty title="Could not load the sources" action={<Button onClick={() => sources.refetch()}>Retry</Button>} />
      ) : list.length === 0 ? (
        <Empty
          title="No sources yet"
          action={
            <Button variant="primary" onClick={() => setAdding(true)}>
              Add source
            </Button>
          }
        >
          Add Gmail, Telegram or WhatsApp and choose which agent handles each one.
        </Empty>
      ) : (
        <div className="overflow-x-auto rounded-2xl border border-line bg-[#1A1A1A]">
          <div className="min-w-[1020px]">
            <div aria-hidden className={`grid ${COLS} h-10 items-center gap-4 border-b border-line bg-[#181818] px-5 text-xs font-medium text-muted`}>
              <span>Source</span>
              <span>Connection</span>
              <span>Agent</span>
              <span>Read every</span>
              <span>Reads</span>
              <span className="text-right">On</span>
            </div>
            <ul aria-label="Sources">
              {list.map((s) => (
                <SourceRow
                  key={s.id}
                  source={s}
                  onChats={() => setChats(s)}
                  onConnect={() => startConnect(s)}
                  onDelete={() => setDeleting(s)}
                  onEdit={() => setEditing(s)}
                />
              ))}
            </ul>
          </div>
        </div>
      )}
      <p className="text-[12.5px] text-muted">A source can only be turned on once it has an agent.</p>

      {adding && (
        <NewSourceDialog
          providers={providers.data ?? []}
          onClose={() => setAdding(false)}
          onLink={(s) => {
            setAdding(false)
            setLinking(s)
          }}
        />
      )}
      {chats && <ChatsDialog source={chats} onClose={() => setChats(null)} />}
      {linking &&
        (linking.kind === 'feed' ? (
          <FeedDialog source={linking} onClose={() => setLinking(null)} />
        ) : isTokenKind(linking.kind) ? (
          <TokenDialog source={{ ...linking, kind: linking.kind }} onClose={() => setLinking(null)} />
        ) : (
          <LinkDialog source={linking} onClose={() => setLinking(null)} />
        ))}
      {editing && <EditSourceDialog key={editing.id} source={editing} onClose={() => setEditing(null)} />}
      {deleting && (
        <Dialog
          open
          onClose={() => setDeleting(null)}
          title={`Delete ${deleting.name}?`}
          description="The tasks and facts it suggested stay. This cannot be undone."
          footer={
            <>
              <Button onClick={() => setDeleting(null)}>Cancel</Button>
              <Button
                variant="accent"
                onClick={() =>
                  remove.mutate(deleting.id, {
                    onSuccess: () => toast.show('Source deleted'),
                    onError: () => toast.show('Could not delete the source.', { tone: 'error' }),
                    onSettled: () => setDeleting(null),
                  })
                }
              >
                Delete source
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

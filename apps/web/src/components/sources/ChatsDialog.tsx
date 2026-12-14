import { Check, LoaderCircle, Megaphone, Search, Users } from 'lucide-react'
import { useMemo, useState } from 'react'
import type { Chat, Source } from '@/api/client'
import { useSetSourceFilter, useSourceChats } from '@/api/queries'
import { BrandTile } from '@/components/brand/Brand'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Segmented } from '@/components/ui/Segmented'
import { useToast } from '@/components/ui/toast-context'
import { sourceItems } from '@/components/tasks/sourceMeta'
import { timeAgo } from '@/lib/dates'
import { cn } from '@/lib/utils'

const CHAT_KIND: Record<string, string> = { person: 'Person', group: 'Group', channel: 'Channel' }

const SERVICE: Record<string, string> = { whatsapp: 'WhatsApp', telegram: 'Telegram' }

// byRecent puts the latest activity first; chats with none yet go last, by name.
function byRecent(a: Chat, b: Chat) {
  if (a.last_message_at && b.last_message_at) return b.last_message_at.localeCompare(a.last_message_at)
  if (a.last_message_at || b.last_message_at) return a.last_message_at ? -1 : 1
  return a.name.localeCompare(b.name)
}

// How long to keep saying the chats are on their way before suggesting they show up as messages arrive.
const WAIT_MS = 3 * 60_000

function ChatAvatar({ source, chat }: { source: Source; chat: Chat }) {
  const [broken, setBroken] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const pictures = (source.kind === 'whatsapp' || source.kind === 'telegram') && !broken
  return (
    <span
      aria-busy={pictures ? !loaded : undefined}
      className={cn(
        'relative flex size-9 shrink-0 items-center justify-center overflow-hidden rounded-full text-[13px] font-semibold',
        pictures && !loaded ? 'animate-pulse bg-[#2A2A2A]' : chat.kind === 'group' ? 'bg-[#24303A]' : chat.kind === 'channel' ? 'bg-[#2B2440]' : 'bg-line-2',
      )}
    >
      {pictures ? (
        <img
          src={`/api/sources/${source.id}/chats/picture?ref=${encodeURIComponent(chat.ref)}`}
          alt={chat.name}
          loading="lazy"
          onLoad={() => setLoaded(true)}
          onError={() => setBroken(true)}
          className={cn('size-full object-cover transition-opacity duration-200', loaded ? 'opacity-100' : 'opacity-0')}
        />
      ) : chat.kind === 'group' ? (
        <Users aria-hidden className="size-3.5" />
      ) : chat.kind === 'channel' ? (
        <Megaphone aria-hidden className="size-3.5" />
      ) : (
        chat.name.slice(0, 1).toUpperCase()
      )}
    </span>
  )
}

type Mode = Source['filter_mode']
const modes = (one: string): { value: Mode; title: string; hint: string }[] => [
  { value: 'all', title: 'All', hint: `Every ${one}, new ones included.` },
  { value: 'allow', title: 'Only these', hint: 'Allow list: everything else is ignored.' },
  { value: 'block', title: 'All but these', hint: 'Block list: reads everything except these.' },
]

export function ChatsDialog({ source, onClose }: { source: Source; onClose: () => void }) {
  const linked = source.status === 'connected' && source.kind !== 'gmail'
  const { one, many, Many, typed } = sourceItems(source.kind)
  const listing = useSourceChats(source.id, { poll: linked })
  const chats = listing.data?.chats
  const syncing = linked && !!listing.data?.syncing
  const [order, setOrder] = useState<'recent' | 'name'>('recent')
  const [openedAt] = useState(() => Date.now())
  const waiting = linked && !!chats && chats.length === 0 && (syncing || listing.dataUpdatedAt - openedAt < WAIT_MS)
  const save = useSetSourceFilter()
  const toast = useToast()
  const [mode, setMode] = useState<Mode>(source.filter_mode)
  const [edited, setPicked] = useState<Set<string> | null>(null)
  const chosen = useMemo(() => new Set((chats ?? []).filter((c) => c.selected).map((c) => c.ref)), [chats])
  const picked = edited ?? chosen
  const [query, setQuery] = useState('')
  const [kind, setKind] = useState<'all' | 'person' | 'group' | 'channel' | 'picked'>('all')

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    const shown = (chats ?? []).filter(
      (c) => (!q || c.name.toLowerCase().includes(q)) && (kind === 'all' || (kind === 'picked' ? picked.has(c.ref) : c.kind === kind)),
    )
    return order === 'name' ? [...shown].sort((a, b) => a.name.localeCompare(b.name)) : [...shown].sort(byRecent)
  }, [chats, query, kind, picked, order])

  function toggle(ref: string) {
    setPicked((p) => {
      const next = new Set(p ?? chosen)
      if (next.has(ref)) next.delete(ref)
      else next.add(ref)
      return next
    })
  }

  function submit() {
    save.mutate(
      { id: source.id, body: { mode, chats: mode === 'all' ? [] : [...picked] } },
      {
        onSuccess: () => {
          toast.show('Chats saved')
          onClose()
        },
        onError: () => toast.show('Could not save the chats.', { tone: 'error' }),
      },
    )
  }

  return (
    <Dialog
      open
      size="lg"
      onClose={onClose}
      title={`Choose ${many}`}
      description={`Decide which ${many} Fidus may read.`}
      footer={
        <>
          {mode !== 'all' && (
            <span className="mr-auto text-[13.5px] text-ink-3">
              {picked.size} {picked.size === 1 ? one : many} chosen
            </span>
          )}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={submit} disabled={save.isPending || (mode !== 'all' && picked.size === 0 && mode === 'allow')}>
            Save
          </Button>
        </>
      }
    >
      <div className="flex items-center gap-3">
        <BrandTile brand={source.kind} size={40} />
        <span className="flex flex-col">
          <span className="text-[15px] font-semibold">{source.name}</span>
          <span className="text-[12.5px] text-muted">{waiting ? `Looking for ${many}…` : chats ? `${chats.length} ${many} found` : `Loading ${many}…`}</span>
        </span>
      </div>
      <fieldset className="flex min-w-0 flex-col gap-2.5">
        <legend className="pb-2.5 text-[13px] font-medium text-ink-3">Which {many} does Fidus read?</legend>
        <div className="grid gap-2 sm:grid-cols-3">
          {modes(one).map((m) => (
            <label
              key={m.value}
              className={cn(
                'flex cursor-pointer items-start gap-2.5 rounded-[14px] border px-3.5 py-3 has-focus-visible:outline-2 has-focus-visible:outline-ink',
                mode === m.value ? 'border-[1.5px] border-ink bg-raised' : 'border-line-2 bg-surface',
              )}
            >
              <input
                type="radio"
                name="mode"
                value={m.value}
                checked={mode === m.value}
                data-autofocus={m.value === source.filter_mode || undefined}
                onChange={() => setMode(m.value)}
                className="sr-only"
              />
              <span
                aria-hidden
                className={cn(
                  'mt-0.5 size-[18px] shrink-0 rounded-full',
                  mode === m.value ? 'border-[5px] border-ink bg-canvas' : 'border-[1.5px] border-faint',
                )}
              />
              <span className="flex flex-col gap-0.5">
                <span className="text-sm font-medium">{m.title}</span>
                <span className="text-[12.5px] leading-[17px] text-muted">{m.hint}</span>
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      {mode !== 'all' && (
        <div className="flex flex-col gap-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <label className="flex h-[38px] min-w-0 flex-[1_1_220px] items-center gap-2 rounded-xl border border-line-2 bg-[#121212] px-3">
              <Search aria-hidden className="size-[15px] text-muted" />
              <span className="sr-only">Search {many}</span>
              <input
                type="search"
                name="q"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={`Search ${many}`}
                className="min-w-0 flex-1 bg-transparent text-[13.5px] text-ink outline-none"
              />
            </label>
            <Segmented
              label={`Sort ${many}`}
              size="sm"
              value={order}
              onChange={setOrder}
              options={[
                { value: 'recent', label: 'Recent' },
                { value: 'name', label: 'A–Z' },
              ]}
            />
            {typed && (
              <Segmented
                label="Chat type"
                size="sm"
                value={kind}
                onChange={setKind}
                options={[
                  { value: 'all', label: 'All' },
                  { value: 'person', label: 'People' },
                  { value: 'group', label: 'Groups' },
                  ...(source.kind !== 'gmail' ? [{ value: 'channel' as const, label: 'Channels' }] : []),
                  { value: 'picked', label: `Chosen · ${picked.size}` },
                ]}
              />
            )}
          </div>
          {syncing && !waiting && (
            <p role="status" className="flex items-center gap-2 text-[13px] text-ink-3">
              <LoaderCircle aria-hidden className="size-3.5 animate-spin" />
              Syncing {many} from {SERVICE[source.kind] ?? source.name}… {listing.data?.progress ?? 0}%. More appear as it finishes.
            </p>
          )}
          {order === 'recent' && !!chats?.length && !chats.some((c) => c.last_message_at) && (
            <p className="text-[12.5px] leading-[17px] text-muted">
              No {one} has recent activity yet, so they are shown by name. {Many} move up as messages arrive; linking the account again brings every date at
              once.
            </p>
          )}
          {listing.isPending ? (
            <Skeleton className="h-60" />
          ) : waiting ? (
            <div role="status" className="flex flex-col items-center gap-3 rounded-[18px] border border-dashed border-line-2 px-6 py-12 text-center">
              <LoaderCircle aria-hidden className="size-6 animate-spin text-muted" />
              <span className="text-[15px] font-medium">
                Reading your {many} from {SERVICE[source.kind] ?? source.name}…{syncing && ` ${listing.data?.progress ?? 0}%`}
              </span>
              <span className="max-w-[380px] text-[13.5px] leading-5 text-muted">
                Right after linking this can take a minute or two. They appear here on their own; you can leave this open.
              </span>
            </div>
          ) : (chats ?? []).length === 0 ? (
            linked ? (
              <Empty title={`No ${many} found yet`}>They show up here as messages arrive. Close this and come back in a while.</Empty>
            ) : (
              <Empty title={`No ${many} yet`}>Connect the source and Fidus will list its {many} here for you to choose.</Empty>
            )
          ) : (
            <ul aria-label={Many} className="flex max-h-[300px] flex-col gap-0.5 overflow-auto rounded-[14px] border border-hover bg-surface p-1">
              {visible.map((c) => {
                const on = picked.has(c.ref)
                return (
                  <li key={c.ref}>
                    <label
                      className={cn(
                        'flex min-h-[52px] cursor-pointer items-center gap-3 rounded-xl px-2.5 py-1.5 has-focus-visible:outline-2 has-focus-visible:outline-ink',
                        on && 'bg-[#202020]',
                      )}
                    >
                      <input type="checkbox" checked={on} onChange={() => toggle(c.ref)} className="sr-only" />
                      <ChatAvatar source={source} chat={c} />
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span className="truncate text-sm font-medium">{c.name}</span>
                        <span className="text-[12.5px] text-muted">
                          {[typed && (CHAT_KIND[c.kind] ?? 'Person'), c.last_message_at && `last activity ${timeAgo(c.last_message_at)}`]
                            .filter(Boolean)
                            .join(' · ')}
                        </span>
                      </span>
                      <span
                        aria-hidden
                        className={cn('flex size-5 shrink-0 items-center justify-center rounded-md', on ? 'bg-ink text-canvas' : 'border-[1.5px] border-faint')}
                      >
                        {on && <Check className="size-3" strokeWidth={3} />}
                      </span>
                    </label>
                  </li>
                )
              })}
            </ul>
          )}
          <span className="text-[12.5px] leading-[17px] text-muted">
            New {many} {mode === 'allow' ? 'are not read until you add them.' : 'are read unless you block them.'}
          </span>
        </div>
      )}
    </Dialog>
  )
}

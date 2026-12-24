import { Check, LoaderCircle, Megaphone, Search, Users } from 'lucide-react'
import { useMemo, useState } from 'react'
import type { Chat, Source } from '@/api/client'
import { sourceItems } from '@/components/tasks/sourceMeta'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Segmented } from '@/components/ui/Segmented'
import { timeAgo } from '@/lib/dates'
import { cn } from '@/lib/utils'
import type { ChatListing } from './useChatListing'

const CHAT_KIND: Record<string, string> = { person: 'Person', group: 'Group', channel: 'Channel' }

const TYPES = [
  { value: 'person', label: 'People' },
  { value: 'group', label: 'Groups' },
  { value: 'channel', label: 'Channels' },
] as const

type Type = (typeof TYPES)[number]['value']

const EVERY_TYPE: readonly Type[] = TYPES.map((t) => t.value)

const SERVICE: Record<string, string> = { whatsapp: 'WhatsApp', telegram: 'Telegram' }

// byRecent puts the latest activity first; chats with none yet go last, by name.
function byRecent(a: Chat, b: Chat) {
  if (a.last_message_at && b.last_message_at) return b.last_message_at.localeCompare(a.last_message_at)
  if (a.last_message_at || b.last_message_at) return a.last_message_at ? -1 : 1
  return a.name.localeCompare(b.name)
}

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

type Props = {
  source: Source
  listing: ChatListing
  picked: ReadonlySet<string>
  onToggle: (ref: string) => void
  // full stops new picks once a limit is reached; what is already chosen can still be removed.
  full?: boolean
  // kinds are the types the list can hold, so that no filter is offered that would always be empty.
  kinds?: readonly Type[]
}

// ChatPicker lists a source's chats to choose from, with search, order and type filters.
export function ChatPicker({ source, listing, picked, onToggle, full = false, kinds = EVERY_TYPE }: Props) {
  const { chats, isPending, linked, syncing, waiting, progress } = listing
  const { one, many, Many, typed } = sourceItems(source.kind)
  const [order, setOrder] = useState<'recent' | 'name'>('recent')
  const [query, setQuery] = useState('')
  const [kind, setKind] = useState<'all' | Type | 'picked'>('all')

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    const shown = (chats ?? []).filter(
      (c) => (!q || c.name.toLowerCase().includes(q)) && (kind === 'all' || (kind === 'picked' ? picked.has(c.ref) : c.kind === kind)),
    )
    return order === 'name' ? [...shown].sort((a, b) => a.name.localeCompare(b.name)) : [...shown].sort(byRecent)
  }, [chats, query, kind, picked, order])

  return (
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
              ...TYPES.filter((t) => kinds.includes(t.value) && (t.value !== 'channel' || listing.channels)),
              { value: 'picked', label: `Chosen · ${picked.size}` },
            ]}
          />
        )}
      </div>
      {syncing && !waiting && (
        <p role="status" className="flex items-center gap-2 text-[13px] text-ink-3">
          <LoaderCircle aria-hidden className="size-3.5 animate-spin" />
          Syncing {many} from {SERVICE[source.kind] ?? source.name}… {progress}%. More appear as it finishes.
        </p>
      )}
      {order === 'recent' && source.kind !== 'telegram_bot' && !!chats?.length && !chats.some((c) => c.last_message_at) && (
        <p className="text-[12.5px] leading-[17px] text-muted">
          No {one} has recent activity yet, so they are shown by name. {Many} move up as messages arrive; linking the account again brings every date at once.
        </p>
      )}
      {isPending ? (
        <Skeleton className="h-60" />
      ) : waiting ? (
        <div role="status" className="flex flex-col items-center gap-3 rounded-[18px] border border-dashed border-line-2 px-6 py-12 text-center">
          <LoaderCircle aria-hidden className="size-6 animate-spin text-muted" />
          <span className="text-[15px] font-medium">
            Reading your {many} from {SERVICE[source.kind] ?? source.name}…{syncing && ` ${progress}%`}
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
      ) : visible.length === 0 ? (
        <p className="rounded-[14px] border border-hover bg-surface px-4 py-8 text-center text-[13.5px] text-muted">No {many} match.</p>
      ) : (
        <ul aria-label={Many} className="flex max-h-[300px] flex-col gap-0.5 overflow-auto rounded-[14px] border border-hover bg-surface p-1">
          {visible.map((c) => {
            const on = picked.has(c.ref)
            const off = full && !on
            return (
              <li key={c.ref}>
                <label
                  className={cn(
                    'flex min-h-[52px] items-center gap-3 rounded-xl px-2.5 py-1.5 has-focus-visible:outline-2 has-focus-visible:outline-ink',
                    off ? 'cursor-not-allowed opacity-50' : 'cursor-pointer',
                    on && 'bg-[#202020]',
                  )}
                >
                  <input type="checkbox" checked={on} disabled={off} onChange={() => onToggle(c.ref)} className="sr-only" />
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
    </div>
  )
}

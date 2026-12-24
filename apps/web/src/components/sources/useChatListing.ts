import { useMemo, useState } from 'react'
import type { Source } from '@/api/client'
import { useSourceChats } from '@/api/queries'

// How long to keep saying the chats are on their way before suggesting they show up as messages arrive.
const WAIT_MS = 3 * 60_000

export type ChatListing = ReturnType<typeof useChatListing>

// useChatListing reads a source's chats and keeps asking while a newly linked account is still sending them.
// With `channels` false it leaves channels out, for lists of chats one can write to.
export function useChatListing(source: Source, { channels = true, botOf }: { channels?: boolean; botOf?: number } = {}) {
  const linked = source.status === 'connected' && source.kind !== 'gmail'
  const { data, isPending, dataUpdatedAt } = useSourceChats(source.id, { poll: linked, botOf })
  const [openedAt] = useState(() => Date.now())
  const chats = useMemo(() => (channels ? data?.chats : data?.chats.filter((c) => c.kind !== 'channel')), [data, channels])
  const syncing = linked && !!data?.syncing
  // A bot has no chats to send over: they appear as people write to it.
  const waiting = linked && source.kind !== 'telegram_bot' && !!chats && chats.length === 0 && (syncing || dataUpdatedAt - openedAt < WAIT_MS)
  return { chats, channels: channels && source.kind !== 'gmail', isPending, linked, syncing, waiting, progress: data?.progress ?? 0 }
}

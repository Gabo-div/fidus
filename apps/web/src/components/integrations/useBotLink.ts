import { useEffect, useState } from 'react'
import type { BotStartLink, IntegrationBot } from '@/api/types/api'

export type BotLink = ReturnType<typeof useBotLink>

// How long the server takes a code of Start. It is counted from when the answer came: the answer's own time, read by
// this browser's clock, could be past already.
const LINK_MS = 60 * 60_000

// useBotLink holds the link to press Start with. The sheet keeps it, so that a look at another step does not lose it.
export function useBotLink(bot?: IntegrationBot | null) {
  // owner is who was connected when the link was made: another name means that it has been pressed.
  const [link, setLink] = useState<BotStartLink & { owner: string }>()
  const [ended, setEnded] = useState<'connected' | 'expired'>()
  if (link && bot?.owner_name && bot.owner_name !== link.owner) {
    setLink(undefined)
    setEnded('connected')
  }
  useEffect(() => {
    if (!link) return
    const timer = setTimeout(() => {
      setLink(undefined)
      setEnded('expired')
    }, LINK_MS)
    return () => clearTimeout(timer)
  }, [link])
  return {
    url: link?.url,
    connected: ended === 'connected',
    expired: ended === 'expired',
    // No link means the bot kept its owner, and any link already here still works.
    start: (next: BotStartLink | null | undefined, owner = '') => {
      if (!next) return
      setEnded(undefined)
      setLink({ ...next, owner })
    },
  }
}

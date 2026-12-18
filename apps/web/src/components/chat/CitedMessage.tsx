import { ExternalLink } from 'lucide-react'
import { useState } from 'react'
import type { Card } from '@/api/types/chat'
import { BrandIcon, type Brand } from '@/components/brand/Brand'
import { safeUrl } from '@/lib/safeUrl'

const when = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })

// CitedMessage is a message a source read, shown as plain text: it came from someone else.
export function CitedMessage({ id, n, card }: { id: string; n: number; card: Card }) {
  const [open, setOpen] = useState(false)
  const link = card.link ? safeUrl(card.link) : ''
  const long = card.body.length > 280
  return (
    <article
      id={id}
      aria-label={`Message ${n} from ${card.author}`}
      className="flex scroll-mt-4 flex-col gap-2 rounded-xl border border-line-2 bg-surface px-3.5 py-3 target:border-accent/60"
    >
      <header className="flex items-center gap-2 text-[12px] text-muted">
        <span className="flex h-[18px] min-w-[18px] items-center justify-center rounded-md bg-accent-soft px-1 text-[11px] font-semibold text-accent-ink">
          {n}
        </span>
        <BrandIcon brand={card.source_kind as Brand} size={13} />
        <span className="truncate text-ink-3">{card.source}</span>
        {card.chat && (
          <>
            <span aria-hidden>·</span>
            <span className="truncate">{card.chat}</span>
          </>
        )}
        <time dateTime={card.sent_at} className="ml-auto shrink-0">
          {when.format(new Date(card.sent_at))}
        </time>
      </header>
      <p className="text-[13px] font-medium text-ink">
        <span>{card.author}</span>
        {card.from_owner && <span className="ml-1.5 font-normal text-muted">(you)</span>}
      </p>
      {card.subject && <p className="text-[13px] font-semibold text-ink-2">{card.subject}</p>}
      <p className={`text-[13px] leading-5 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere] ${long && !open ? 'line-clamp-5' : ''}`}>{card.body}</p>
      {(long || link) && (
        <footer className="flex items-center gap-3 text-[12px]">
          {long && (
            <button type="button" onClick={() => setOpen(!open)} className="text-muted hover:text-ink">
              {open ? 'Show less' : 'Show all'}
            </button>
          )}
          {link && (
            <a href={link} target="_blank" rel="noopener noreferrer" className="ml-auto inline-flex items-center gap-1 text-ink-3 hover:text-ink">
              Open original <ExternalLink aria-hidden className="size-3" />
            </a>
          )}
        </footer>
      )}
    </article>
  )
}

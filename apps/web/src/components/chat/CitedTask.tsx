import { CalendarDays } from 'lucide-react'
import { Link } from 'react-router'
import type { TaskCard } from '@/api/types/chat'
import { AreaTag } from '@/components/ui/Tag'
import { STATUS_LABELS, STATUS_STYLE } from '@/lib/board'
import { dueLabel } from '@/lib/dates'

export function CitedTask({ id, card }: { id: string; card: TaskCard }) {
  const style = STATUS_STYLE[card.status]
  return (
    <Link
      id={id}
      to={`/board?task=${card.id}`}
      className="flex scroll-mt-4 flex-col gap-2 rounded-xl border px-3.5 py-3 hover:brightness-110 target:outline target:outline-accent/60"
      style={{ background: style.card, borderColor: style.border }}
    >
      <span className="flex items-center gap-2 text-[12px]">
        <span className="font-mono text-muted">#{card.id}</span>
        <span className="rounded-md px-1.5 py-px text-[11px] font-medium" style={{ background: style.label, color: style.labelInk }}>
          {STATUS_LABELS[card.status]}
        </span>
        {card.area && <AreaTag area={card.area} />}
        {card.due && (
          <span className="ml-auto inline-flex items-center gap-1 text-muted">
            <CalendarDays aria-hidden className="size-3" />
            {dueLabel(card.due)}
          </span>
        )}
      </span>
      <span className="text-[13.5px] leading-5 font-medium text-ink [overflow-wrap:anywhere]">{card.title}</span>
    </Link>
  )
}

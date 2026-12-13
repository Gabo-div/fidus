import { CollisionPriority } from '@dnd-kit/abstract'
import { useDroppable } from '@dnd-kit/react'
import { Plus } from 'lucide-react'
import type { ReactNode } from 'react'
import { StatusIcon } from '@/components/ui/Icons'
import { STATUS_LABELS, STATUS_STYLE, type Status } from '@/lib/board'

type Props = { status: Status; count: number; children: ReactNode; onAdd?: () => void }

export function Column({ status, count, children, onAdd }: Props) {
  const { ref } = useDroppable({ id: status, type: 'column', accept: 'item', collisionPriority: CollisionPriority.Low })
  const s = STATUS_STYLE[status]
  return (
    <section
      ref={ref}
      aria-label={STATUS_LABELS[status]}
      className="flex max-h-full min-h-40 flex-col gap-2 rounded-2xl p-2.5"
      style={{ background: s.column }}
    >
      <div className="flex h-[30px] shrink-0 items-center gap-2 px-1">
        <span className="inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-[13px] font-medium" style={{ background: s.label, color: s.labelInk }}>
          <StatusIcon status={status} color={s.accent} size={12} />
          {STATUS_LABELS[status]}
        </span>
        <span className="text-[13px]" style={{ color: s.accent }}>
          {count}
        </span>
      </div>
      <div className="-mx-1 flex min-h-0 flex-col gap-2 overflow-y-auto px-1 pb-0.5 [scrollbar-width:thin]">{children}</div>
      {onAdd && (
        <button
          type="button"
          onClick={onAdd}
          className="flex h-[34px] shrink-0 items-center gap-2 rounded-[10px] px-2 text-[13px] font-medium hover:bg-white/5"
          style={{ color: s.muted }}
        >
          <Plus aria-hidden className="size-3.5" strokeWidth={2.2} />
          New task <span className="sr-only">in {STATUS_LABELS[status]}</span>
        </button>
      )}
    </section>
  )
}

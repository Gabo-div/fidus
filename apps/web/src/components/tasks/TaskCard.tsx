import { useSortable } from '@dnd-kit/react/sortable'
import { CalendarClock, CalendarDays, Check, Moon, Repeat, Undo2 } from 'lucide-react'
import { memo, type Ref } from 'react'
import type { Source, Task } from '@/api/client'
import { BrandIcon } from '@/components/brand/Brand'
import { PriorityIcon } from '@/components/ui/Icons'
import { AreaTag } from '@/components/ui/Tag'
import { STATUS_STYLE, type Status } from '@/lib/board'
import { dueLabel } from '@/lib/dates'
import { REPEAT_LABEL } from '@/lib/repeat'
import { isSnoozed } from '@/lib/snooze'
import { cn } from '@/lib/utils'

type Props = {
  task: Task
  index: number
  status: Status
  source?: Source
  now: Date
  draggable: boolean
  onOpen: (id: number) => void
  onAccept: (id: number) => void
  onDiscard: (id: number) => void
  onClose: (id: number) => void
  onReopen: (id: number) => void
  onMenu: (id: number, at: { x: number; y: number }, opener: HTMLElement | null) => void
}

function dueTone(due: string, now: Date) {
  const d = new Date(due)
  const tomorrow = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 2)
  return d < tomorrow
}

type BodyProps = Omit<Props, 'index' | 'draggable'> & { cardRef?: Ref<HTMLElement>; dragging?: boolean }

function SortableCard(props: Omit<Props, 'draggable'>) {
  const { ref, isDragging } = useSortable({ id: props.task.id, index: props.index, group: props.status, type: 'item', accept: 'item' })
  return <CardBody {...props} cardRef={ref} dragging={isDragging} />
}

// TaskCard can be dragged by its whole body while the board is in manual order; a click that is not a drag opens it.
export const TaskCard = memo(function TaskCard({ draggable, ...props }: Props) {
  return draggable ? <SortableCard {...props} /> : <CardBody {...props} />
})

function CardBody({ task, status, source, now, onOpen, onAccept, onDiscard, onClose, onReopen, onMenu, cardRef, dragging }: BodyProps) {
  const style = STATUS_STYLE[status]
  const done = status === 'done'
  return (
    <article
      ref={cardRef}
      role="article"
      data-dragging={dragging || undefined}
      aria-label={task.title}
      onClick={(e) => {
        const hit = (e.target as Element).closest('button, a, input, textarea')
        if ((hit && !hit.hasAttribute('data-open')) || window.getSelection()?.toString()) return
        onOpen(task.id)
      }}
      onContextMenu={(e) => {
        e.preventDefault()
        const opener = e.currentTarget.querySelector<HTMLElement>('[data-open]')
        // A menu opened from the keyboard has no pointer position, so it opens under the card's title.
        const r = (opener ?? e.currentTarget).getBoundingClientRect()
        onMenu(task.id, e.clientX || e.clientY ? { x: e.clientX, y: e.clientY } : { x: r.left, y: r.bottom + 4 }, opener)
      }}
      className={cn(
        'group relative flex cursor-pointer flex-col gap-2.5 rounded-xl border p-3 transition-[opacity,box-shadow,filter,translate] duration-150',
        'hover:-translate-y-px hover:shadow-[0_8px_22px_rgba(0,0,0,0.38)] hover:brightness-110',
        'has-[[data-open]:focus-visible]:outline-2 has-[[data-open]:focus-visible]:outline-offset-2 has-[[data-open]:focus-visible]:outline-ink',
        'data-[dragging]:translate-y-0 data-[dragging]:opacity-50 data-[dragging]:shadow-[0_12px_32px_rgba(0,0,0,0.5)]',
      )}
      style={{ background: style.card, borderColor: style.border }}
    >
      {source && status === 'review' && (
        <span className="flex items-center gap-1.5 text-xs" style={{ color: style.muted }}>
          <BrandIcon brand={source.kind} size={13} />
          {source.name} · suggestion{task.confidence != null && ` · ${task.confidence}% sure`}
        </span>
      )}
      {task.auto_accepted && status === 'todo' && (
        <span className="flex items-center gap-1.5 text-xs" style={{ color: style.muted }}>
          {source && <BrandIcon brand={source.kind} size={13} />}
          <span className="flex-1">Added automatically{task.confidence != null && ` · ${task.confidence}% sure`}</span>
          <button type="button" onClick={() => onDiscard(task.id)} className="rounded-md px-1.5 py-0.5 hover:bg-white/10 hover:text-ink">
            Dismiss <span className="sr-only">“{task.title}”</span>
          </button>
        </span>
      )}
      <button type="button" data-open className={cn('cursor-pointer pr-4 text-left text-sm leading-5 font-medium outline-none', done && 'text-[#C9D6CD]')}>
        {task.title}
      </button>
      <div className="flex flex-wrap items-center gap-2">
        <AreaTag area={task.area} />
        <PriorityIcon priority={task.priority} />
        <span className="ml-auto font-mono text-[11px] tabular-nums" style={{ color: style.muted }}>
          #{task.id}
        </span>
      </div>
      {task.due && !done && (
        <span className={cn('flex items-center gap-1.5 text-xs', dueTone(task.due, now) ? 'text-accent-ink' : 'text-[#B8B8B8]')}>
          <CalendarDays aria-hidden className="size-3" />
          {dueLabel(task.due, now)}
          {task.repeat && (
            <span role="img" aria-label={`Repeats ${REPEAT_LABEL[task.repeat].toLowerCase()}`} title={REPEAT_LABEL[task.repeat]}>
              <Repeat aria-hidden className="size-3" />
            </span>
          )}
        </span>
      )}
      {task.snoozed_until && isSnoozed(task, now) && (
        <span className="flex items-center gap-1.5 text-xs text-[#B8B8B8]">
          <Moon aria-hidden className="size-3" />
          Until {dueLabel(task.snoozed_until, now)}
        </span>
      )}
      {task.proposed_due && !done && (
        <span className="flex items-center gap-1.5 self-start rounded-full bg-warn-soft px-2 py-0.5 text-xs text-warn">
          <CalendarClock aria-hidden className="size-3" />
          New date? {dueLabel(task.proposed_due, now)}
        </span>
      )}
      {status === 'review' && (
        <div className="flex gap-1.5">
          <button
            type="button"
            onClick={() => onAccept(task.id)}
            className="inline-flex h-[30px] flex-1 items-center justify-center gap-1.5 rounded-[9px] bg-ink text-[12.5px] font-semibold text-canvas hover:bg-white"
          >
            <Check aria-hidden className="size-3.5" strokeWidth={2.6} />
            Accept <span className="sr-only">“{task.title}”</span>
          </button>
          <button
            type="button"
            onClick={() => onDiscard(task.id)}
            className="h-[30px] flex-1 rounded-[9px] bg-[#3A2A2A] text-[12.5px] font-medium text-[#E8D2D0] hover:bg-[#463232]"
          >
            Dismiss <span className="sr-only">“{task.title}”</span>
          </button>
        </div>
      )}
      {status === 'likely_done' && (
        <div className="flex gap-1.5">
          <button
            type="button"
            onClick={() => onClose(task.id)}
            className="inline-flex h-[30px] flex-1 items-center justify-center gap-1.5 rounded-[9px] bg-ink text-[12.5px] font-semibold text-canvas hover:bg-white"
          >
            <Check aria-hidden className="size-3.5" strokeWidth={2.6} />
            Done <span className="sr-only">“{task.title}”</span>
          </button>
          <button
            type="button"
            onClick={() => onReopen(task.id)}
            className="inline-flex h-[30px] flex-1 items-center justify-center gap-1.5 rounded-[9px] bg-[#30354A] text-[12.5px] font-medium text-[#DCE0FF] hover:bg-[#3A4058]"
          >
            <Undo2 aria-hidden className="size-3.5" />
            Not yet <span className="sr-only">“{task.title}”</span>
          </button>
        </div>
      )}
    </article>
  )
}

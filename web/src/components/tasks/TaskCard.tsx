import { useSortable } from '@dnd-kit/react/sortable'
import { CalendarDays, Check, GripVertical, Undo2 } from 'lucide-react'
import { memo, type Ref } from 'react'
import type { Source, Task } from '@/api/client'
import { BrandIcon } from '@/components/brand/Brand'
import { PriorityIcon } from '@/components/ui/Icons'
import { AreaTag } from '@/components/ui/Tag'
import { STATUS_STYLE, type Status } from '@/lib/board'
import { dueLabel } from '@/lib/dates'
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
}

function dueTone(due: string, now: Date) {
  const d = new Date(due)
  const tomorrow = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 2)
  return d < tomorrow
}

type BodyProps = Omit<Props, 'index' | 'draggable'> & { cardRef?: Ref<HTMLElement>; handleRef?: Ref<HTMLButtonElement>; dragging?: boolean }

function SortableCard(props: Omit<Props, 'draggable'>) {
  const { ref, handleRef, isDragging } = useSortable({ id: props.task.id, index: props.index, group: props.status, type: 'item', accept: 'item' })
  return <CardBody {...props} cardRef={ref} handleRef={handleRef} dragging={isDragging} />
}

// TaskCard is sortable only while the board shows every task in manual order; filtered views render a static card.
export const TaskCard = memo(function TaskCard({ draggable, ...props }: Props) {
  return draggable ? <SortableCard {...props} /> : <CardBody {...props} />
})

function CardBody({ task, status, source, now, onOpen, onAccept, onDiscard, onClose, onReopen, cardRef, handleRef, dragging }: BodyProps) {
  const style = STATUS_STYLE[status]
  const done = status === 'done'
  return (
    <article
      ref={cardRef}
      data-dragging={dragging || undefined}
      aria-label={task.title}
      className={cn(
        'group relative flex flex-col gap-2.5 rounded-xl border p-3 transition-[opacity,box-shadow]',
        'data-[dragging]:opacity-50 data-[dragging]:shadow-[0_12px_32px_rgba(0,0,0,0.5)]',
      )}
      style={{ background: style.card, borderColor: style.border }}
    >
      {handleRef && (
        <button
          ref={handleRef}
          type="button"
          aria-label={`Move “${task.title}”`}
          className="absolute top-2 right-1.5 flex h-7 w-5 cursor-grab items-center justify-center rounded-md text-muted opacity-0 group-hover:opacity-100 focus-visible:opacity-100 active:cursor-grabbing"
        >
          <GripVertical aria-hidden className="size-3.5" />
        </button>
      )}
      {source && status === 'review' && (
        <span className="flex items-center gap-1.5 text-xs" style={{ color: style.muted }}>
          <BrandIcon brand={source.kind} size={13} />
          {source.name} · suggestion
        </span>
      )}
      <button
        type="button"
        onClick={() => onOpen(task.id)}
        className={cn('pr-4 text-left text-sm leading-5 font-medium', done && 'text-[#C9D6CD]')}
      >
        {task.title}
      </button>
      {(task.area || task.priority) && (
        <div className="flex flex-wrap items-center gap-2">
          <AreaTag area={task.area} />
          <PriorityIcon priority={task.priority} />
        </div>
      )}
      {task.due && !done && (
        <span className={cn('flex items-center gap-1.5 text-xs', dueTone(task.due, now) ? 'text-accent-ink' : 'text-[#B8B8B8]')}>
          <CalendarDays aria-hidden className="size-3" />
          {dueLabel(task.due, now)}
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
            Accept{' '}<span className="sr-only">“{task.title}”</span>
          </button>
          <button
            type="button"
            onClick={() => onDiscard(task.id)}
            className="h-[30px] flex-1 rounded-[9px] bg-[#3A2A2A] text-[12.5px] font-medium text-[#E8D2D0] hover:bg-[#463232]"
          >
            Dismiss{' '}<span className="sr-only">“{task.title}”</span>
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
            Done{' '}<span className="sr-only">“{task.title}”</span>
          </button>
          <button
            type="button"
            onClick={() => onReopen(task.id)}
            className="inline-flex h-[30px] flex-1 items-center justify-center gap-1.5 rounded-[9px] bg-[#30354A] text-[12.5px] font-medium text-[#DCE0FF] hover:bg-[#3A4058]"
          >
            <Undo2 aria-hidden className="size-3.5" />
            Not yet{' '}<span className="sr-only">“{task.title}”</span>
          </button>
        </div>
      )}
    </article>
  )
}

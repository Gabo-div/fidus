import { ArrowUpRight, CalendarClock, Check, ChevronRight, Copy, FileText, Moon, Trash2, Undo2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import type { Context, Source } from '@/api/client'
import {
  useAcceptTask,
  useDeleteTask,
  useDiscardTask,
  useMoveTask,
  useReopenTask,
  useSettleDue,
  useSnoozeTask,
  useTaskDetail,
  useUpdateTask,
} from '@/api/queries'
import { isSnoozed } from '@/lib/snooze'
import { SnoozeMenu } from './SnoozeMenu'
import { BrandIcon, BrandTile } from '@/components/brand/Brand'
import { LogoMark } from '@/components/brand/Logo'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Skeleton } from '@/components/ui/Empty'
import { StatusIcon } from '@/components/ui/Icons'
import { useToast } from '@/components/ui/toast-context'
import { STATUS_LABELS, STATUS_STYLE } from '@/lib/board'
import { dueLabel, fromLocalInput, timeAgo, toLocalInput } from '@/lib/dates'
import { MessageMarkdown } from './MessageMarkdown'
import { TaskFields, type TaskValues } from './TaskFields'

const dateTime = new Intl.DateTimeFormat('en-US', { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })

// Fold is the clickable title of a section the owner can close, with how many items it holds.
function Fold({ id, label, count }: { id: string; label: string; count: number }) {
  return (
    <summary className="flex cursor-pointer list-none items-center gap-1.5 rounded-lg py-1 text-[13px] font-medium text-ink-3 select-none hover:text-ink [&::-webkit-details-marker]:hidden">
      <ChevronRight aria-hidden className="size-3.5 transition-transform group-open:rotate-90" />
      <h3 id={id}>{label}</h3>
      <span className="rounded-full bg-hover px-1.5 text-[11.5px] text-muted">{count}</span>
    </summary>
  )
}

// A body past these folds behind Read more; the layout cannot be measured before it renders, so the text decides.
const FOLD_LINES = 8
const FOLD_CHARS = 600

function ContextCard({ item, source }: { item: Context; source?: Source }) {
  const brand = source?.kind ?? (item.kind === 'email' ? 'gmail' : 'whatsapp')
  const long = item.body.split('\n').length > FOLD_LINES || item.body.length > FOLD_CHARS
  const [open, setOpen] = useState(false)
  const clamp = long && !open ? 'line-clamp-[8]' : ''
  return (
    <article className="flex min-w-0 flex-col gap-2.5 rounded-2xl border border-[#2A2A2A] bg-surface p-3.5">
      <div className="flex items-center gap-2.5">
        <BrandTile brand={brand} size={32} />
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm font-medium">{item.author || 'Unknown'}</span>
          <span className="text-xs text-muted">
            {source?.name ?? 'Deleted source'} · {dateTime.format(new Date(item.sent_at))}
          </span>
        </span>
        {item.link && (
          <a
            href={item.link}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex h-[30px] shrink-0 items-center gap-1.5 rounded-full bg-hover px-2.5 text-[12.5px] font-medium text-ink no-underline hover:bg-[#2E2E2E]"
          >
            Open original <ArrowUpRight aria-hidden className="size-3" />
          </a>
        )}
      </div>
      {item.subject && <span className="text-sm leading-5 font-semibold [overflow-wrap:anywhere]">{item.subject}</span>}
      {item.kind === 'email' ? (
        <div data-body className={`text-[13.5px] leading-5 text-ink-3 [overflow-wrap:anywhere] ${clamp}`}>
          <MessageMarkdown text={item.body} />
        </div>
      ) : (
        <div
          data-body
          className={`max-w-[85%] min-w-0 self-start rounded-[4px_14px_14px_14px] bg-raised px-3 py-2 text-[13.5px] leading-[19px] [overflow-wrap:anywhere] ${clamp}`}
        >
          <MessageMarkdown text={item.body} />
        </div>
      )}
      {long && (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((o) => !o)}
          className="self-start rounded-md text-[12.5px] font-medium text-ink-3 underline underline-offset-2 hover:text-ink"
        >
          {open ? 'Show less' : 'Read more'}
        </button>
      )}
    </article>
  )
}

export function TaskSheet({
  id,
  sources,
  areas,
  onClose,
  onDismissed,
}: {
  id: number
  sources: Source[]
  areas: string[]
  onClose: () => void
  onDismissed?: (id: number) => void
}) {
  const detail = useTaskDetail(id)
  const update = useUpdateTask()
  const accept = useAcceptTask()
  const discard = useDiscardTask()
  const remove = useDeleteTask()
  const move = useMoveTask()
  const settleDue = useSettleDue()
  const reopen = useReopenTask()
  const snooze = useSnoozeTask()
  const toast = useToast()
  const [edited, setValues] = useState<TaskValues | null>(null)
  const task = detail.data?.task
  const values: TaskValues | null =
    edited ??
    (task
      ? {
          title: task.title,
          notes: task.notes,
          status: task.status,
          area: task.area,
          priority: task.priority as TaskValues['priority'],
          due: toLocalInput(task.due),
          repeat: task.repeat ?? '',
        }
      : null)

  const source = sources.find((s) => s.id === task?.source_id)
  const failed = () => toast.show('Could not save the task.', { tone: 'error' })

  function save(e: FormEvent) {
    e.preventDefault()
    if (!task || !values?.title.trim()) return
    const due = fromLocalInput(values.due)
    update.mutate(
      {
        id: task.id,
        body: {
          title: values.title.trim(),
          notes: values.notes,
          area: values.area.trim(),
          priority: values.priority || 'none',
          ...(due ? { due } : { clear_due: true }),
          repeat: (due && values.repeat) || 'none',
        },
      },
      {
        onSuccess: () => {
          if (values.status !== task.status) {
            move.mutate({ id: task.id, body: { status: values.status }, position: Number.MIN_SAFE_INTEGER }, { onError: failed })
          }
          toast.show('Changes saved')
          onClose()
        },
        onError: failed,
      },
    )
  }

  const sleeping = !!task && isSnoozed(task, new Date(detail.dataUpdatedAt))
  const snoozable = !!task && task.status !== 'done' && task.status !== 'likely_done' && !sleeping
  function snoozeUntil(until: Date | null) {
    if (!task) return
    snooze.mutate(
      { id: task.id, until: until && until.toISOString() },
      {
        onSuccess: () => {
          toast.show(until ? `Snoozed until ${dueLabel(until.toISOString())}` : 'Back on the board')
          onClose()
        },
        onError: failed,
      },
    )
  }

  const style = task ? STATUS_STYLE[task.status] : STATUS_STYLE.todo
  return (
    <Dialog
      open
      side
      onClose={onClose}
      title={task?.title ?? 'Task'}
      header={
        task && (
          <span className="flex items-center gap-2 self-start">
            <span
              className="inline-flex items-center gap-1.5 rounded-[7px] px-2.5 py-1 text-[13px] font-medium"
              style={{ background: style.label, color: style.labelInk }}
            >
              <StatusIcon status={task.status} color={style.accent} size={12} />
              {STATUS_LABELS[task.status]}
            </span>
            <button
              type="button"
              aria-label={`Copy task id ${task.id}`}
              title="Copy id"
              onClick={() =>
                navigator.clipboard.writeText(String(task.id)).then(
                  () => toast.show('Task id copied'),
                  () => toast.show('Could not copy the id.', { tone: 'error' }),
                )
              }
              className="inline-flex items-center gap-1 rounded-[7px] bg-hover px-2 py-1 font-mono text-[12.5px] text-ink-3 tabular-nums hover:text-ink"
            >
              #{task.id}
              <Copy aria-hidden className="size-3" />
            </button>
            {snoozable && <SnoozeMenu id="task-snooze" onSnooze={snoozeUntil} />}
          </span>
        )
      }
      footer={
        task && (
          <>
            {task.status !== 'review' && (
              <Button
                variant="ghost"
                className="mr-auto text-accent-ink"
                onClick={() =>
                  remove.mutate(task.id, {
                    onSuccess: () => {
                      toast.show('Task deleted')
                      onClose()
                    },
                    onError: failed,
                  })
                }
              >
                <Trash2 aria-hidden className="size-4" /> Delete
              </Button>
            )}
            <Button onClick={onClose}>Close</Button>
            <Button variant="primary" type="submit" form="task-sheet" disabled={update.isPending || !values?.title.trim()}>
              Save
            </Button>
          </>
        )
      }
    >
      {detail.isPending && (
        <div className="flex flex-col gap-4">
          <Skeleton className="h-8 w-3/4" />
          <Skeleton className="h-32" />
          <Skeleton className="h-40" />
        </div>
      )}
      {detail.isError && (
        <p role="alert" className="text-accent-ink">
          Could not load the task.
        </p>
      )}
      {task && values && (
        <>
          {sleeping && task.snoozed_until && (
            <div className="flex items-center gap-3 rounded-2xl border border-line-2 bg-surface p-4">
              <span className="flex flex-1 items-center gap-2 text-[13px] font-medium text-ink-3">
                <Moon aria-hidden className="size-3.5" />
                Snoozed until {dueLabel(task.snoozed_until)}
              </span>
              <Button size="sm" onClick={() => snoozeUntil(null)}>
                Wake now
              </Button>
            </div>
          )}
          {task.status === 'review' && (
            <div className="flex flex-col gap-3 rounded-2xl border border-[#3A2526] bg-[#221919] p-4">
              <span className="flex items-center gap-2 text-[13px] font-medium text-[#FFB3AE]">
                <LogoMark size={14} ink="#FFB3AE" tile="#221919" />
                Suggested{source ? ` from ${source.name}` : ''} · nothing changes until you decide
              </span>
              <div className="flex gap-2">
                <Button
                  variant="primary"
                  className="flex-1 justify-center"
                  onClick={() =>
                    accept.mutate(task.id, {
                      onSuccess: () => {
                        toast.show('Accepted into To do')
                        onClose()
                      },
                      onError: failed,
                    })
                  }
                >
                  <Check aria-hidden className="size-4" strokeWidth={2.4} /> Accept into To do
                </Button>
                <Button
                  className="flex-1 justify-center bg-[#3A2A2A] text-[#E8D2D0] hover:bg-[#463232]"
                  onClick={() =>
                    discard.mutate(task.id, {
                      onSuccess: () => {
                        if (onDismissed) onDismissed(task.id)
                        else toast.show('Suggestion dismissed')
                        onClose()
                      },
                      onError: failed,
                    })
                  }
                >
                  Dismiss
                </Button>
              </div>
            </div>
          )}

          {task.auto_accepted && task.status === 'todo' && (
            <div className="flex items-center gap-3 rounded-2xl border border-line-2 bg-surface p-4">
              <span className="flex flex-1 items-center gap-2 text-[13px] font-medium text-ink-3">
                <LogoMark size={14} ink="#B8B8B8" tile="#1C1C1C" />
                Added automatically{source ? ` from ${source.name}` : ''}
                {task.confidence != null && ` · ${task.confidence}% sure`}
              </span>
              <Button
                size="sm"
                className="bg-[#3A2A2A] text-[#E8D2D0] hover:bg-[#463232]"
                onClick={() =>
                  discard.mutate(task.id, {
                    onSuccess: () => {
                      if (onDismissed) onDismissed(task.id)
                      else toast.show('Suggestion dismissed')
                      onClose()
                    },
                    onError: failed,
                  })
                }
              >
                Dismiss
              </Button>
            </div>
          )}

          {task.proposed_due && task.status !== 'done' && (
            <section aria-labelledby="new-date" className="flex flex-col gap-3 rounded-2xl border border-warn/25 bg-warn-soft p-4">
              <span id="new-date" className="flex items-center gap-2 text-[13px] font-medium text-warn">
                <CalendarClock aria-hidden className="size-4" />
                New date proposed · only you can change it
              </span>
              <p className="text-[13.5px] leading-5 text-ink-2">
                {dueLabel(task.proposed_due)} instead of {task.due ? dueLabel(task.due) : 'no date'}. The update below says why.
              </p>
              <div className="flex gap-2">
                <Button
                  variant="primary"
                  className="flex-1 justify-center"
                  disabled={settleDue.isPending}
                  onClick={() => settleDue.mutate({ id: task.id, accept: true })}
                >
                  <Check aria-hidden className="size-4" strokeWidth={2.4} /> Use this date
                </Button>
                <Button className="flex-1 justify-center" disabled={settleDue.isPending} onClick={() => settleDue.mutate({ id: task.id, accept: false })}>
                  Keep current
                </Button>
              </div>
            </section>
          )}

          {task.status === 'likely_done' && (
            <div className="flex flex-col gap-3 rounded-2xl border border-[#30354A] bg-[#1A1C24] p-4">
              <span className="flex items-center gap-2 text-[13px] font-medium text-[#C9CEFA]">
                <LogoMark size={14} ink="#C9CEFA" tile="#1A1C24" />
                Fidus read that this is finished · only you can close it
              </span>
              <div className="flex gap-2">
                <Button
                  variant="primary"
                  className="flex-1 justify-center"
                  onClick={() =>
                    move.mutate(
                      { id: task.id, body: { status: 'done' }, position: Number.MIN_SAFE_INTEGER },
                      {
                        onSuccess: () => {
                          toast.show('Marked as done')
                          onClose()
                        },
                        onError: failed,
                      },
                    )
                  }
                >
                  <Check aria-hidden className="size-4" strokeWidth={2.4} /> Mark as done
                </Button>
                <Button
                  className="flex-1 justify-center"
                  onClick={() =>
                    reopen.mutate(task.id, {
                      onSuccess: () => {
                        toast.show('Back on the board')
                        onClose()
                      },
                      onError: failed,
                    })
                  }
                >
                  <Undo2 aria-hidden className="size-4" /> Not yet
                </Button>
              </div>
            </div>
          )}

          <form id="task-sheet" onSubmit={save} className="flex flex-col gap-[18px]">
            <TaskFields
              values={values}
              onChange={setValues}
              areas={areas}
              statuses={
                task.status === 'review'
                  ? ['review']
                  : task.status === 'likely_done'
                    ? ['todo', 'doing', 'waiting', 'likely_done', 'done']
                    : ['todo', 'doing', 'waiting', 'done']
              }
            />
          </form>

          <dl className="grid grid-cols-[120px_1fr] gap-y-2 text-[13.5px]">
            <dt className="text-muted">Source</dt>
            <dd className="flex items-center gap-2">
              {source ? (
                <>
                  <BrandIcon brand={source.kind} size={15} />
                  {source.name}
                </>
              ) : task.source_id ? (
                'Deleted source'
              ) : (
                <>
                  <FileText aria-hidden className="size-4 text-muted" />
                  Created by you
                </>
              )}
            </dd>
            <dt className="text-muted">Created</dt>
            <dd>{timeAgo(task.created_at)}</dd>
          </dl>

          {(detail.data?.updates?.length ?? 0) > 0 && (
            <section aria-labelledby="updates">
              <details open className="group flex flex-col">
                <Fold id="updates" label="Updates" count={detail.data?.updates?.length ?? 0} />
                <ol className="mt-2 flex flex-col gap-1.5">
                  {detail.data?.updates?.map((u) => {
                    const from = sources.find((s) => s.id === u.source_id)
                    return (
                      <li key={u.id} className="flex flex-col gap-0.5 rounded-xl bg-surface px-3 py-2.5">
                        <span className="text-[13.5px] leading-5">{u.detail}</span>
                        <span className="text-xs text-muted">
                          {from ? `${from.name} · ` : ''}
                          {timeAgo(u.at)}
                        </span>
                      </li>
                    )
                  })}
                </ol>
              </details>
            </section>
          )}

          {(detail.data?.context.length ?? 0) > 0 && (
            <section aria-labelledby="ctx">
              <details className="group flex flex-col">
                <Fold id="ctx" label="Original context" count={detail.data?.context.length ?? 0} />
                <div className="mt-2.5 flex flex-col gap-2.5">
                  {detail.data?.context.map((c) => (
                    <ContextCard key={c.id} item={c} source={sources.find((s) => s.id === c.source_id)} />
                  ))}
                </div>
              </details>
            </section>
          )}
        </>
      )}
    </Dialog>
  )
}

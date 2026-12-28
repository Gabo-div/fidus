import { isSnoozed } from './snooze'
import type { Task } from '@/api/client'

export type { Task }
export type Status = Task['status']

export const STATUSES: Status[] = ['review', 'todo', 'doing', 'waiting', 'likely_done', 'done']

export const STATUS_LABELS: Record<Status, string> = {
  review: 'To review',
  todo: 'To do',
  doing: 'In progress',
  waiting: 'Waiting',
  likely_done: 'Probably done',
  done: 'Done',
}

export type Sort = 'manual' | 'due' | 'priority' | 'newest'

const PRIORITY_RANK: Record<string, number> = { high: 0, medium: 1, low: 2 }
const time = (iso?: string | null) => (iso ? new Date(iso).getTime() : Infinity)

// compare orders a column: by hand (position), by the nearest due date, by priority, or newest first; ties keep the manual order.
function compare(sort: Sort) {
  return (a: Task, b: Task) => {
    const manual = a.position - b.position
    switch (sort) {
      case 'due':
        return time(a.due) - time(b.due) || manual
      case 'priority':
        return (PRIORITY_RANK[a.priority] ?? 3) - (PRIORITY_RANK[b.priority] ?? 3) || manual
      case 'newest':
        return time(b.created_at) - time(a.created_at) || manual
      default:
        return manual
    }
  }
}

export function groupByStatus(tasks: Task[], sort: Sort = 'manual'): Record<Status, Task[]> {
  const grouped = Object.fromEntries(STATUSES.map((s) => [s, [] as Task[]])) as Record<Status, Task[]>
  for (const task of tasks) grouped[task.status].push(task)
  for (const column of Object.values(grouped)) column.sort(compare(sort))
  return grouped
}

export function afterId(ids: number[], id: number): number | null {
  const index = ids.indexOf(id)
  if (index === -1) throw new Error(`task ${id} is not in the column`)
  return index === 0 ? null : ids[index - 1]
}

// dropPosition mirrors the server: right after `after` in the whole column, counting the tasks a filter hides.
export function dropPosition(tasks: Task[], status: Status, id: number, after: number | null): number {
  const positions = tasks
    .filter((t) => t.status === status && t.id !== id)
    .map((t) => t.position)
    .sort((a, b) => a - b)
  if (after === null) return positions.length ? positions[0] - 1 : 1
  const prev = tasks.find((t) => t.id === after)!.position
  const next = positions.find((p) => p > prev)
  return next === undefined ? prev + 1 : (prev + next) / 2
}

// Column colors follow Notion: a tinted column, a darker card and a colored label per status.
export const STATUS_STYLE: Record<Status, { column: string; card: string; border: string; label: string; labelInk: string; accent: string; muted: string }> = {
  review: { column: '#221919', card: '#2E2020', border: '#47292A', label: '#5E2422', labelInk: '#FFD9D6', accent: '#FF8A8A', muted: '#C9A9A7' },
  todo: { column: '#1C1C1C', card: '#262626', border: '#2E2E2E', label: '#383838', labelInk: '#E6E6E6', accent: '#B8B8B8', muted: '#9A9A9A' },
  doing: { column: '#171D26', card: '#1F2836', border: '#2A3546', label: '#22406A', labelInk: '#D3E5FB', accent: '#8FBDF2', muted: '#8FA6C4' },
  waiting: { column: '#221F15', card: '#2C281B', border: '#3D3622', label: '#5C4A1A', labelInk: '#F6E4B4', accent: '#E8C46A', muted: '#B5A77E' },
  likely_done: { column: '#1A1C24', card: '#232633', border: '#30354A', label: '#3A3F66', labelInk: '#DCE0FF', accent: '#A9B2F5', muted: '#A2A7C9' },
  done: { column: '#17201A', card: '#1E2A22', border: '#28382D', label: '#24503A', labelInk: '#D2F0DD', accent: '#7FD3A1', muted: '#8DAF98' },
}

// waitsForOwner is what an agent brought that only the owner can settle: a proposal, a task it thinks is done, or a
// new date it read. A snoozed one waits until it wakes.
export const waitsForOwner = (t: Task) =>
  !isSnoozed(t, new Date()) && (t.status === 'review' || t.status === 'likely_done' || (!!t.proposed_due && t.status !== 'done'))

// The title is the button that opens a card, and it covers most of the card, so a press on it may still drag;
// other controls keep their clicks.
export function blocksDrag(target: Element): boolean {
  const control = target.closest('button, a[href], input, select, textarea, [contenteditable]:not([contenteditable="false"])')
  return control !== null && !control.hasAttribute('data-open')
}

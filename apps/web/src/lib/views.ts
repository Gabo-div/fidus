import type { Task } from '@/api/types/tasks'
import { isSnoozed } from './snooze'

export type View = 'board' | 'today' | 'week' | 'overdue' | 'waiting' | 'area' | 'snoozed'

export type TaskFilter = {
  view: View
  areas?: string[]
  query?: string
}

const normalize = (s: string) =>
  s
    .normalize('NFD')
    .replace(/\p{Diacritic}/gu, '')
    .toLowerCase()

function startOfDay(d: Date) {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate())
}

function addDays(d: Date, n: number) {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + n)
}

function dueBefore(task: Task, limit: Date) {
  return task.status !== 'done' && !!task.due && new Date(task.due) < limit
}

export function isOverdue(task: Task, now: Date) {
  return dueBefore(task, now)
}

export function overdueCount(tasks: Task[], now: Date) {
  return tasks.filter((t) => isOverdue(t, now) && !isSnoozed(t, now)).length
}

export function filterTasks(tasks: Task[], filter: TaskFilter, now: Date): Task[] {
  const today = startOfDay(now)
  const query = filter.query?.trim() ? normalize(filter.query.trim()) : ''
  const areas = filter.areas ? new Set(filter.areas) : null
  return tasks.filter((t) => {
    if (isSnoozed(t, now) !== (filter.view === 'snoozed')) return false
    if (areas && !areas.has(t.area)) return false
    if (query && !normalize(`${t.title} ${t.notes}`).includes(query)) return false
    switch (filter.view) {
      case 'today':
        return dueBefore(t, addDays(today, 1))
      case 'week':
        return dueBefore(t, addDays(today, 7))
      case 'overdue':
        return isOverdue(t, now)
      case 'waiting':
        return t.status === 'waiting'
      default:
        return true
    }
  })
}

export function areasOf(tasks: Task[]) {
  const counts = new Map<string, number>()
  for (const t of tasks) counts.set(t.area, (counts.get(t.area) ?? 0) + 1)
  return [...counts].map(([area, count]) => ({ area, count })).sort((a, b) => (a.area === '' ? 1 : b.area === '' ? -1 : a.area.localeCompare(b.area, 'en')))
}

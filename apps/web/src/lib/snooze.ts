import type { Task } from '@/api/types/tasks'

export const isSnoozed = (t: Task, now: Date) => !!t.snoozed_until && new Date(t.snoozed_until) > now

const at = (d: Date, days: number, hour: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + days, hour, 0)

// snoozeOptions are the quick choices: in three hours while the day still has room, tomorrow morning and next Monday morning.
export function snoozeOptions(now: Date): { label: string; at: Date }[] {
  const options = []
  if (now.getHours() < 18) options.push({ label: 'Later today', at: new Date(now.getTime() + 3 * 3_600_000) })
  options.push({ label: 'Tomorrow', at: at(now, 1, 9) })
  options.push({ label: 'Next week', at: at(now, (8 - now.getDay()) % 7 || 7, 9) })
  return options
}

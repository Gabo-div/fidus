import { useEffect, useRef } from 'react'
import { useNavigate } from 'react-router'
import type { Task } from '@/api/client'
import { useTasks } from '@/api/queries'
import { useToast } from '@/components/ui/toast-context'
import { waitsForOwner } from '@/lib/board'
import { chime } from '@/lib/chime'
import { soundOn } from '@/lib/sound'
import { isSnoozed } from '@/lib/snooze'

// useTaskAlerts tells the owner what agents brought while the page stayed open: a toast with a chime they can mute, a desktop notification when
// they turned those on and the tab is hidden, and the count of what waits for them in the tab title.
export function useTaskAlerts() {
  const tasks = useTasks()
  const toast = useToast()
  const navigate = useNavigate()
  const known = useRef<Map<number, Pick<Task, 'status' | 'proposed_due'> & { snoozed: boolean }> | null>(null)
  const waiting = tasks.data?.filter(waitsForOwner).length ?? 0

  useEffect(() => {
    document.title = waiting > 0 ? `(${waiting}) Fidus` : 'Fidus'
  }, [waiting])

  useEffect(() => {
    if (!tasks.data) return
    const before = known.current
    const now = new Date()
    known.current = new Map(tasks.data.map((t) => [t.id, { status: t.status, proposed_due: t.proposed_due, snoozed: isSnoozed(t, now) }]))
    if (!before) return
    const proposed = tasks.data.filter((t) => t.status === 'review' && !before.has(t.id))
    const done = tasks.data.filter((t) => t.status === 'likely_done' && before.get(t.id)?.status !== 'likely_done')
    const added = tasks.data.filter((t) => t.auto_accepted && t.status === 'todo' && !before.has(t.id))
    const dated = tasks.data.filter((t) => t.proposed_due && t.status !== 'done' && before.has(t.id) && before.get(t.id)?.proposed_due !== t.proposed_due)
    const woke = tasks.data.filter((t) => t.snoozed_until && before.get(t.id)?.snoozed && !isSnoozed(t, now))
    const alerts: { text: string; id?: number }[] = []
    if (proposed.length === 1) alerts.push({ text: `New task to review: ${proposed[0].title}`, id: proposed[0].id })
    else if (proposed.length > 1) alerts.push({ text: `${proposed.length} new tasks to review` })
    if (added.length === 1) alerts.push({ text: `Added to To do: ${added[0].title}`, id: added[0].id })
    else if (added.length > 1) alerts.push({ text: `${added.length} tasks added to To do` })
    if (done.length === 1) alerts.push({ text: `Probably done: ${done[0].title}`, id: done[0].id })
    else if (done.length > 1) alerts.push({ text: `${done.length} tasks are probably done` })
    if (dated.length === 1) alerts.push({ text: `New date proposed: ${dated[0].title}`, id: dated[0].id })
    else if (dated.length > 1) alerts.push({ text: `${dated.length} new dates proposed` })
    if (woke.length === 1) alerts.push({ text: `Back from snooze: ${woke[0].title}`, id: woke[0].id })
    else if (woke.length > 1) alerts.push({ text: `${woke.length} tasks are back from snooze` })
    if (alerts.length > 0 && soundOn()) chime()
    for (const a of alerts) {
      const open = () => navigate(a.id ? `/board?task=${a.id}` : '/board')
      toast.show(a.text, { action: { label: 'Open', run: open } })
      if (typeof Notification !== 'undefined' && Notification.permission === 'granted' && document.hidden) {
        const n = new Notification('Fidus', { body: a.text, tag: 'fidus-tasks' })
        n.onclick = () => {
          window.focus()
          open()
        }
      }
    }
  }, [tasks.data, tasks.dataUpdatedAt, toast, navigate])
}

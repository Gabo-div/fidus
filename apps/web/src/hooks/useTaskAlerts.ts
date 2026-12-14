import { useEffect, useRef } from 'react'
import { useNavigate } from 'react-router'
import type { Task } from '@/api/client'
import { useTasks } from '@/api/queries'
import { useToast } from '@/components/ui/toast-context'

const waits = (t: Task) => t.status === 'review' || t.status === 'likely_done'

// useTaskAlerts tells the owner what agents brought while the page stayed open: a toast, a desktop notification when
// they turned those on and the tab is hidden, and the count of what waits for them in the tab title.
export function useTaskAlerts() {
  const tasks = useTasks()
  const toast = useToast()
  const navigate = useNavigate()
  const known = useRef<Map<number, Task['status']> | null>(null)
  const waiting = tasks.data?.filter(waits).length ?? 0

  useEffect(() => {
    document.title = waiting > 0 ? `(${waiting}) Fidus` : 'Fidus'
  }, [waiting])

  useEffect(() => {
    if (!tasks.data) return
    const before = known.current
    known.current = new Map(tasks.data.map((t) => [t.id, t.status]))
    if (!before) return
    const proposed = tasks.data.filter((t) => t.status === 'review' && !before.has(t.id))
    const done = tasks.data.filter((t) => t.status === 'likely_done' && before.get(t.id) !== 'likely_done')
    const alerts: { text: string; id?: number }[] = []
    if (proposed.length === 1) alerts.push({ text: `New task to review: ${proposed[0].title}`, id: proposed[0].id })
    else if (proposed.length > 1) alerts.push({ text: `${proposed.length} new tasks to review` })
    if (done.length === 1) alerts.push({ text: `Probably done: ${done[0].title}`, id: done[0].id })
    else if (done.length > 1) alerts.push({ text: `${done.length} tasks are probably done` })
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
  }, [tasks.data, toast, navigate])
}

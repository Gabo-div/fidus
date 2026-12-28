import { Blocks, Bot, BookMarked, Cable, LayoutGrid, Plus, Search, Send, SquareKanban, ToggleRight, Workflow, HeartPulse } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useNavigate } from 'react-router'
import { useTasks } from '@/api/queries'
import { StatusIcon } from '@/components/ui/Icons'
import { STATUS_STYLE } from '@/lib/board'
import { filterTasks } from '@/lib/views'
import { cn } from '@/lib/utils'

type Entry = { id: string; label: string; hint: string; icon: ReactNode; run: () => void }

export function CommandPalette({ open, onClose }: { open: boolean; onClose: () => void }) {
  if (!open) return null
  return createPortal(<Palette onClose={onClose} />, document.body)
}

function Palette({ onClose }: { onClose: () => void }) {
  const navigate = useNavigate()
  const tasks = useTasks()
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const input = useRef<HTMLInputElement>(null)
  const previous = useRef(document.activeElement as HTMLElement | null)

  useEffect(() => {
    input.current?.focus()
    const back = previous.current
    return () => back?.focus()
  }, [])

  const go = (to: string) => () => {
    onClose()
    navigate(to)
  }

  const entries = useMemo<Entry[]>(() => {
    const actions: Entry[] = [
      { id: 'new', label: 'New task', hint: 'C', icon: <Plus className="size-4" />, run: go('/board?new=1') },
      { id: 'home', label: 'Go to Overview', hint: 'Page', icon: <LayoutGrid className="size-4" />, run: go('/') },
      { id: 'board', label: 'Go to Board', hint: 'Page', icon: <SquareKanban className="size-4" />, run: go('/board') },
      { id: 'memory', label: 'Go to Memory', hint: 'Page', icon: <BookMarked className="size-4" />, run: go('/memory') },
      { id: 'modes', label: 'Go to Modes', hint: 'Page', icon: <ToggleRight className="size-4" />, run: go('/modes') },
      { id: 'flow', label: 'Go to Flow', hint: 'Page', icon: <Workflow className="size-4" />, run: go('/flow') },
      { id: 'sources', label: 'Go to Sources', hint: 'Page', icon: <Cable className="size-4" />, run: go('/sources') },
      { id: 'agents', label: 'Go to Agents', hint: 'Page', icon: <Bot className="size-4" />, run: go('/agents') },
      { id: 'health', label: 'Go to Health', hint: 'Page', icon: <HeartPulse className="size-4" />, run: go('/health') },
      { id: 'outputs', label: 'Go to Outputs', hint: 'Page', icon: <Send className="size-4" />, run: go('/outputs') },
      { id: 'integrations', label: 'Go to Integrations', hint: 'Page', icon: <Blocks className="size-4" />, run: go('/integrations') },
    ]
    const q = query.trim().toLowerCase()
    const matchedActions = q ? actions.filter((a) => a.label.toLowerCase().includes(q)) : actions
    const found = q
      ? filterTasks(tasks.data ?? [], { view: 'board', query: q }, new Date())
          .slice(0, 8)
          .map<Entry>((t) => ({
            id: `task-${t.id}`,
            label: t.title,
            hint: 'Task',
            icon: <StatusIcon status={t.status} color={STATUS_STYLE[t.status].accent} />,
            run: go(`/board?task=${t.id}`),
          }))
      : []
    return [...found, ...matchedActions]
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, tasks.data])

  useEffect(() => setActive(0), [query])

  function onKeyDown(e: React.KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActive((i) => Math.min(entries.length - 1, i + 1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActive((i) => Math.max(0, i - 1))
    } else if (e.key === 'Enter') {
      e.preventDefault()
      entries[active]?.run()
    } else if (e.key === 'Escape') {
      e.preventDefault()
      onClose()
    }
  }

  return (
    <div className="fixed inset-0 z-50">
      <div aria-hidden className="absolute inset-0 bg-black/55" onClick={onClose} />
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Search"
        className="absolute top-[14vh] left-1/2 flex w-[min(600px,calc(100%-32px))] -translate-x-1/2 flex-col overflow-hidden rounded-[22px] border border-[#2A2A2A] bg-[#1A1A1A] shadow-[0_40px_100px_rgba(0,0,0,0.7)] animate-[pop_120ms_ease-out]"
      >
        <div className="flex h-14 items-center gap-3 border-b border-[#262626] px-4">
          <Search aria-hidden className="size-[18px] text-muted" />
          <input
            ref={input}
            name="q"
            role="combobox"
            aria-label="Search tasks or actions"
            aria-expanded="true"
            aria-controls="palette-list"
            aria-activedescendant={entries[active] ? `palette-${entries[active].id}` : undefined}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={onKeyDown}
            placeholder="Search a task or type an action…"
            className="h-full flex-1 bg-transparent text-[15px] text-ink outline-none placeholder:text-faint"
          />
        </div>
        <ul id="palette-list" role="listbox" aria-label="Results" className="max-h-[50vh] overflow-auto p-2">
          {entries.length === 0 && <li className="px-3 py-6 text-center text-sm text-muted">Nothing matches “{query}”.</li>}
          {entries.map((e, i) => (
            <li
              key={e.id}
              id={`palette-${e.id}`}
              role="option"
              aria-selected={i === active}
              onMouseEnter={() => setActive(i)}
              onClick={e.run}
              className={cn('flex h-10 cursor-pointer items-center gap-3 rounded-xl px-3 text-sm text-ink-2', i === active && 'bg-hover text-ink')}
            >
              <span className="flex size-5 items-center justify-center text-muted">{e.icon}</span>
              <span className="flex-1 truncate">{e.label}</span>
              <span className="text-xs text-muted">{e.hint}</span>
            </li>
          ))}
        </ul>
      </div>
    </div>
  )
}

import { describe, expect, it } from 'vitest'
import type { Task } from '@/api/types/tasks'
import { areasOf, filterTasks, overdueCount } from './views'

const now = new Date('2026-12-11T15:00:00')
let id = 0
function task(over: Partial<Task>): Task {
  id += 1
  return { id, title: `t${id}`, notes: '', status: 'todo', area: '', priority: '', position: id, source_id: null, created_at: '', updated_at: '', ...over }
}

const at = (s: string) => new Date(s).toISOString()

describe('filterTasks', () => {
  const tasks = [
    task({ title: 'Pagar factura', area: 'personal', due: at('2026-12-11T20:00:00') }),
    task({ title: 'Ayer', area: 'trabajo', due: at('2026-12-10T09:00:00') }),
    task({ title: 'Hecha ayer', status: 'done', due: at('2026-12-10T09:00:00') }),
    task({ title: 'En cinco días', area: 'trabajo', due: at('2026-12-16T09:00:00') }),
    task({ title: 'En diez días', due: at('2026-12-21T09:00:00') }),
    task({ title: 'Respuesta del contador', status: 'waiting', notes: 'Le escribí por WhatsApp' }),
  ]
  const titles = (list: Task[]) => list.map((t) => t.title)

  it('shows everything on the board', () => {
    expect(filterTasks(tasks, { view: 'board' }, now)).toHaveLength(6)
  })

  it('today keeps what is due today or already late and not done', () => {
    expect(titles(filterTasks(tasks, { view: 'today' }, now))).toEqual(['Pagar factura', 'Ayer'])
  })

  it('this week covers the next seven days', () => {
    expect(titles(filterTasks(tasks, { view: 'week' }, now))).toEqual(['Pagar factura', 'Ayer', 'En cinco días'])
  })

  it('overdue ignores finished tasks', () => {
    expect(titles(filterTasks(tasks, { view: 'overdue' }, now))).toEqual(['Ayer'])
    expect(overdueCount(tasks, now)).toBe(1)
  })

  it('waiting keeps the waiting column', () => {
    expect(titles(filterTasks(tasks, { view: 'waiting' }, now))).toEqual(['Respuesta del contador'])
  })

  it('filters by area, including tasks without one', () => {
    expect(titles(filterTasks(tasks, { view: 'board', areas: ['trabajo'] }, now))).toEqual(['Ayer', 'En cinco días'])
    expect(filterTasks(tasks, { view: 'board', areas: [''] }, now)).toHaveLength(3)
  })

  it('searches titles and notes ignoring case and accents', () => {
    expect(titles(filterTasks(tasks, { view: 'board', query: 'DIAS' }, now))).toEqual(['En cinco días', 'En diez días'])
    expect(titles(filterTasks(tasks, { view: 'board', query: 'whatsapp' }, now))).toEqual(['Respuesta del contador'])
  })
})

describe('areasOf', () => {
  it('lists areas with counts, the empty area last', () => {
    expect(areasOf([task({ area: 'trabajo' }), task({ area: 'personal' }), task({ area: 'trabajo' }), task({ area: '' })])).toEqual([
      { area: 'personal', count: 1 },
      { area: 'trabajo', count: 2 },
      { area: '', count: 1 },
    ])
  })
})

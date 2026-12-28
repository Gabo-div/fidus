import { describe, expect, it } from 'vitest'
import { afterId, blocksDrag, dropPosition, groupByStatus, type Task } from './board'

const task = (id: number, status: Task['status'], position: number): Task => ({
  id,
  status,
  position,
  title: `t${id}`,
  notes: '',
  area: '',
  priority: '',
  created_at: '2026-12-11T00:00:00Z',
  updated_at: '2026-12-11T00:00:00Z',
})

describe('groupByStatus', () => {
  it('puts every column in position order, including empty ones', () => {
    const grouped = groupByStatus([task(1, 'todo', 2), task(2, 'todo', 1), task(3, 'done', 1)])
    expect(grouped.todo.map((t) => t.id)).toEqual([2, 1])
    expect(grouped.done.map((t) => t.id)).toEqual([3])
    expect(grouped.review).toEqual([])
    expect(Object.keys(grouped)).toEqual(['review', 'todo', 'doing', 'waiting', 'likely_done', 'done'])
  })
})

describe('afterId', () => {
  it('is the task right before the moved one', () => {
    expect(afterId([4, 7, 9], 7)).toBe(4)
    expect(afterId([4, 7, 9], 9)).toBe(7)
  })
  it('is null when the task goes first', () => {
    expect(afterId([7, 4], 7)).toBeNull()
  })
  it('throws when the task is not in the column', () => {
    expect(() => afterId([1, 2], 3)).toThrow()
  })
})

describe('dropPosition', () => {
  const column = [task(1, 'todo', 1), task(2, 'todo', 2), task(3, 'todo', 3), task(9, 'doing', 1)]

  it('places the task right after the given one in the whole column, hidden tasks included', () => {
    expect(dropPosition(column, 'todo', 9, 1)).toBe(1.5)
    expect(dropPosition(column, 'todo', 9, 3)).toBe(4)
  })

  it('places it first without a task before it, and at 1 in an empty column', () => {
    expect(dropPosition(column, 'todo', 9, null)).toBe(0)
    expect(dropPosition(column, 'done', 9, null)).toBe(1)
  })

  it('ignores the moved task itself', () => {
    expect(dropPosition(column, 'todo', 2, 1)).toBe(2)
  })
})

describe('blocksDrag', () => {
  const card = () => {
    const article = document.createElement('article')
    article.innerHTML = `<span id="meta">Gmail</span><button data-open><b id="title">Pay rent</b></button><button id="accept">Accept</button><a id="link" href="https://example.com">link</a><input id="field" />`
    return article
  }

  it('lets a press on the card or its title start a drag', () => {
    const c = card()
    expect(blocksDrag(c)).toBe(false)
    expect(blocksDrag(c.querySelector('#meta')!)).toBe(false)
    expect(blocksDrag(c.querySelector('[data-open]')!)).toBe(false)
    expect(blocksDrag(c.querySelector('#title')!)).toBe(false)
  })

  it('keeps the other controls clickable', () => {
    const c = card()
    for (const id of ['accept', 'link', 'field']) expect(blocksDrag(c.querySelector(`#${id}`)!)).toBe(true)
  })
})

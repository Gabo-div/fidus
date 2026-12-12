import { describe, expect, it } from 'vitest'
import { dueLabel, timeAgo } from './dates'

const now = new Date('2026-12-11T15:00:00')

describe('dueLabel', () => {
  it('names today and tomorrow and dates the rest', () => {
    expect(dueLabel(new Date('2026-12-11T20:00:00').toISOString(), now)).toBe('Today, 8:00 PM')
    expect(dueLabel(new Date('2026-12-12T08:00:00').toISOString(), now)).toBe('Tomorrow, 8:00 AM')
    expect(dueLabel(new Date('2026-12-15T11:00:00').toISOString(), now)).toMatch(/^Dec 15/)
  })
})

describe('timeAgo', () => {
  it('reads like a person would say it', () => {
    expect(timeAgo(new Date('2026-12-11T14:59:40').toISOString(), now)).toBe('just now')
    expect(timeAgo(new Date('2026-12-11T14:48:00').toISOString(), now)).toBe('12 min ago')
    expect(timeAgo(new Date('2026-12-11T13:00:00').toISOString(), now)).toBe('2 h ago')
    expect(timeAgo(new Date('2026-12-10T09:00:00').toISOString(), now)).toBe('yesterday')
    expect(timeAgo(new Date('2026-12-07T09:00:00').toISOString(), now)).toBe('4 days ago')
  })
})

export const DAYS = [
  { value: 1, short: 'M', name: 'Monday' },
  { value: 2, short: 'T', name: 'Tuesday' },
  { value: 3, short: 'W', name: 'Wednesday' },
  { value: 4, short: 'T', name: 'Thursday' },
  { value: 5, short: 'F', name: 'Friday' },
  { value: 6, short: 'S', name: 'Saturday' },
  { value: 0, short: 'S', name: 'Sunday' },
]

export function daysLabel(days: number[]) {
  const set = [...new Set(days)].sort((a, b) => a - b).join(',')
  if (set === '0,1,2,3,4,5,6') return 'Every day'
  if (set === '1,2,3,4,5') return 'Weekdays'
  if (set === '0,6') return 'Weekends'
  return DAYS.filter((d) => days.includes(d.value))
    .map((d) => d.name.slice(0, 3))
    .join(', ')
}

export function scheduleLabel(times: string[], days: number[]) {
  return `${[...times].sort().join(', ')} · ${daysLabel(days)}`
}

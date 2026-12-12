export const SYNC_CHOICES = [5, 15, 30, 60, 180, 360, 720, 1440]

export function minutesLabel(m: number) {
  if (m < 60) return `${m} min`
  const h = m / 60
  return h === 24 ? '24 h' : `${h} h`
}

export function syncOptions(defaultMinutes: number | undefined) {
  return [
    { value: 'default', label: defaultMinutes ? `Default (${minutesLabel(defaultMinutes)})` : 'Default' },
    ...SYNC_CHOICES.map((m) => ({ value: String(m), label: minutesLabel(m) })),
  ]
}

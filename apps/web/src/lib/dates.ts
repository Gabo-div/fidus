const dateTime = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
const time = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit' })
const longDate = new Intl.DateTimeFormat('en-US', { weekday: 'long', month: 'long', day: 'numeric' })

export function formatDue(iso: string) {
  return dateTime.format(new Date(iso))
}

function dayDiff(a: Date, b: Date) {
  const start = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  return Math.round((start(a) - start(b)) / 86_400_000)
}

export function dueLabel(iso: string, now = new Date()) {
  const d = new Date(iso)
  const diff = dayDiff(d, now)
  if (diff === 0) return `Today, ${time.format(d)}`
  if (diff === 1) return `Tomorrow, ${time.format(d)}`
  return dateTime.format(d)
}

export function timeAgo(iso: string, now = new Date()) {
  const d = new Date(iso)
  const minutes = Math.floor((now.getTime() - d.getTime()) / 60_000)
  if (minutes < 1) return 'just now'
  if (minutes < 60) return `${minutes} min ago`
  const days = dayDiff(now, d)
  if (days === 0) return `${Math.floor(minutes / 60)} h ago`
  if (days === 1) return 'yesterday'
  return `${days} days ago`
}

export function todayLabel(now = new Date()) {
  const s = longDate.format(now)
  return s.charAt(0).toUpperCase() + s.slice(1)
}

export function toLocalInput(iso?: string | null) {
  if (!iso) return ''
  const d = new Date(iso)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function fromLocalInput(value: string) {
  return value ? new Date(value).toISOString() : undefined
}

// elapsed is how long something has run, as a short label: 12s, 5m, 1h 37m.
export function elapsed(since: string, now = new Date()) {
  const seconds = Math.max(0, Math.floor((now.getTime() - new Date(since).getTime()) / 1000))
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m`
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`
}

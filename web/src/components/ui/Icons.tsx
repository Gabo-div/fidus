import type { Status } from '@/lib/board'

const statusPaths: Record<Status, (c: string) => React.ReactNode> = {
  review: (c) => <circle cx="7" cy="7" r="5.5" fill="none" stroke={c} strokeWidth="1.6" strokeDasharray="2.2 2" />,
  todo: (c) => <circle cx="7" cy="7" r="5.5" fill="none" stroke={c} strokeWidth="1.6" />,
  doing: (c) => (
    <>
      <circle cx="7" cy="7" r="5.5" fill="none" stroke={c} strokeWidth="1.6" />
      <path d="M7 3.5 A3.5 3.5 0 0 1 7 10.5 Z" fill={c} />
    </>
  ),
  waiting: (c) => (
    <>
      <circle cx="7" cy="7" r="5.5" fill="none" stroke={c} strokeWidth="1.6" />
      <path d="M7 4.5V7l1.6 1" fill="none" stroke={c} strokeWidth="1.4" strokeLinecap="round" />
    </>
  ),
  likely_done: (c) => (
    <>
      <circle cx="7" cy="7" r="5.5" fill="none" stroke={c} strokeWidth="1.6" strokeDasharray="2.2 2" />
      <path d="M4.6 7.2l1.6 1.6 3.2-3.4" fill="none" stroke={c} strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
    </>
  ),
  done: (c) => (
    <>
      <circle cx="7" cy="7" r="6.25" fill={c} />
      <path d="M4.6 7.2l1.6 1.6 3.2-3.4" fill="none" stroke="#151515" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
    </>
  ),
}

export function StatusIcon({ status, color, size = 14 }: { status: Status; color: string; size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 14 14" aria-hidden="true">
      {statusPaths[status](color)}
    </svg>
  )
}

const PRIORITY_LABEL: Record<string, string> = { high: 'High priority', medium: 'Medium priority', low: 'Low priority' }

export function PriorityIcon({ priority, size = 14, dim = '#444444' }: { priority: string; size?: number; dim?: string }) {
  if (!PRIORITY_LABEL[priority]) return null
  const level = priority === 'high' ? 3 : priority === 'medium' ? 2 : 1
  const on = priority === 'high' ? '#FF6B6B' : '#D6D6D6'
  return (
    <svg width={size} height={size} viewBox="0 0 14 14" role="img" aria-label={PRIORITY_LABEL[priority]}>
      <rect x="1.5" y="8" width="2.5" height="4.5" rx="0.6" fill={on} />
      <rect x="5.75" y="5" width="2.5" height="7.5" rx="0.6" fill={level >= 2 ? on : dim} />
      <rect x="10" y="2" width="2.5" height="10.5" rx="0.6" fill={level >= 3 ? on : dim} />
    </svg>
  )
}

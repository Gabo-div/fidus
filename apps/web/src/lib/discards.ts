import type { Reason } from '@/api/client'

export const REASON_LABEL: Record<Exclude<Reason, ''>, string> = {
  not_mine: 'Not mine',
  noise: 'Not worth a task',
  done: 'Already done',
  duplicate: 'Already a task',
}

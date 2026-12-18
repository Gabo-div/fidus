import type { Repeat } from '@/api/types/tasks'

export const REPEAT_LABEL: Record<Exclude<Repeat, ''>, string> = {
  daily: 'Every day',
  weekly: 'Every week',
  monthly: 'Every month',
  yearly: 'Every year',
}

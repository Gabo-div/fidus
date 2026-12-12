import type { Source } from '@/api/client'

export const SOURCE_KINDS = {
  gmail: { label: 'Gmail', hint: 'Email from a Google account' },
  telegram: { label: 'Telegram', hint: 'Chats and groups from your account' },
  whatsapp: { label: 'WhatsApp', hint: 'Chats, linked as a device' },
} as const

export const sourceName = (sources: Source[] | undefined, id: number | null | undefined) =>
  id ? sources?.find((s) => s.id === id) : undefined

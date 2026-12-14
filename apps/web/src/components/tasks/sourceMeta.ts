import type { Source } from '@/api/client'

export const SOURCE_KINDS = {
  gmail: { label: 'Gmail', hint: 'Email from a Google account' },
  telegram: { label: 'Telegram', hint: 'Chats and groups from your account' },
  whatsapp: { label: 'WhatsApp', hint: 'Chats, linked as a device' },
  github: { label: 'GitHub', hint: 'Notifications: issues, PRs and reviews' },
  jira: { label: 'Jira', hint: 'Issues you are assigned, report or watch' },
  bitbucket: { label: 'Bitbucket', hint: 'Pull requests you wrote or review' },
  slack: { label: 'Slack', hint: 'Your DMs, groups and channels' },
  discord: { label: 'Discord', hint: 'Channels a bot of yours can see' },
} as const

export const sourceName = (sources: Source[] | undefined, id: number | null | undefined) => (id ? sources?.find((s) => s.id === id) : undefined)

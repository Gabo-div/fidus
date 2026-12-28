import type { Source } from '@/api/client'

export const SOURCE_KINDS = {
  gmail: { label: 'Gmail', hint: 'Email from a Google account', items: ['sender', 'senders'] },
  telegram: { label: 'Telegram', hint: 'Chats and groups from your account', items: ['chat', 'chats'] },
  // Not a source the owner adds: it is one integration's, and is only named where access to it is given.
  telegram_bot: { label: 'Telegram bot', hint: "An integration's own bot", items: ['chat', 'chats'] },
  whatsapp: { label: 'WhatsApp', hint: 'Chats, linked as a device', items: ['chat', 'chats'] },
  github: { label: 'GitHub', hint: 'Notifications: issues, PRs and reviews', items: ['repository', 'repositories'] },
  jira: { label: 'Jira', hint: 'Issues you are assigned, report or watch', items: ['project', 'projects'] },
  bitbucket: { label: 'Bitbucket', hint: 'Pull requests you wrote or review', items: ['repository', 'repositories'] },
  slack: { label: 'Slack', hint: 'Your DMs, groups and channels', items: ['conversation', 'conversations'] },
  discord: { label: 'Discord', hint: 'Channels a bot of yours can see', items: ['channel', 'channels'] },
  feed: { label: 'API or feed', hint: 'Any request you write, read as JSON, RSS or with a script', items: ['channel', 'channels'] },
} as const

// Only chat apps mix people, groups and channels; work sources list one kind of thing, so the type filter would be noise.
const TYPED = new Set<Source['kind']>(['telegram', 'telegram_bot', 'whatsapp', 'slack'])

export function sourceItems(kind: Source['kind']) {
  const [one, many] = SOURCE_KINDS[kind].items
  return { one, many, Many: many[0].toUpperCase() + many.slice(1), typed: TYPED.has(kind) }
}

export const sourceName = (sources: Source[] | undefined, id: number | null | undefined) => (id ? sources?.find((s) => s.id === id) : undefined)

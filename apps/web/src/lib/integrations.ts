import type { Source } from '@/api/client'
import type { Integration, IntegrationGrant } from '@/api/types/api'
import type { Command, Manifest } from '@/api/types/integrations'

// The server's list; the generated type only says string.
export type Capability =
  | 'events.commands'
  | 'events.mine'
  | 'events.messages'
  | 'media.read'
  | 'history.read'
  | 'send.reply'
  | 'send.start'
  | 'send.media'
  | 'react'
  | 'own.edit'
  | 'identity.read'

export const CAPABILITIES: { id: Capability; label: string; hint: string; group: 'Receives' | 'Sends' | 'Sees' }[] = [
  { id: 'events.commands', label: 'Receive its commands', hint: 'Only the messages that are one of its commands.', group: 'Receives' },
  { id: 'events.mine', label: 'Read what I write', hint: 'Every message you write in the chosen chats.', group: 'Receives' },
  { id: 'events.messages', label: "Read everyone's messages", hint: 'Every message anyone writes in the chosen chats.', group: 'Receives' },
  { id: 'media.read', label: 'Download files from messages', hint: 'Only from messages it received.', group: 'Sees' },
  { id: 'history.read', label: 'Read older messages', hint: 'As far back as the account allows.', group: 'Sees' },
  { id: 'send.reply', label: 'Reply, within 10 minutes', hint: 'Only in the chat of a message it received.', group: 'Sends' },
  { id: 'send.start', label: 'Start conversations', hint: 'Write to any chosen chat at any time.', group: 'Sends' },
  { id: 'send.media', label: 'Send files and media', hint: 'Any kind of file the account can send.', group: 'Sends' },
  { id: 'react', label: 'React to messages', hint: 'Only to messages it received.', group: 'Sends' },
  { id: 'own.edit', label: 'Edit or delete its own messages', hint: 'Never the ones you or others wrote.', group: 'Sends' },
  { id: 'identity.read', label: 'See phone numbers and usernames', hint: 'Without it, it only sees names.', group: 'Sees' },
]

const ANSWERS: Capability[] = ['events.commands', 'send.reply', 'react']

export const PRESETS: { id: 'commands' | 'chats' | 'full'; label: string; hint: string; capabilities: Capability[]; all_chats: boolean }[] = [
  { id: 'commands', label: 'Answers my commands', hint: 'Receives your commands and replies to them.', capabilities: ANSWERS, all_chats: false },
  {
    id: 'chats',
    label: 'Works in chosen chats',
    hint: 'Also reads what you write there, and exchanges files.',
    capabilities: [...ANSWERS, 'events.mine', 'media.read', 'send.media'],
    all_chats: false,
  },
  {
    id: 'full',
    label: 'Full access',
    hint: 'Everything, in every chat of the account, new ones included.',
    capabilities: CAPABILITIES.map((c) => c.id),
    all_chats: true,
  },
]

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const isCommand = (v: unknown): v is { name: string; help?: string | null } =>
  isObject(v) && typeof v.name === 'string' && (v.help === undefined || v.help === null || typeof v.help === 'string')

// parseManifest reads what a program says it is. Only known keys are kept, because the server refuses the others.
export function parseManifest(text: string): { name: string; manifest: Manifest } | { error: string } {
  let data: unknown
  try {
    data = JSON.parse(text)
  } catch {
    return { error: 'This is not valid JSON.' }
  }
  if (!isObject(data)) return { error: 'Paste one JSON object, as the program gives it.' }
  // null is what a program without the value may well write, as Go does for an empty list.
  const name = data.name ?? ''
  const description = data.description ?? ''
  const commands = data.commands ?? []
  const { capabilities } = data
  if (typeof name !== 'string' || typeof description !== 'string') return { error: '"name" and "description" must be text.' }
  if (!Array.isArray(capabilities) || !capabilities.every((c) => typeof c === 'string')) return { error: '"capabilities" must be a list of names.' }
  if (!Array.isArray(commands) || !commands.every(isCommand)) return { error: '"commands" must be a list, each with a "name" and a "help" text.' }
  return {
    name,
    manifest: { description, commands: commands.map((c): Command => ({ name: c.name, help: c.help ?? '' })), capabilities },
  }
}

const WHOSE = { owner: 'my commands', people: 'commands from me and chosen people', anyone: "anyone's commands" }

// does says what a grant allows. It may be short, but never leaves out a way to read or write more than it says.
function does(grant: IntegrationGrant) {
  const has = (c: Capability) => grant.capabilities.includes(c)
  const unasked = grant.ask_first ? '' : ' without asking'
  const answers = has('events.commands') && `${has('send.reply') ? 'answers' : 'receives'} ${WHOSE[grant.commands_from]}`
  if (CAPABILITIES.every((c) => has(c.id))) return `everything${unasked}, ${answers}`
  // Replying reaches any message it received, so only a program that receives nothing but its commands is covered
  // by saying that it answers them.
  const replies = has('send.reply') && !has('send.start') && (!has('events.commands') || has('events.messages') || has('events.mine'))
  // A reaction is one more way to answer, so a line that says it answers or replies covers it.
  const reacts = has('react') && !replies && !(has('events.commands') && has('send.reply'))
  return [
    has('events.messages') ? "reads everyone's messages" : has('events.mine') && 'reads what I write',
    has('history.read') && 'reads older messages',
    answers,
    replies && 'replies',
    has('send.start') && `starts conversations${unasked}`,
    has('send.media') && 'sends files',
    has('media.read') && 'downloads files',
    reacts && 'reacts',
    has('own.edit') && 'edits its own messages',
    has('identity.read') && 'sees phone numbers',
  ]
    .filter(Boolean)
    .join(', ')
}

export function deleteWarning({ bot }: Integration) {
  const forgotten = bot ? " Its bot's token, who is connected to it and its chats are forgotten too." : ''
  return `Its keys stop working and it loses its access to your accounts.${forgotten} This cannot be undone.`
}

export const capabilityLabel = (id: string) => CAPABILITIES.find((c) => c.id === id)?.label ?? id

// asked keeps what counts of a grant: what the manifest does not ask for does nothing, though the grant holds it.
const asked = (grant: IntegrationGrant, manifest: Manifest): IntegrationGrant => ({
  ...grant,
  capabilities: grant.capabilities.filter((c) => manifest.capabilities.includes(c)),
})

const WRITES: Capability[] = ['send.reply', 'send.start', 'react', 'own.edit']

// canWrite says whether this integration may change anything in an account, paused or not: resuming needs no code.
export const canWrite = (i: Integration) => i.grants.some((g) => asked(g, i.manifest).capabilities.some((c) => WRITES.includes(c as Capability)))

// grantSummary is one line for one account; a grant outlives the account only until the list is read again.
export function grantSummary(grant: IntegrationGrant, manifest: Manifest, source?: Source): string {
  const chats = grant.all_chats ? 'every chat' : `${grant.chats.length} ${grant.chats.length === 1 ? 'chat' : 'chats'}`
  return [source?.name ?? 'Removed account', chats, does(asked(grant, manifest)) || 'nothing it still asks for'].join(' · ')
}

// isFullAccess marks a grant that reads and answers in every chat, however it was chosen.
export function isFullAccess(grant: IntegrationGrant, manifest: Manifest) {
  const has = (c: Capability) => asked(grant, manifest).capabilities.includes(c)
  return grant.all_chats && has('events.messages') && (has('send.reply') || has('send.start'))
}

// changes compares two manifests. Entries are capability ids, command names and "description".
export function changes(from: Manifest, to: Manifest): { added: string[]; removed: string[]; changed: string[] } {
  const all = (m: Manifest) => [...m.capabilities, ...m.commands.map((c) => c.name)]
  const before = all(from)
  const after = all(to)
  const help = new Map(from.commands.map((c) => [c.name, c.help]))
  return {
    added: after.filter((x) => !before.includes(x)),
    removed: before.filter((x) => !after.includes(x)),
    changed: [
      ...(from.description === to.description ? [] : ['description']),
      ...to.commands.filter((c) => help.has(c.name) && help.get(c.name) !== c.help).map((c) => c.name),
    ],
  }
}

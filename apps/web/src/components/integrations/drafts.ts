import type { Source } from '@/api/client'
import type { GrantChoice, IntegrationBot, IntegrationGrant } from '@/api/types/api'
import type { Manifest } from '@/api/types/integrations'
import { isFullAccess, parseManifest, PRESETS } from '@/lib/integrations'

type Preset = (typeof PRESETS)[number]

// The server's limit on the chats of one grant.
export const MAX_CHATS = 200

// ManifestDraft is step 1: what was pasted, and the fields as they stand.
// named says the owner wrote the name, which the manifest's own only suggests.
export type ManifestDraft = { text: string; name: string; named?: boolean; manifest: Manifest }

export const emptyManifest: ManifestDraft = { text: '', name: '', manifest: { description: '', commands: [], capabilities: [] } }

// pasted fills the fields from a manifest that can be read; otherwise they stay as they were.
export function pasted(draft: ManifestDraft, text: string): ManifestDraft {
  const read = parseManifest(text)
  if ('error' in read) return { ...draft, text }
  const name = draft.named && draft.name.trim() ? draft.name : read.name
  return { ...draft, text, name, manifest: read.manifest }
}

export function pasteError({ text }: ManifestDraft) {
  if (!text.trim()) return undefined
  const read = parseManifest(text)
  return 'error' in read ? read.error : undefined
}

// manifestProblem is what keeps step 1 from being finished, apart from a paste that cannot be read.
export function manifestProblem({ name, manifest }: ManifestDraft) {
  if (!name.trim()) return 'Give it a name.'
  if (!manifest.capabilities.length) return 'Choose what it may do.'
  if (manifest.commands.some((c) => !c.name.trim())) return 'Give each command a name, such as !report.'
  if (manifest.commands.length > 0 !== manifest.capabilities.includes('events.commands')) return 'Commands and “Receive its commands” go together.'
  return undefined
}

// GrantDraft is a grant being chosen; a saved grant is one already. preset is the one last picked, while it still holds.
export type GrantDraft = Omit<IntegrationGrant, 'source_id'> & { source_id: number | null; preset?: Preset['id'] }

export const emptyGrant: GrantDraft = {
  source_id: null,
  all_chats: false,
  chats: [],
  capabilities: [],
  commands_from: 'owner',
  people: [],
  ask_first: true,
}

// Only chat accounts can be granted.
export const grantable = (sources: Source[]) => sources.filter((s) => s.kind === 'whatsapp' || s.kind === 'telegram' || s.kind === 'telegram_bot')

// withBot adds the integration's own bot to the accounts. It is not on Sources, so the integration's answer stands in.
export function withBot(sources: Source[], bot?: IntegrationBot | null): Source[] {
  if (!bot) return sources
  const account: Source = {
    id: bot.source_id,
    name: bot.username,
    kind: 'telegram_bot',
    enabled: true,
    status: bot.status,
    account: bot.username,
    last_error: bot.last_error,
    instructions: '',
    filter_mode: 'all',
    selected_chats: 0,
    created_at: '',
    updated_at: '',
  }
  return [...sources, account]
}

// manifestFor is what can be granted on an account: a bot reads no older messages.
export const manifestFor = (manifest: Manifest, source?: Source): Manifest =>
  source?.kind === 'telegram_bot' ? { ...manifest, capabilities: manifest.capabilities.filter((c) => c !== 'history.read') } : manifest

// sameSet ignores order, which says nothing about what a manifest asks for.
export const sameSet = (a: string[], b: string[]) => a.length === b.length && a.every((x) => b.includes(x))

export const toggled = (list: string[], value: string) => (list.includes(value) ? list.filter((x) => x !== value) : [...list, value])

export const canSend = (capabilities: string[]) => capabilities.includes('send.reply') || capabilities.includes('send.start')

// withSendable drops files and media once nothing is left to send them with.
export const withSendable = (capabilities: string[]) => (canSend(capabilities) ? capabilities : capabilities.filter((c) => c !== 'send.media'))

export const presetCapabilities = (preset: Preset, manifest: Manifest) => withSendable(preset.capabilities.filter((c) => manifest.capabilities.includes(c)))

// grantChoice is what is sent: only what the manifest asks for, and no choice that has nothing to act on.
export function grantChoice(draft: GrantDraft, manifest: Manifest): GrantChoice {
  const capabilities = withSendable(draft.capabilities.filter((c) => manifest.capabilities.includes(c)))
  const commands_from = capabilities.includes('events.commands') ? draft.commands_from : 'owner'
  return {
    all_chats: draft.all_chats,
    chats: draft.all_chats ? [] : draft.chats,
    capabilities,
    commands_from,
    people: commands_from === 'people' ? draft.people : [],
    ask_first: capabilities.includes('send.start') ? draft.ask_first : true,
  }
}

// warnsFullAccess is for the preset, however little the manifest asks, and for the same reach chosen by hand.
export const warnsFullAccess = (draft: GrantDraft, manifest: Manifest) =>
  draft.preset === 'full' || isFullAccess({ ...draft, source_id: 0, capabilities: grantChoice(draft, manifest).capabilities }, manifest)

export function grantProblem(draft: GrantDraft, manifest: Manifest) {
  const { all_chats, chats = [], capabilities, commands_from, people = [] } = grantChoice(draft, manifest)
  const has = (c: string) => capabilities.includes(c)
  if (!all_chats && !chats.length) return 'Choose at least one chat.'
  if (!capabilities.length) return 'Choose what it may do on this account.'
  if ((has('send.reply') || has('react') || has('media.read')) && !has('events.commands') && !has('events.mine') && !has('events.messages'))
    return 'Replying, reacting and downloading need something it receives.'
  if (commands_from === 'people' && !people.length) return 'Choose who else may use its commands.'
  return undefined
}

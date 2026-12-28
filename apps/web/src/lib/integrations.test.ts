import { describe, expect, it } from 'vitest'
import type { Source } from '@/api/client'
import type { IntegrationGrant } from '@/api/types/api'
import type { Manifest } from '@/api/types/integrations'
import { stamp } from '@/test/render'
import { changes, grantSummary, parseManifest, PRESETS } from './integrations'

const manifest: Manifest = {
  description: 'Sends reports',
  commands: [{ name: '!report', help: "Today's report" }],
  capabilities: ['events.commands', 'send.reply'],
}

describe('parseManifest', () => {
  it.each([
    ['a full one', JSON.stringify({ name: 'Report helper', ...manifest }), { name: 'Report helper', manifest }],
    ['one without a name', JSON.stringify(manifest), { name: '', manifest }],
    [
      'unknown extra keys, ignored',
      JSON.stringify({ ...manifest, name: 'R', version: 2, commands: [{ ...manifest.commands[0], alias: 'r' }] }),
      { name: 'R', manifest },
    ],
    ['only capabilities', '{"capabilities":["send.start"]}', { name: '', manifest: { description: '', commands: [], capabilities: ['send.start'] } }],
    [
      'null as missing, which a Go program writes for no commands',
      '{"name":null,"description":null,"commands":null,"capabilities":["send.start"]}',
      { name: '', manifest: { description: '', commands: [], capabilities: ['send.start'] } },
    ],
    [
      'a command with null help',
      '{"commands":[{"name":"!report","help":null}],"capabilities":["events.commands"]}',
      { name: '', manifest: { description: '', commands: [{ name: '!report', help: '' }], capabilities: ['events.commands'] } },
    ],
  ])('reads %s', (_case, text, want) => {
    expect(parseManifest(text)).toEqual(want)
  })

  it.each([
    ['text that is not JSON', 'name: x', 'This is not valid JSON.'],
    ['an array', '[]', 'Paste one JSON object, as the program gives it.'],
    ['no capabilities', '{"name":"x"}', '"capabilities" must be a list of names.'],
    ['null capabilities', '{"capabilities":null}', '"capabilities" must be a list of names.'],
    ['capabilities that are not text', '{"capabilities":[1]}', '"capabilities" must be a list of names.'],
    ['commands without a name', '{"capabilities":[],"commands":[{"help":"x"}]}', '"commands" must be a list, each with a "name" and a "help" text.'],
    ['a description that is not text', '{"capabilities":[],"description":1}', '"name" and "description" must be text.'],
  ])('refuses %s', (_case, text, error) => {
    expect(parseManifest(text)).toEqual({ error })
  })
})

const work = { id: 2, name: 'Work', kind: 'whatsapp', ...stamp } as Source
const grant: IntegrationGrant = {
  source_id: 2,
  all_chats: false,
  chats: ['a'],
  capabilities: ['events.commands', 'send.reply', 'react'],
  commands_from: 'owner',
  people: [],
  ask_first: true,
}

const granted = (capabilities: string[], rest: Partial<IntegrationGrant> = {}): IntegrationGrant => ({ ...grant, capabilities, ...rest })
const line = (does: string) => `Work · 1 chat · ${does}`
const everything = PRESETS[2].capabilities
const all: Manifest = { ...manifest, capabilities: everything }

describe('grantSummary', () => {
  it.each([
    ['one chat', grant, work, 'Work · 1 chat · answers my commands'],
    ['several chats', { ...grant, chats: ['a', 'b'] }, work, 'Work · 2 chats · answers my commands'],
    [
      'every chat with full access',
      { ...grant, all_chats: true, chats: [], capabilities: PRESETS[2].capabilities },
      work,
      'Work · every chat · everything, answers my commands',
    ],
    [
      'everything without asking, for anyone',
      granted(everything, { ask_first: false, commands_from: 'anyone' }),
      work,
      line("everything without asking, answers anyone's commands"),
    ],
    ['older messages next to the new ones', granted(['events.messages', 'history.read']), work, line("reads everyone's messages, reads older messages")],
    ['replies that no command explains', granted(['events.mine', 'send.reply', 'react']), work, line('reads what I write, replies')],
    ['replies covered by starting conversations', granted(['send.reply', 'send.start']), work, line('starts conversations')],
    ['conversations started without asking', granted(['send.start'], { ask_first: false }), work, line('starts conversations without asking')],
    ['files both ways', granted(PRESETS[1].capabilities), work, line('reads what I write, answers my commands, replies, sends files, downloads files')],
    [
      'replies to any message it reads, not only to commands',
      granted(['events.messages', 'events.commands', 'send.reply']),
      work,
      line("reads everyone's messages, answers my commands, replies"),
    ],
    ['reactions without a reply', granted(['events.mine', 'react']), work, line('reads what I write, reacts')],
    [
      'its own edits and phone numbers',
      granted(['send.start', 'own.edit', 'identity.read']),
      work,
      line('starts conversations, edits its own messages, sees phone numbers'),
    ],
    [
      "anyone's commands without a way to answer",
      { ...grant, capabilities: ['events.commands', 'events.mine'], commands_from: 'anyone' as const },
      work,
      "Work · 1 chat · reads what I write, receives anyone's commands",
    ],
    ['a removed account', grant, undefined, 'Removed account · 1 chat · answers my commands'],
    ['only what the program still asks for', granted([...everything], { all_chats: true }), work, 'Work · every chat · answers my commands', manifest],
    ['nothing the program still asks for', granted(['send.start']), work, line('nothing it still asks for'), manifest],
  ])('describes %s', (_case, g, source, want, asks: Manifest = all) => {
    expect(grantSummary(g, asks, source)).toBe(want)
  })
})

describe('changes', () => {
  const none = { added: [], removed: [], changed: [] }
  it.each([
    ['nothing new in another order', { ...manifest, capabilities: ['send.reply', 'events.commands'] }, none],
    [
      'what is added and removed',
      { ...manifest, commands: [{ name: '!sum', help: '' }], capabilities: ['events.commands', 'react'] },
      { added: ['react', '!sum'], removed: ['send.reply', '!report'], changed: [] },
    ],
    ['a help-only change', { ...manifest, commands: [{ name: '!report', help: 'The report' }] }, { ...none, changed: ['!report'] }],
    ['a new description', { ...manifest, description: 'Other' }, { ...none, changed: ['description'] }],
  ])('lists %s', (_case, to, want) => {
    expect(changes(manifest, to)).toEqual(want)
  })
})

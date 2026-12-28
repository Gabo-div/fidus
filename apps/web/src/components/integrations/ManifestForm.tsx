import { Plus, Trash2 } from 'lucide-react'
import type { Command } from '@/api/types/integrations'
import { Button } from '@/components/ui/Button'
import { Field } from '@/components/ui/Field'
import { Input, Textarea } from '@/components/ui/Input'
import { CAPABILITIES } from '@/lib/integrations'
import { Capabilities, legend } from './Choice'
import { pasted, pasteError, toggled, type ManifestDraft } from './drafts'

const MAX_COMMANDS = 20

export function ManifestForm({ value, onChange }: { value: ManifestDraft; onChange: (v: ManifestDraft) => void }) {
  const { text, name, manifest } = value
  const { commands } = manifest
  const set = (patch: Partial<ManifestDraft['manifest']>) => onChange({ ...value, manifest: { ...manifest, ...patch } })
  const setCommand = (at: number, patch: Partial<Command>) => set({ commands: commands.map((c, i) => (i === at ? { ...c, ...patch } : c)) })

  return (
    <>
      <Field id="manifest" label="Manifest" hint="Paste what the program says about itself, or fill in the fields below." error={pasteError(value)}>
        <Textarea
          id="manifest"
          rows={4}
          spellCheck={false}
          value={text}
          aria-invalid={!!pasteError(value) || undefined}
          onChange={(e) => onChange(pasted(value, e.target.value))}
          className="font-mono text-[12px]"
        />
      </Field>
      <Field id="integration-name" label="Name">
        <Input id="integration-name" maxLength={60} value={name} onChange={(e) => onChange({ ...value, name: e.target.value, named: true })} />
      </Field>
      <Field id="integration-description" label="Description">
        <Textarea id="integration-description" maxLength={500} value={manifest.description} onChange={(e) => set({ description: e.target.value })} />
      </Field>
      <fieldset className="flex min-w-0 flex-col gap-2">
        <legend className={legend}>Commands</legend>
        {commands.map((c, i) => (
          <div key={i} className="flex flex-wrap items-center gap-2">
            <div className="min-w-0 flex-[1_1_90px]">
              <Input aria-label={`Command ${i + 1}`} placeholder="!report" value={c.name} onChange={(e) => setCommand(i, { name: e.target.value })} />
            </div>
            <div className="min-w-0 flex-[3_1_120px]">
              <Input
                aria-label={`Help for command ${i + 1}`}
                placeholder="What it does"
                maxLength={120}
                value={c.help}
                onChange={(e) => setCommand(i, { help: e.target.value })}
              />
            </div>
            <Button size="icon-sm" variant="ghost" aria-label={`Remove command ${i + 1}`} onClick={() => set({ commands: commands.filter((_, j) => j !== i) })}>
              <Trash2 aria-hidden className="size-3.5" />
            </Button>
          </div>
        ))}
        <Button
          size="sm"
          className="self-start"
          disabled={commands.length >= MAX_COMMANDS}
          onClick={() => set({ commands: [...commands, { name: '', help: '' }] })}
        >
          <Plus aria-hidden className="size-3.5" />
          Add command
        </Button>
      </fieldset>
      <div role="group" aria-label="What it may do" className="flex flex-col gap-3">
        <span className="text-[15px] font-semibold">What it may do</span>
        <Capabilities
          offered={CAPABILITIES.map((c) => c.id)}
          chosen={manifest.capabilities}
          onToggle={(c) => set({ capabilities: toggled(manifest.capabilities, c) })}
        />
      </div>
    </>
  )
}

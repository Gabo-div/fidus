import { Check, Eye, EyeOff } from 'lucide-react'
import { useId, useState } from 'react'
import { BrandTile } from '@/components/brand/Brand'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { AGENT_PRESETS, type AgentPreset } from '@/lib/agents'
import { cn } from '@/lib/utils'

export type AgentValues = { preset: AgentPreset; name: string; model: string; baseURL: string; key: string }

export function PresetPicker({ value, onChange }: { value: AgentPreset; onChange: (p: AgentPreset) => void }) {
  return (
    <fieldset className="grid gap-2.5 sm:grid-cols-3">
      <legend className="sr-only">Agent type</legend>
      {(Object.keys(AGENT_PRESETS) as AgentPreset[]).map((k) => {
        const p = AGENT_PRESETS[k]
        return (
          <label key={k} className={cn('relative flex cursor-pointer flex-col items-start gap-3 rounded-2xl border p-4 has-focus-visible:outline-2 has-focus-visible:outline-ink', value === k ? 'border-[1.5px] border-ink bg-raised' : 'border-line-2 bg-surface hover:border-[#3A3A3A]')}>
            <input type="radio" name="preset" checked={value === k} onChange={() => onChange(k)} className="sr-only" />
            {value === k && <span className="absolute top-3 right-3 flex size-5 items-center justify-center rounded-full bg-ink text-canvas"><Check aria-hidden className="size-3" strokeWidth={3} /></span>}
            <BrandTile brand={p.brand} size={44} />
            <span className="flex flex-col gap-0.5"><span className="text-[15px] font-semibold">{p.label}</span><span className="text-[12.5px] leading-[17px] text-muted">{p.hint}</span></span>
          </label>
        )
      })}
    </fieldset>
  )
}

export function AgentFields({ values, onChange, hasKey }: { values: AgentValues; onChange: (v: AgentValues) => void; hasKey?: boolean }) {
  const id = useId()
  const [showKey, setShowKey] = useState(false)
  const set = <K extends keyof AgentValues>(k: K, v: AgentValues[K]) => onChange({ ...values, [k]: v })
  const needsKey = values.preset === 'openai'
  return (
    <>
      <div className="grid gap-3.5 sm:grid-cols-2">
        <Field id={`${id}-name`} label="Name">
          <Input id={`${id}-name`} required maxLength={100} value={values.name} onChange={(e) => set('name', e.target.value)} placeholder="OpenRouter" />
        </Field>
        <Field id={`${id}-model`} label="Model">
          <Input id={`${id}-model`} required maxLength={200} value={values.model} onChange={(e) => set('model', e.target.value)} className="font-mono text-[13px]" placeholder={values.preset === 'claude' ? 'haiku' : 'vendor/model'} />
        </Field>
      </div>
      <Field id={`${id}-url`} label="Base URL">
        <Input id={`${id}-url`} type="url" required maxLength={500} value={values.baseURL} onChange={(e) => set('baseURL', e.target.value)} className="font-mono text-[13px]" />
      </Field>
      {values.preset !== 'claude' && (
        <Field id={`${id}-key`} label="API key" hint={hasKey ? 'Leave empty to keep the current one. It is stored encrypted.' : needsKey ? 'It is stored encrypted and never shown again.' : 'Optional for local models.'}>
          <span className="relative flex">
            <Input
              id={`${id}-key`}
              type={showKey ? 'text' : 'password'}
              autoComplete="off"
              spellCheck={false}
              maxLength={4096}
              value={values.key}
              onChange={(e) => set('key', e.target.value)}
              placeholder={hasKey ? '••••••••' : 'sk-…'}
              className="pr-12 font-mono"
            />
            <button type="button" aria-label={showKey ? 'Hide the key' : 'Show the key'} onClick={() => setShowKey((s) => !s)} className="absolute top-1.5 right-1.5 flex size-[30px] items-center justify-center rounded-lg bg-hover text-ink-2">
              {showKey ? <EyeOff aria-hidden className="size-[15px]" /> : <Eye aria-hidden className="size-[15px]" />}
            </button>
          </span>
        </Field>
      )}
    </>
  )
}

import { Check, CircleAlert, Eye, EyeOff, LoaderCircle } from 'lucide-react'
import { useId, useState } from 'react'
import { useModels } from '@/api/queries'
import type { ModelsRequest } from '@/api/types/api'
import { BrandTile } from '@/components/brand/Brand'
import { Combobox } from '@/components/ui/Combobox'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { useDebounced } from '@/hooks/useDebounced'
import { AGENT_PRESETS, type AgentPreset } from '@/lib/agents'
import { cn } from '@/lib/utils'
import { AreasField } from './AreasField'

export type AgentValues = { preset: AgentPreset; name: string; model: string; baseURL: string; key: string; areas: string[] }

export function PresetPicker({ value, onChange }: { value: AgentPreset; onChange: (p: AgentPreset) => void }) {
  return (
    <fieldset className="grid gap-2.5 sm:grid-cols-3">
      <legend className="sr-only">Agent type</legend>
      {(Object.keys(AGENT_PRESETS) as AgentPreset[]).map((k) => {
        const p = AGENT_PRESETS[k]
        return (
          <label
            key={k}
            className={cn(
              'relative flex cursor-pointer flex-col items-start gap-3 rounded-2xl border p-4 has-focus-visible:outline-2 has-focus-visible:outline-ink',
              value === k ? 'border-[1.5px] border-ink bg-raised' : 'border-line-2 bg-surface hover:border-[#3A3A3A]',
            )}
          >
            <input type="radio" name="preset" checked={value === k} onChange={() => onChange(k)} className="sr-only" />
            {value === k && (
              <span className="absolute top-3 right-3 flex size-5 items-center justify-center rounded-full bg-ink text-canvas">
                <Check aria-hidden className="size-3" strokeWidth={3} />
              </span>
            )}
            <BrandTile brand={p.brand} size={44} />
            <span className="flex flex-col gap-0.5">
              <span className="text-[15px] font-semibold">{p.label}</span>
              <span className="text-[12.5px] leading-[17px] text-muted">{p.hint}</span>
            </span>
          </label>
        )
      })}
    </fieldset>
  )
}

function validURL(raw: string) {
  try {
    const u = new URL(raw)
    return u.protocol === 'http:' || u.protocol === 'https:'
  } catch {
    return false
  }
}

// modelsRequest says what to ask for the model list, or null until there is enough to ask. A saved key is only
// offered for the address it was saved with; the server checks that again.
function modelsRequest(values: AgentValues, saved?: { id: number; baseURL: string; hasKey: boolean }): ModelsRequest | null {
  const { kind } = AGENT_PRESETS[values.preset]
  const base_url = values.baseURL.trim()
  if (!validURL(base_url)) return null
  if (values.key.trim()) return { kind, base_url, api_key: values.key.trim() }
  if (saved?.hasKey && saved.baseURL === base_url) return { kind, base_url, provider_id: saved.id }
  return values.preset === 'openai' ? null : { kind, base_url }
}

function ModelStatus({ query }: { query: ReturnType<typeof useModels> }) {
  if (query.fetchStatus === 'idle' && !query.data) return null
  if (query.isFetching && !query.data) {
    return (
      <span className="flex items-center gap-1.5 text-[12.5px] text-muted">
        <LoaderCircle aria-hidden className="size-3 animate-spin" />
        Checking the address and key…
      </span>
    )
  }
  if (query.isError || (query.data && !query.data.ok)) {
    return (
      <span className="flex items-center gap-1.5 text-[12.5px] text-accent-ink">
        <CircleAlert aria-hidden className="size-3" />
        {query.data?.error ?? 'Could not list the models.'}
      </span>
    )
  }
  const n = query.data?.models.length ?? 0
  return (
    <span className="flex items-center gap-1.5 text-[12.5px] text-[#7FD3A1]">
      <Check aria-hidden className="size-3" strokeWidth={2.6} />
      {n === 1 ? '1 model available' : `${n} models available`}
    </span>
  )
}

export function AgentFields({
  values,
  onChange,
  hasKey,
  saved,
}: {
  values: AgentValues
  onChange: (v: AgentValues) => void
  hasKey?: boolean
  saved?: { id: number; baseURL: string }
}) {
  const id = useId()
  const settled = useDebounced(values, 500)
  const models = useModels(modelsRequest(settled, saved && { ...saved, hasKey: !!hasKey }))
  const [showKey, setShowKey] = useState(false)
  const set = <K extends keyof AgentValues>(k: K, v: AgentValues[K]) => onChange({ ...values, [k]: v })
  const claude = values.preset === 'claude'
  const needsKey = values.preset !== 'ollama'
  return (
    <>
      <div className="grid gap-3.5 sm:grid-cols-2">
        <Field id={`${id}-name`} label="Name">
          <Input id={`${id}-name`} required maxLength={100} value={values.name} onChange={(e) => set('name', e.target.value)} placeholder="OpenRouter" />
        </Field>
        <Field id={`${id}-model`} label="Model">
          <Combobox
            id={`${id}-model`}
            label="Model"
            required
            maxLength={200}
            value={values.model}
            onChange={(v) => set('model', v)}
            options={(models.data?.ok ? models.data.models : []).map((m) => ({ value: m.id, label: m.name }))}
            className="font-mono text-[13px]"
            placeholder={values.preset === 'claude' ? 'haiku' : 'vendor/model'}
          />
          <ModelStatus query={models} />
        </Field>
      </div>
      <Field id={`${id}-url`} label="Base URL">
        <Input
          id={`${id}-url`}
          type="url"
          required
          maxLength={500}
          value={values.baseURL}
          onChange={(e) => set('baseURL', e.target.value)}
          className="font-mono text-[13px]"
        />
      </Field>
      <Field
        id={`${id}-key`}
        label={claude ? 'Claude Code token' : 'API key'}
        hint={
          <>
            {claude && (
              <>
                Run <code className="font-mono">claude setup-token</code> on a computer signed in to your Claude account.{' '}
              </>
            )}
            {hasKey
              ? 'Leave empty to keep the current one. It is stored encrypted.'
              : needsKey
                ? 'It is stored encrypted and never shown again.'
                : 'Optional for local models.'}
          </>
        }
      >
        <span className="relative flex">
          <Input
            id={`${id}-key`}
            type={showKey ? 'text' : 'password'}
            autoComplete="off"
            spellCheck={false}
            maxLength={4096}
            value={values.key}
            onChange={(e) => set('key', e.target.value)}
            placeholder={hasKey ? '••••••••' : claude ? 'sk-ant-oat…' : 'sk-…'}
            className="pr-12 font-mono"
          />
          <button
            type="button"
            aria-label={showKey ? 'Hide the key' : 'Show the key'}
            onClick={() => setShowKey((s) => !s)}
            className="absolute top-1.5 right-1.5 flex size-[30px] items-center justify-center rounded-lg bg-hover text-ink-2"
          >
            {showKey ? <EyeOff aria-hidden className="size-[15px]" /> : <Eye aria-hidden className="size-[15px]" />}
          </button>
        </span>
      </Field>
      <AreasField id={`${id}-areas`} value={values.areas} onChange={(areas) => set('areas', areas)} />
    </>
  )
}

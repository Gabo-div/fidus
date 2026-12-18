import { Check, CircleAlert, Lock, Pencil, Plus, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { ApiError, type CheckResult, type Provider } from '@/api/client'
import { PromptsDialog } from '@/components/agents/PromptsDialog'
import {
  useCheckProvider,
  useCreateProvider,
  useDeleteProvider,
  useDiscards,
  useForgetDiscard,
  useProviders,
  useSources,
  useUpdateProvider,
} from '@/api/queries'
import { AgentFields, PresetPicker, type AgentValues } from '@/components/agents/AgentForm'
import { BrandIcon, BrandTile } from '@/components/brand/Brand'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { AreaTag } from '@/components/ui/Tag'
import { useToast } from '@/components/ui/toast-context'
import { AGENT_PRESETS, agentBrand, type AgentPreset } from '@/lib/agents'
import { REASON_LABEL } from '@/lib/discards'

const KIND_LABEL = { openai: 'OpenAI-compatible', claude_code: 'Claude Code' }

function presetOf(p: Provider): AgentPreset {
  const brand = agentBrand(p)
  return brand === 'claude' ? 'claude' : brand === 'ollama' ? 'ollama' : 'openai'
}

function checkMessage(r: CheckResult) {
  if (r.ok) return `Connection works (${r.latency_ms} ms)`
  if (r.status === 401 || r.status === 403) return 'The key is not valid or lacks permission.'
  if (r.status === 404) return 'The address answers, but it is not a compatible API.'
  if (r.status) return `The service answered with an error (${r.status}).`
  return 'Could not connect. Check the base URL.'
}

function CheckButton({ id }: { id: number }) {
  const check = useCheckProvider()
  return (
    <div className="flex items-center justify-between gap-3 rounded-xl border border-hover bg-surface px-3.5 py-3">
      <span role="status" className="flex items-center gap-2.5 text-[13.5px] text-ink-3">
        {check.data ? (
          <>
            {check.data.ok ? <Check aria-hidden className="size-4 text-ink" /> : <CircleAlert aria-hidden className="size-4 text-accent-ink" />}
            {checkMessage(check.data)}
          </>
        ) : check.isError ? (
          'The test could not run.'
        ) : (
          'Check that the agent answers with its key.'
        )}
      </span>
      <Button size="sm" onClick={() => check.mutate(id)} disabled={check.isPending}>
        {check.isPending ? 'Testing…' : check.data ? 'Test again' : 'Test connection'}
      </Button>
    </div>
  )
}

function NewAgentDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (p: Provider) => void }) {
  const create = useCreateProvider()
  const toast = useToast()
  const [values, setValues] = useState<AgentValues>({ preset: 'openai', name: '', model: '', baseURL: AGENT_PRESETS.openai.baseURL, key: '', areas: [] })

  function pick(preset: AgentPreset) {
    setValues((v) => ({
      ...v,
      preset,
      baseURL: AGENT_PRESETS[preset].baseURL,
      name: v.name || (preset === 'claude' ? 'Claude' : preset === 'ollama' ? 'Ollama' : ''),
    }))
  }

  function submit(e: FormEvent) {
    e.preventDefault()
    create.mutate(
      {
        name: values.name.trim(),
        kind: AGENT_PRESETS[values.preset].kind,
        base_url: values.baseURL.trim(),
        model: values.model.trim(),
        ...(values.areas.length > 0 && { areas: values.areas }),
        ...(values.key && { api_key: values.key }),
      },
      {
        onSuccess: (p) => {
          toast.show('Agent saved')
          onCreated(p)
        },
        onError: (err) =>
          toast.show(
            err instanceof ApiError && err.status === 422 ? 'Check the fields: the URL must start with http:// or https://.' : 'Could not save the agent.',
            { tone: 'error' },
          ),
      },
    )
  }

  return (
    <Dialog
      open
      size="lg"
      onClose={onClose}
      title="New agent"
      description="Where messages go to suggest tasks and facts."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            type="submit"
            form="new-agent"
            disabled={create.isPending || !values.name.trim() || !values.model.trim() || !values.baseURL.trim()}
          >
            Save agent
          </Button>
        </>
      }
    >
      <form id="new-agent" onSubmit={submit} className="flex flex-col gap-[18px]">
        <PresetPicker value={values.preset} onChange={pick} />
        <AgentFields values={values} onChange={setValues} />
      </form>
    </Dialog>
  )
}

function Learned({ agent }: { agent: number }) {
  const discards = useDiscards(agent)
  const forget = useForgetDiscard(agent)
  const toast = useToast()
  const list = discards.data ?? []
  return (
    <section aria-labelledby="learned-title" className="flex flex-col gap-2.5">
      <span className="flex flex-col gap-0.5">
        <h3 id="learned-title" className="text-[13px] font-medium text-ink-3">
          What it learned from your dismissals
        </h3>
        <span className="text-[12.5px] text-muted">It sees the latest 15 with every read. Forget one if it was a mistake.</span>
      </span>
      {discards.isSuccess && list.length === 0 && <p className="text-[13.5px] text-muted">Nothing yet.</p>}
      {discards.isError && <p className="text-[13.5px] text-accent-ink">Could not load what it learned.</p>}
      {list.map((d) => {
        const why = [d.reason && REASON_LABEL[d.reason], d.note].filter(Boolean).join(' · ')
        return (
          <span key={d.id} className="flex items-center gap-3 rounded-xl bg-surface px-3 py-2.5">
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="text-sm font-medium break-words">{d.title}</span>
              {why && <span className="text-[12.5px] break-words text-muted">{why}</span>}
            </span>
            <Button
              size="sm"
              variant="ghost"
              aria-label={`Forget ${d.title}`}
              disabled={forget.isPending}
              onClick={() => forget.mutate(d.id, { onError: () => toast.show('Could not forget it.', { tone: 'error' }) })}
            >
              Forget
            </Button>
          </span>
        )
      })}
    </section>
  )
}

function AgentSheet({ agent, onClose, onPrompts }: { agent: Provider; onClose: () => void; onPrompts: () => void }) {
  const update = useUpdateProvider()
  const remove = useDeleteProvider()
  const sources = useSources()
  const toast = useToast()
  const [values, setValues] = useState<AgentValues>({
    preset: presetOf(agent),
    name: agent.name,
    model: agent.model,
    baseURL: agent.base_url,
    key: '',
    areas: agent.areas,
  })
  const reading = (sources.data ?? []).filter((s) => s.provider_id === agent.id)

  function submit(e: FormEvent) {
    e.preventDefault()
    update.mutate(
      {
        id: agent.id,
        body: {
          name: values.name.trim(),
          model: values.model.trim(),
          base_url: values.baseURL.trim(),
          areas: values.areas,
          ...(values.key && { api_key: values.key }),
        },
      },
      {
        onSuccess: () => {
          toast.show('Agent updated')
          setValues((v) => ({ ...v, key: '' }))
        },
        onError: () => toast.show('Could not save the agent.', { tone: 'error' }),
      },
    )
  }

  return (
    <Dialog
      open
      side
      onClose={onClose}
      title={agent.name}
      header={
        <span className="flex items-center gap-3.5">
          <BrandTile brand={agentBrand(agent)} size={52} className="rounded-2xl" />
          <span className="flex flex-col gap-1">
            <span className="text-xl leading-[26px] font-semibold tracking-[-0.02em]">{agent.name}</span>
            <span className="text-[13px] text-muted">{KIND_LABEL[agent.kind]}</span>
          </span>
        </span>
      }
      footer={
        <>
          <Button onClick={onClose}>Close</Button>
          <Button variant="primary" type="submit" form="agent-sheet" disabled={update.isPending}>
            Save changes
          </Button>
        </>
      }
    >
      <CheckButton id={agent.id} />
      <section className="flex items-center justify-between gap-3 rounded-xl bg-surface px-3.5 py-3">
        <span className="flex flex-col gap-0.5">
          <span className="text-sm font-medium">Prompts</span>
          <span className="text-[12.5px] text-muted">
            {agent.system_prompt || agent.context_template ? 'Custom prompt' : agent.instructions ? 'Default prompt with your instructions' : 'Default prompt'}
          </span>
        </span>
        <Button size="sm" onClick={onPrompts}>
          Edit prompts
        </Button>
      </section>
      <form id="agent-sheet" onSubmit={submit} className="flex flex-col gap-[18px]">
        <AgentFields values={values} onChange={setValues} hasKey={agent.has_api_key} saved={{ id: agent.id, baseURL: agent.base_url }} />
      </form>
      <section className="flex flex-col gap-2.5">
        <h3 className="text-[13px] font-medium text-ink-3">Sources it reads</h3>
        {reading.length === 0 && <p className="text-[13.5px] text-muted">None yet. Assign it from Sources or Flow.</p>}
        {reading.map((s) => (
          <span key={s.id} className="flex items-center gap-3 rounded-xl bg-surface px-3 py-2.5">
            <BrandTile brand={s.kind} size={32} />
            <span className="flex flex-1 flex-col">
              <span className="text-sm font-medium">{s.name}</span>
              <span className="text-[12.5px] text-muted">{s.enabled ? 'On' : 'Off'}</span>
            </span>
          </span>
        ))}
      </section>
      <Learned agent={agent.id} />
      <section className="flex flex-col gap-2.5 rounded-2xl border border-accent/30 bg-accent/5 p-4">
        <h3 className="text-[13px] font-medium text-accent-ink">Delete agent</h3>
        <p className="text-[13.5px] leading-[19px] text-ink-3">
          {reading.length
            ? `It reads ${reading.length} ${reading.length === 1 ? 'source' : 'sources'}. Give them another agent before deleting it.`
            : 'It will be deleted along with its key.'}
        </p>
        <Button
          variant="danger"
          className="self-start"
          disabled={reading.length > 0 || remove.isPending}
          onClick={() =>
            remove.mutate(agent.id, {
              onSuccess: () => {
                toast.show('Agent deleted')
                onClose()
              },
              onError: () => toast.show('Could not delete the agent.', { tone: 'error' }),
            })
          }
        >
          <Trash2 aria-hidden className="size-3.5" /> Delete {agent.name}
        </Button>
      </section>
    </Dialog>
  )
}

export default function AgentsPage() {
  const providers = useProviders()
  const sources = useSources()
  const [adding, setAdding] = useState(false)
  const [open, setOpen] = useState<number | null>(null)
  const [prompts, setPrompts] = useState<number | null>(null)
  const list = providers.data ?? []
  const current = list.find((p) => p.id === open)
  const prompting = list.find((p) => p.id === prompts)

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader
        title="Agents"
        subtitle="The AI models that read your messages and suggest tasks and facts."
        actions={
          <Button variant="primary" onClick={() => setAdding(true)}>
            <Plus aria-hidden className="size-4" strokeWidth={2.2} />
            Add agent
          </Button>
        }
      />
      {providers.isPending ? (
        <Skeleton className="h-56" />
      ) : providers.isError ? (
        <Empty title="Could not load the agents" action={<Button onClick={() => providers.refetch()}>Retry</Button>} />
      ) : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,380px),1fr))] gap-3">
          {list.map((p) => {
            const reading = (sources.data ?? []).filter((s) => s.provider_id === p.id)
            return (
              <article key={p.id} aria-label={p.name} className="flex flex-col rounded-[20px] bg-card">
                <div className="flex items-center gap-3 p-4">
                  <BrandTile brand={agentBrand(p)} size={40} />
                  <div className="flex min-w-0 flex-1 flex-col">
                    <h2 className="truncate text-[15px] leading-5 font-semibold">{p.name}</h2>
                    <span className="text-xs text-muted">{KIND_LABEL[p.kind]}</span>
                  </div>
                  <Button size="icon-sm" variant="ghost" aria-label={`Edit ${p.name}`} onClick={() => setOpen(p.id)}>
                    <Pencil aria-hidden className="size-[15px]" />
                  </Button>
                </div>
                {p.last_error_at && (
                  <p
                    role="alert"
                    className="mx-4 mb-3 flex items-start gap-2 rounded-xl border border-accent/35 bg-accent/8 px-3 py-2.5 text-[13px] leading-[18px] text-accent-ink"
                  >
                    <CircleAlert aria-hidden className="mt-px size-[15px] shrink-0" />
                    <span>
                      {p.last_error_status ? `Refused (${p.last_error_status})` : 'Failing'}
                      {p.last_error ? `: ${p.last_error}` : ''}
                    </span>
                  </p>
                )}
                <dl className="grid grid-cols-[84px_minmax(0,1fr)] gap-x-3 gap-y-2 px-4 pb-4 text-[13px] leading-[18px]">
                  <dt className="text-muted">Model</dt>
                  <dd className="font-mono text-[12.5px] text-ink-2">{p.model}</dd>
                  <dt className="text-muted">Address</dt>
                  <dd className="font-mono text-[12.5px] break-all text-ink-2">{p.base_url}</dd>
                  <dt className="text-muted">Areas</dt>
                  <dd className="flex flex-wrap gap-1">
                    {p.areas.length ? (
                      p.areas.map((a) => <AreaTag key={a} area={a} />)
                    ) : (
                      <span className="text-muted">None, so it sees nothing you add by hand</span>
                    )}
                  </dd>
                  <dt className="text-muted">Key</dt>
                  <dd className="flex items-center gap-1.5 text-ink-2">
                    {p.has_api_key ? (
                      <>
                        <Lock aria-hidden className="size-3" />
                        <span className="font-mono tracking-widest">••••••••</span> encrypted
                      </>
                    ) : (
                      <span className="text-muted">No key</span>
                    )}
                  </dd>
                </dl>
                <div className="mt-auto flex flex-wrap items-center gap-1.5 border-t border-line px-4 py-3 text-xs text-muted">
                  {reading.length ? 'Reads' : 'Reads no source'}
                  {reading.map((s) => (
                    <span key={s.id} className="inline-flex items-center gap-1.5 rounded-md border border-line-2 px-1.5 py-0.5 text-ink-2">
                      <BrandIcon brand={s.kind} size={11} />
                      {s.name}
                    </span>
                  ))}
                </div>
              </article>
            )
          })}
          <button
            type="button"
            onClick={() => setAdding(true)}
            className="flex min-h-[200px] flex-col items-center justify-center gap-2 rounded-[20px] border border-dashed border-line-2 p-4 text-[13px] font-medium text-ink-2 hover:border-[#3A3A3A]"
          >
            <span className="flex size-8 items-center justify-center rounded-lg border border-line-2 bg-hover">
              <Plus aria-hidden className="size-[15px]" />
            </span>
            Add agent
            <span className="text-xs font-normal text-muted">OpenRouter, OpenAI, a local model or Claude Code</span>
          </button>
        </div>
      )}
      {adding && (
        <NewAgentDialog
          onClose={() => setAdding(false)}
          onCreated={(p) => {
            setAdding(false)
            setOpen(p.id)
          }}
        />
      )}
      {current && (
        <AgentSheet
          key={current.id}
          agent={current}
          onClose={() => setOpen(null)}
          onPrompts={() => {
            setOpen(null)
            setPrompts(current.id)
          }}
        />
      )}
      {prompting && <PromptsDialog key={prompting.id} agent={prompting} onClose={() => setPrompts(null)} />}
    </div>
  )
}

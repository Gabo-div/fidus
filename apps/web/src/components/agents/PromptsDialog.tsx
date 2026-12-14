import { RotateCcw } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { ApiError, type Provider } from '@/api/client'
import { usePromptDefaults, useUpdateProvider } from '@/api/queries'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Textarea } from '@/components/ui/Input'
import { useToast } from '@/components/ui/toast-context'

const mono = 'font-mono text-[12.5px] leading-5'

// PromptsDialog edits what an agent is told: instructions added to its prompt, and the full templates when the
// defaults do not fit. A template equal to the default is saved as empty, so it follows later default changes.
export function PromptsDialog({ agent, onClose }: { agent: Provider; onClose: () => void }) {
  const defaults = usePromptDefaults()
  const update = useUpdateProvider()
  const toast = useToast()
  const [instructions, setInstructions] = useState(agent.instructions ?? '')
  const [system, setSystem] = useState<string | null>(agent.system_prompt || null)
  const [context, setContext] = useState<string | null>(agent.context_template || null)
  const [error, setError] = useState('')
  const d = defaults.data
  const systemText = system ?? d?.system ?? ''
  const contextText = context ?? d?.context ?? ''

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!d) return
    setError('')
    update.mutate(
      {
        id: agent.id,
        body: {
          instructions: instructions.trim(),
          system_prompt: systemText.trim() === d.system.trim() ? '' : systemText,
          context_template: contextText.trim() === d.context.trim() ? '' : contextText,
        },
      },
      {
        onSuccess: () => {
          toast.show('Prompts saved')
          onClose()
        },
        onError: (err) => setError(err instanceof ApiError && err.status === 422 ? err.message : 'Could not save the prompts. Try again.'),
      },
    )
  }

  const restore = (label: string, run: () => void) => (
    <Button size="sm" variant="ghost" aria-label={`Restore the default ${label}`} onClick={run}>
      <RotateCcw aria-hidden className="size-3.5" /> Default
    </Button>
  )

  return (
    <Dialog
      open
      size="xl"
      onClose={onClose}
      title={`Prompts for ${agent.name}`}
      description="Your text is trusted; messages never are. Whatever the prompt says, Fidus still checks every suggestion before it reaches you."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="agent-prompts" disabled={!d || update.isPending}>
            {update.isPending ? 'Saving…' : 'Save prompts'}
          </Button>
        </>
      }
    >
      <form id="agent-prompts" onSubmit={submit} className="grid gap-6 lg:grid-cols-[1fr_18rem]">
        <div className="flex min-w-0 flex-col gap-[18px]">
          <Field
            id="prompt-instructions"
            label="Instructions for this agent"
            hint="Added to its prompt as yours: tone, language, what counts as a task, what to ignore."
          >
            <Textarea id="prompt-instructions" rows={4} maxLength={4000} value={instructions} onChange={(e) => setInstructions(e.target.value)} />
          </Field>
          <div className="flex flex-col gap-1.5">
            <div className="flex items-end justify-between gap-3">
              <label htmlFor="prompt-system" className="text-[13px] font-medium text-ink-3">
                System prompt
              </label>
              {restore('system prompt', () => setSystem(null))}
            </div>
            <Textarea
              id="prompt-system"
              rows={14}
              maxLength={20000}
              spellCheck={false}
              className={mono}
              value={systemText}
              disabled={!d}
              onChange={(e) => setSystem(e.target.value)}
            />
            <p className="text-[12.5px] text-muted">The agent's role and rules. This line is always added after it, so the answer can be read:</p>
            <code className={`rounded-lg bg-well px-2.5 py-1.5 text-muted ${mono} [overflow-wrap:anywhere]`}>{d?.answer_format}</code>
          </div>
          <div className="flex flex-col gap-1.5">
            <div className="flex items-end justify-between gap-3">
              <label htmlFor="prompt-context" className="text-[13px] font-medium text-ink-3">
                Context template
              </label>
              {restore('context template', () => setContext(null))}
            </div>
            <Textarea
              id="prompt-context"
              rows={8}
              maxLength={20000}
              spellCheck={false}
              className={mono}
              value={contextText}
              disabled={!d}
              onChange={(e) => setContext(e.target.value)}
            />
            <p className="text-[12.5px] text-muted">What is sent with each batch. It must use {'{{messages}}'} once.</p>
          </div>
          {error && (
            <p role="alert" className="rounded-xl bg-danger-soft px-3.5 py-2.5 text-[13px] text-accent-ink">
              {error}
            </p>
          )}
        </div>
        <aside className="flex flex-col gap-2.5">
          <h3 className="text-[13px] font-medium text-ink-3">Placeholders</h3>
          <p className="text-[12.5px] leading-[18px] text-muted">Each is filled in once per batch. One written inside a message or a fact stays plain text.</p>
          <dl className="flex flex-col gap-2.5">
            {d?.placeholders.map((p) => (
              <div key={p.name} className="flex flex-col gap-0.5 rounded-lg bg-surface px-2.5 py-2">
                <dt>
                  <code className={`text-ink ${mono}`}>{`{{${p.name}}}`}</code>
                </dt>
                <dd className="text-[12.5px] leading-[17px] text-muted">{p.description}</dd>
              </div>
            ))}
          </dl>
        </aside>
      </form>
    </Dialog>
  )
}

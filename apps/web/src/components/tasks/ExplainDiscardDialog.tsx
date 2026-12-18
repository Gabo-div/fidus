import { useState, type FormEvent } from 'react'
import type { Reason } from '@/api/client'
import { useExplainDiscard } from '@/api/queries'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Textarea } from '@/components/ui/Input'
import { useToast } from '@/components/ui/toast-context'
import { REASON_LABEL } from '@/lib/discards'
import { cn } from '@/lib/utils'

const MAX_NOTE = 300

export function ExplainDiscardDialog({ id, onClose }: { id: number; onClose: () => void }) {
  const explain = useExplainDiscard()
  const toast = useToast()
  const [reason, setReason] = useState<Reason>('')
  const [note, setNote] = useState('')

  function submit(e: FormEvent) {
    e.preventDefault()
    explain.mutate(
      { id, body: { reason, note: note.trim() } },
      {
        onSuccess: () => {
          toast.show('The agent will keep it in mind')
          onClose()
        },
        onError: () => toast.show('Could not save why. It was dismissed anyway.', { tone: 'error' }),
      },
    )
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title="Why dismiss it?"
      description="The agent that proposed it will avoid proposing things like this."
      footer={
        <>
          <Button onClick={onClose}>Skip</Button>
          <Button variant="primary" type="submit" form="explain-discard" disabled={explain.isPending || (!reason && !note.trim())}>
            Save
          </Button>
        </>
      }
    >
      <form id="explain-discard" onSubmit={submit} className="flex flex-col gap-[18px]">
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-2 text-[13px] font-medium text-ink-3">Reason</legend>
          <div role="radiogroup" aria-label="Reason" className="flex flex-wrap gap-2">
            {(Object.keys(REASON_LABEL) as (keyof typeof REASON_LABEL)[]).map((r) => (
              <label
                key={r}
                className={cn(
                  'cursor-pointer rounded-full px-3.5 py-1.5 text-[13px] font-medium transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-accent',
                  reason === r ? 'bg-ink text-canvas' : 'bg-surface text-muted hover:text-ink',
                )}
              >
                <input type="radio" name="reason" value={r} checked={reason === r} onChange={() => setReason(r)} className="sr-only" />
                {REASON_LABEL[r]}
              </label>
            ))}
          </div>
        </fieldset>
        <Field id="discard-note" label="Anything else (optional)" hint={`${note.length}/${MAX_NOTE}`}>
          <Textarea
            id="discard-note"
            rows={3}
            maxLength={MAX_NOTE}
            value={note}
            onChange={(e) => setNote(e.target.value)}
            placeholder="Newsletters are never tasks"
          />
        </Field>
      </form>
    </Dialog>
  )
}

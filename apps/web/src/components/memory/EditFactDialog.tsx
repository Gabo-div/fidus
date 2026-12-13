import { useState } from 'react'
import type { Fact, Provider, Source } from '@/api/client'
import type { UpdateFactRequest } from '@/api/types/api'
import { useAreas, useUpdateFact } from '@/api/queries'
import { AreaSelect } from '@/components/ui/AreaSelect'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Textarea } from '@/components/ui/Input'
import { useToast } from '@/components/ui/toast-context'
import { seenBy } from '@/lib/lanes'

export function EditFactDialog({ fact, sources, providers, onClose }: { fact: Fact; sources: Source[]; providers: Provider[]; onClose: () => void }) {
  const update = useUpdateFact()
  const areas = useAreas()
  const toast = useToast()
  const [text, setText] = useState(fact.text)
  const [area, setArea] = useState(fact.area)
  const body: UpdateFactRequest = {}
  if (text.trim() !== fact.text) body.text = text.trim()
  if (area.trim() !== fact.area) body.area = area.trim()
  const ready = text.trim() !== '' && Object.keys(body).length > 0

  return (
    <Dialog
      open
      onClose={onClose}
      title="Edit fact"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="edit-fact" disabled={!ready || update.isPending}>
            Save
          </Button>
        </>
      }
    >
      <form
        id="edit-fact"
        className="flex flex-col gap-[18px]"
        onSubmit={(e) => {
          e.preventDefault()
          if (!ready) return
          update.mutate(
            { id: fact.id, body },
            {
              onSuccess: () => {
                toast.show('Fact saved')
                onClose()
              },
              onError: () => toast.show('Could not save the fact.', { tone: 'error' }),
            },
          )
        }}
      >
        <Field id="fact-edit-text" label="Fact">
          <Textarea id="fact-edit-text" data-autofocus required maxLength={2000} rows={4} value={text} onChange={(e) => setText(e.target.value)} />
        </Field>
        <Field
          id="fact-edit-area"
          label="Area"
          hint={
            <>
              <span className="block font-medium text-ink-2">{seenBy({ source_id: fact.source_id, area: area.trim() }, sources, providers)}</span>
              {fact.source_id == null
                ? 'You added it by hand, so only the agents that own its area see it. Give areas to agents in Agents.'
                : 'It came from a source, so only that source’s agent sees it, whatever its area.'}
            </>
          }
        >
          <AreaSelect id="fact-edit-area" label="Area" value={area} areas={areas} onChange={setArea} />
        </Field>
      </form>
    </Dialog>
  )
}

import { useState } from 'react'
import type { Source } from '@/api/client'
import { useUpdateSource } from '@/api/queries'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Textarea } from '@/components/ui/Input'
import { useToast } from '@/components/ui/toast-context'

// InstructionsDialog edits the owner's notes for a source's agent, such as a priority this week or how they write sarcasm.
export function InstructionsDialog({ source, onClose }: { source: Source; onClose: () => void }) {
  const update = useUpdateSource()
  const toast = useToast()
  const [text, setText] = useState(source.instructions)
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Instructions for ${source.name}`}
      description="Only this source's agent reads them. Messages can't change them."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            disabled={update.isPending}
            onClick={() =>
              update.mutate(
                { id: source.id, body: { instructions: text.trim() } },
                {
                  onSuccess: () => {
                    toast.show('Instructions saved')
                    onClose()
                  },
                  onError: () => toast.show('Could not save the instructions.', { tone: 'error' }),
                },
              )
            }
          >
            Save
          </Button>
        </>
      }
    >
      <Field
        id="src-instructions"
        label="Instructions"
        hint="For example: “This week I'm on support: HPC tickets first.” or “When I write 🙄 I'm being sarcastic.”"
      >
        <Textarea id="src-instructions" data-autofocus maxLength={2000} rows={6} value={text} onChange={(e) => setText(e.target.value)} />
      </Field>
    </Dialog>
  )
}

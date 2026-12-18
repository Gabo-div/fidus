import { useState, type FormEvent } from 'react'
import { useCreateTask } from '@/api/queries'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Kbd } from '@/components/ui/Tag'
import { useToast } from '@/components/ui/toast-context'
import { STATUS_LABELS, type Status } from '@/lib/board'
import { fromLocalInput } from '@/lib/dates'
import { TaskFields, type TaskValues } from './TaskFields'

const empty = (status: Status): TaskValues => ({ title: '', notes: '', status, area: '', priority: '', due: '', repeat: '' })

export function NewTaskDialog({ status, areas, onClose }: { status: Status; areas: string[]; onClose: () => void }) {
  const create = useCreateTask()
  const toast = useToast()
  const [values, setValues] = useState(() => empty(status))
  const [another, setAnother] = useState(false)

  function submit(e?: FormEvent) {
    e?.preventDefault()
    if (!values.title.trim() || create.isPending) return
    create.mutate(
      {
        title: values.title.trim(),
        notes: values.notes,
        status: values.status,
        area: values.area.trim(),
        priority: values.priority || undefined,
        due: fromLocalInput(values.due),
        repeat: values.repeat || undefined,
      },
      {
        onSuccess: () => {
          toast.show(`Task added to ${STATUS_LABELS[values.status]}`)
          if (another) setValues(empty(values.status))
          else onClose()
        },
        onError: () => toast.show('Could not create the task.', { tone: 'error' }),
      },
    )
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title="New task"
      description={`It goes to ${STATUS_LABELS[values.status]}. You can move it later.`}
      footer={
        <>
          <label className="mr-auto flex items-center gap-2 text-[13.5px] text-[#B8B8B8]">
            <input type="checkbox" checked={another} onChange={(e) => setAnother(e.target.checked)} className="size-[15px] accent-ink" />
            Create another
          </label>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="new-task" disabled={!values.title.trim() || create.isPending}>
            Create task <Kbd>⌘↵</Kbd>
          </Button>
        </>
      }
    >
      <form
        id="new-task"
        onSubmit={submit}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) submit()
        }}
        className="flex flex-col gap-[18px]"
      >
        <TaskFields values={values} onChange={setValues} areas={areas} statuses={['todo', 'doing', 'waiting', 'done']} autoFocus />
      </form>
    </Dialog>
  )
}

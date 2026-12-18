import { useId } from 'react'
import type { Status } from '@/lib/board'
import { STATUSES, STATUS_LABELS, STATUS_STYLE } from '@/lib/board'
import { PriorityIcon, StatusIcon } from '@/components/ui/Icons'
import { Field } from '@/components/ui/Field'
import { AreaSelect } from '@/components/ui/AreaSelect'
import { Input, Textarea } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import type { Repeat } from '@/api/types/tasks'
import { REPEAT_LABEL } from '@/lib/repeat'

export type TaskValues = { title: string; notes: string; status: Status; area: string; priority: '' | 'low' | 'medium' | 'high'; due: string; repeat: Repeat }

const REPEATS = [{ value: 'none', label: "Doesn't repeat" }, ...Object.entries(REPEAT_LABEL).map(([value, label]) => ({ value, label }))]

const PRIORITIES = [
  { value: 'none', label: 'No priority' },
  { value: 'high', label: 'High', icon: <PriorityIcon priority="high" /> },
  { value: 'medium', label: 'Medium', icon: <PriorityIcon priority="medium" /> },
  { value: 'low', label: 'Low', icon: <PriorityIcon priority="low" /> },
]

type Props = { values: TaskValues; onChange: (v: TaskValues) => void; areas: string[]; statuses?: Status[]; autoFocus?: boolean }

// TaskFields is the shared editor for creating a task and for its detail panel.
export function TaskFields({ values, onChange, areas, statuses = STATUSES, autoFocus }: Props) {
  const id = useId()
  const set = <K extends keyof TaskValues>(k: K, v: TaskValues[K]) => onChange({ ...values, [k]: v })
  return (
    <>
      <label htmlFor={`${id}-title`} className="sr-only">
        Title
      </label>
      <textarea
        id={`${id}-title`}
        data-autofocus={autoFocus || undefined}
        required
        rows={1}
        maxLength={500}
        value={values.title}
        onChange={(e) => set('title', e.target.value.replace(/\s*\n\s*/g, ' '))}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
            e.preventDefault()
            e.currentTarget.form?.requestSubmit()
          }
        }}
        placeholder="What needs doing?"
        className="field-sizing-content min-h-12 w-full resize-none bg-transparent py-1.5 text-[22px] leading-[30px] font-semibold tracking-[-0.02em] text-ink outline-none placeholder:text-faint"
      />
      <div className="grid gap-3.5 sm:grid-cols-2">
        <Field id={`${id}-status`} label="Status">
          <Select
            id={`${id}-status`}
            label="Status"
            value={values.status}
            onChange={(v) => set('status', v as Status)}
            options={statuses.map((s) => ({ value: s, label: STATUS_LABELS[s], icon: <StatusIcon status={s} color={STATUS_STYLE[s].accent} /> }))}
          />
        </Field>
        <Field id={`${id}-priority`} label="Priority">
          <Select
            id={`${id}-priority`}
            label="Priority"
            value={values.priority || 'none'}
            onChange={(v) => set('priority', (v === 'none' ? '' : v) as TaskValues['priority'])}
            options={PRIORITIES}
          />
        </Field>
        <Field id={`${id}-area`} label="Area">
          <AreaSelect id={`${id}-area`} label="Area" value={values.area} areas={areas} onChange={(v) => set('area', v)} />
        </Field>
        <Field id={`${id}-due`} label="Due">
          <Input
            id={`${id}-due`}
            type="datetime-local"
            value={values.due}
            onChange={(e) => onChange({ ...values, due: e.target.value, repeat: e.target.value ? values.repeat : '' })}
          />
        </Field>
        <Field id={`${id}-repeat`} label="Repeat" hint={values.due ? undefined : 'Set a date first'}>
          <Select
            id={`${id}-repeat`}
            label="Repeat"
            value={values.repeat || 'none'}
            disabled={!values.due}
            onChange={(v) => set('repeat', (v === 'none' ? '' : v) as Repeat)}
            options={REPEATS}
          />
        </Field>
      </div>
      <Field id={`${id}-notes`} label="Notes">
        <Textarea
          id={`${id}-notes`}
          rows={3}
          maxLength={20000}
          value={values.notes}
          onChange={(e) => set('notes', e.target.value)}
          placeholder="Details, links, anything to remember…"
        />
      </Field>
    </>
  )
}

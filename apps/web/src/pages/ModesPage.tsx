import { Pencil, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import type { Mode, Provider } from '@/api/client'
import { useDeleteMode, useModes, useProviders, useUpdateMode } from '@/api/queries'
import { PageHeader } from '@/components/layout/PageHeader'
import { ModeDialog } from '@/components/modes/ModeDialog'
import { Button } from '@/components/ui/Button'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Switch } from '@/components/ui/Switch'
import { useToast } from '@/components/ui/toast-context'
import { cn } from '@/lib/utils'

function ModeRow({ mode, agent, onEdit }: { mode: Mode; agent?: Provider; onEdit: () => void }) {
  const update = useUpdateMode()
  const remove = useDeleteMode()
  const toast = useToast()
  const failed = () => toast.show('Could not save the mode.', { tone: 'error' })
  return (
    <li aria-label={mode.name} className={cn('flex items-start gap-4 border-b border-line px-5 py-4 last:border-0', mode.active && 'bg-[#1C1F17]')}>
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="flex items-center gap-2 text-[15px] font-medium">
          {mode.name}
          {mode.active && <span className="rounded-full bg-[#2E3A1F] px-2 py-0.5 text-[11.5px] font-medium text-[#CFE8A8]">On</span>}
        </span>
        <p className="text-[13.5px] leading-5 whitespace-pre-wrap text-ink-3">{mode.instructions}</p>
        <span className="text-xs text-muted">{agent ? `Only ${agent.name}` : 'Every agent'}</span>
      </div>
      <div className="flex items-center gap-1">
        <Button size="icon-sm" variant="ghost" aria-label={`Edit ${mode.name}`} onClick={onEdit}>
          <Pencil aria-hidden className="size-3.5" />
        </Button>
        <Switch
          label={`${mode.name} on`}
          checked={mode.active}
          disabled={update.isPending}
          onChange={(active) => update.mutate({ id: mode.id, body: { active } }, { onError: failed })}
        />
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={`Delete ${mode.name}`}
          onClick={() => remove.mutate(mode.id, { onSuccess: () => toast.show('Mode deleted'), onError: failed })}
        >
          <Trash2 aria-hidden className="size-3.5" />
        </Button>
      </div>
    </li>
  )
}

export default function ModesPage() {
  const modes = useModes()
  const providers = useProviders()
  const [editing, setEditing] = useState<Mode | 'new' | null>(null)
  const list = modes.data ?? []
  const agents = providers.data ?? []
  const add = (
    <Button variant="primary" onClick={() => setEditing('new')}>
      <Plus aria-hidden className="size-4" strokeWidth={2.2} />
      Add mode
    </Button>
  )

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader title="Modes" subtitle={modes.data ? `${list.filter((m) => m.active).length} on` : undefined} actions={add} />
      <p className="max-w-[680px] text-[13px] leading-5 text-ink-3">
        A mode is something about your current situation, like a support rotation, exam week or a trip. Switch it on here or with /modes in your bot, and Fidus
        tells your agents while it lasts.
      </p>
      {modes.isPending ? (
        <Skeleton className="h-40" />
      ) : modes.isError ? (
        <Empty title="Could not load the modes" action={<Button onClick={() => modes.refetch()}>Retry</Button>} />
      ) : list.length === 0 ? (
        <Empty title="No modes yet" action={add}>
          Add one for a situation that comes and goes.
        </Empty>
      ) : (
        <ul aria-label="Modes" className="max-w-[860px] overflow-hidden rounded-2xl border border-line bg-[#1A1A1A]">
          {list.map((m) => (
            <ModeRow key={m.id} mode={m} agent={agents.find((a) => a.id === m.provider_id)} onEdit={() => setEditing(m)} />
          ))}
        </ul>
      )}
      {editing && <ModeDialog mode={editing === 'new' ? undefined : editing} agents={agents} onClose={() => setEditing(null)} />}
    </div>
  )
}

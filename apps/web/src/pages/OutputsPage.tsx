import { Link2, Pencil, Plus, Send, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { ApiError, type Output } from '@/api/client'
import { useDeleteOutput, useOutputs, useSendOutput, useUpdateOutput } from '@/api/queries'
import { BrandTile } from '@/components/brand/Brand'
import { PageHeader } from '@/components/layout/PageHeader'
import { OutputDialog } from '@/components/outputs/OutputDialog'
import { OutputLinkDialog } from '@/components/outputs/OutputLinkDialog'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Switch } from '@/components/ui/Switch'
import { useToast } from '@/components/ui/toast-context'
import { timeAgo } from '@/lib/dates'
import { scheduleLabel } from '@/lib/schedule'

const COLS = 'grid-cols-[minmax(200px,1.2fr)_minmax(200px,1fr)_minmax(180px,1fr)_168px]'

function Status({ output, onLink }: { output: Output; onLink: () => void }) {
  if (output.status === 'pending') {
    return (
      <span className="flex items-center gap-2 text-[13px] text-ink-3">
        Waiting for Start
        <button type="button" onClick={onLink} className="underline underline-offset-2">
          Link
        </button>
      </span>
    )
  }
  if (output.status === 'error') {
    return (
      <span className="truncate text-xs text-accent-ink" title={output.last_error}>
        {output.last_error}
      </span>
    )
  }
  return <span className="text-[13px] text-ink-3">{output.last_sent_at ? `Last sent ${timeAgo(output.last_sent_at)}` : 'Not sent yet'}</span>
}

function OutputRow({ output, onEdit, onLink, onDelete }: { output: Output; onEdit: () => void; onLink: () => void; onDelete: () => void }) {
  const update = useUpdateOutput()
  const send = useSendOutput()
  const toast = useToast()
  const pending = output.status === 'pending'
  return (
    <li aria-label={output.name} className={`grid ${COLS} min-h-[64px] items-center gap-4 border-b border-line px-5 last:border-0`}>
      <div className="flex min-w-0 items-center gap-3">
        <BrandTile brand="telegram" size={36} />
        <span className="flex min-w-0 flex-col">
          <span className="truncate text-[15px] font-medium">{output.name}</span>
          <span className="truncate text-[12.5px] text-muted">{output.account}</span>
        </span>
      </div>
      <span className="text-[13px] text-ink-2">{scheduleLabel(output.times, output.days)}</span>
      <Status output={output} onLink={onLink} />
      <div className="flex items-center justify-end gap-1">
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={`Send ${output.name} now`}
          disabled={pending || send.isPending}
          onClick={() =>
            send.mutate(output.id, {
              onSuccess: () => toast.show(`Summary sent to ${output.name}`),
              onError: (e) => toast.show(e instanceof ApiError ? `Send failed: ${e.message}` : 'Send failed.', { tone: 'error' }),
            })
          }
        >
          <Send aria-hidden className="size-3.5" />
        </Button>
        <Button size="icon-sm" variant="ghost" aria-label={`Edit ${output.name}`} onClick={onEdit}>
          <Pencil aria-hidden className="size-3.5" />
        </Button>
        <Switch
          label={`${output.name} on`}
          checked={output.enabled}
          disabled={pending || update.isPending}
          onChange={(enabled) =>
            update.mutate({ id: output.id, body: { enabled } }, { onError: () => toast.show('Could not save the output.', { tone: 'error' }) })
          }
        />
        <Button size="icon-sm" variant="ghost" aria-label={`Delete ${output.name}`} onClick={onDelete}>
          <Trash2 aria-hidden className="size-3.5" />
        </Button>
      </div>
    </li>
  )
}

export default function OutputsPage() {
  const outputs = useOutputs()
  const remove = useDeleteOutput()
  const toast = useToast()
  const [adding, setAdding] = useState(false)
  const [editing, setEditing] = useState<Output | null>(null)
  const [linking, setLinking] = useState<Output | null>(null)
  const [deleting, setDeleting] = useState<Output | null>(null)
  const list = outputs.data ?? []
  const add = (
    <Button variant="primary" onClick={() => setAdding(true)}>
      <Plus aria-hidden className="size-4" strokeWidth={2.2} />
      Add output
    </Button>
  )

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader title="Outputs" subtitle={outputs.data ? `${list.filter((o) => o.enabled).length} of ${list.length} on` : undefined} actions={add} />
      <p className="flex items-center gap-2.5 text-[13px] text-ink-3">
        <span className="inline-flex items-center gap-1.5 rounded-full border border-line-2 px-2.5 py-1 text-xs text-ink">
          <Link2 aria-hidden className="size-3" />
          Your bot
        </span>
        Fidus sends the summary only to the chat that pressed Start, never through your own accounts.
      </p>
      {outputs.isPending ? (
        <Skeleton className="h-40" />
      ) : outputs.isError ? (
        <Empty title="Could not load the outputs" action={<Button onClick={() => outputs.refetch()}>Retry</Button>} />
      ) : list.length === 0 ? (
        <Empty title="No outputs yet" action={add}>
          Add a Telegram bot and choose when the summary arrives.
        </Empty>
      ) : (
        <div className="overflow-x-auto rounded-2xl border border-line bg-[#1A1A1A]">
          <div className="min-w-[820px]">
            <div aria-hidden className={`grid ${COLS} h-10 items-center gap-4 border-b border-line bg-[#181818] px-5 text-xs font-medium text-muted`}>
              <span>Output</span>
              <span>Schedule</span>
              <span>Status</span>
              <span className="text-right">On</span>
            </div>
            <ul aria-label="Outputs">
              {list.map((o) => (
                <OutputRow key={o.id} output={o} onEdit={() => setEditing(o)} onLink={() => setLinking(o)} onDelete={() => setDeleting(o)} />
              ))}
            </ul>
          </div>
        </div>
      )}

      {adding && (
        <OutputDialog
          onClose={() => setAdding(false)}
          onCreated={(o) => {
            setAdding(false)
            setLinking(o)
          }}
        />
      )}
      {editing && <OutputDialog output={editing} onClose={() => setEditing(null)} />}
      {linking && <OutputLinkDialog output={linking} onClose={() => setLinking(null)} />}
      {deleting && (
        <Dialog
          open
          onClose={() => setDeleting(null)}
          title={`Delete ${deleting.name}?`}
          description="Fidus stops sending summaries there. The bot itself stays in Telegram."
          footer={
            <>
              <Button onClick={() => setDeleting(null)}>Cancel</Button>
              <Button
                variant="accent"
                onClick={() =>
                  remove.mutate(deleting.id, {
                    onSuccess: () => toast.show('Output deleted'),
                    onError: () => toast.show('Could not delete the output.', { tone: 'error' }),
                    onSettled: () => setDeleting(null),
                  })
                }
              >
                Delete output
              </Button>
            </>
          }
        >
          <span className="sr-only">Confirm</span>
        </Dialog>
      )}
    </div>
  )
}

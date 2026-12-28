import { Pause, Play, Plus, Trash2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import type { Source } from '@/api/client'
import { useApprovals, useDeleteIntegration, useIntegrations, usePauseAll, usePauseIntegration, useSources } from '@/api/queries'
import type { Integration } from '@/api/types/api'
import { Approvals } from '@/components/integrations/Approvals'
import { withBot } from '@/components/integrations/drafts'
import { IntegrationSheet } from '@/components/integrations/IntegrationSheet'
import { NewIntegrationDialog } from '@/components/integrations/NewIntegrationDialog'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { useToast } from '@/components/ui/toast-context'
import { timeAgo } from '@/lib/dates'
import { deleteWarning, grantSummary, isFullAccess } from '@/lib/integrations'
import { cn } from '@/lib/utils'

function Badge({ accent, children }: { accent?: boolean; children: string }) {
  return (
    <span className={cn('rounded-full border px-2 text-xs leading-[18px]', accent ? 'border-accent/40 text-accent-ink' : 'border-line-2 text-ink-3')}>
      {children}
    </span>
  )
}

function useTogglePause() {
  const pause = usePauseIntegration()
  const toast = useToast()
  return ({ id, paused }: Integration) => {
    if (pause.isPending) return
    pause.mutate({ id, paused: !paused }, { onError: () => toast.show(`Could not ${paused ? 'resume' : 'pause'} the integration.`, { tone: 'error' }) })
  }
}

type RowProps = { integration: Integration; waiting: number; sources?: Source[]; onOpen: () => void; onDelete: () => void }

// sources is undefined until the accounts are read, so none of them is called removed before then.
function IntegrationRow({ integration, waiting, sources, onOpen, onDelete }: RowProps) {
  const togglePause = useTogglePause()
  const { name, manifest, paused, pause_reason, pending, grants, last_seen_at } = integration
  const Toggle = paused ? Play : Pause

  return (
    <li aria-label={name} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-line px-5 py-3.5 last:border-0">
      <div className="flex min-w-0 flex-[1_1_220px] flex-col gap-1">
        <span className="flex min-w-0 flex-wrap items-center gap-2">
          <button type="button" onClick={onOpen} className="max-w-full truncate rounded text-left text-[15px] font-medium hover:underline">
            {name}
          </button>
          {waiting > 0 && <Badge accent>{`${waiting} waiting for you`}</Badge>}
          {paused && <Badge>Paused</Badge>}
          {pending && <Badge accent>Asks for changes</Badge>}
          {grants.some((g) => isFullAccess(g, manifest)) && <Badge accent>Full access</Badge>}
        </span>
        {paused && pause_reason && <span className="text-[13px] break-words text-accent-ink">{pause_reason}</span>}
        {grants.length === 0 ? (
          <span className="text-[13px] text-ink-2">No access to any account</span>
        ) : (
          sources &&
          grants.map((g) => (
            <span key={g.source_id} className="text-[13px] break-words text-ink-2">
              {grantSummary(
                g,
                manifest,
                withBot(sources, integration.bot).find((s) => s.id === g.source_id),
              )}
            </span>
          ))
        )}
        <span className="text-xs text-muted">Last seen {last_seen_at ? timeAgo(last_seen_at) : 'never'}</span>
      </div>
      <div className="flex gap-1">
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={`${paused ? 'Resume' : 'Pause'} ${name}`}
          // Disabling it would drop the focus, so a repeat click is ignored instead.
          onClick={() => togglePause(integration)}
        >
          <Toggle aria-hidden className="size-3.5" />
        </Button>
        <Button size="icon-sm" variant="ghost" aria-label={`Delete ${name}`} onClick={onDelete}>
          <Trash2 aria-hidden className="size-3.5" />
        </Button>
      </div>
    </li>
  )
}

export default function IntegrationsPage() {
  const integrations = useIntegrations()
  const sources = useSources()
  const approvals = useApprovals()
  const remove = useDeleteIntegration()
  const pauseAll = usePauseAll()
  const toast = useToast()
  const [deleting, setDeleting] = useState<Integration | null>(null)
  const [creating, setCreating] = useState(false)
  const [openId, setOpenId] = useState<number | null>(null)
  const togglePause = useTogglePause()
  const data = integrations.data
  const list = data?.integrations ?? []
  // Read from the list each time, so that the sheet follows what the server says now.
  const opened = list.find((i) => i.id === openId)
  // The owner's own delete closes the sheet first, so one that disappears while open was deleted elsewhere.
  const [vanished, setVanished] = useState(0)
  if (openId !== null && data && !opened) {
    setOpenId(null)
    setVanished((n) => n + 1)
  }
  useEffect(() => {
    if (vanished) toast.show('That integration was deleted elsewhere.')
  }, [vanished, toast])
  const destroy = (target: Integration) =>
    remove.mutate(target.id, {
      onSuccess: () => toast.show(`${target.name} deleted`),
      onError: () => toast.show('Could not delete the integration.', { tone: 'error' }),
    })
  const allPaused = !!data?.paused
  const add = (
    <Button variant="primary" onClick={() => setCreating(true)}>
      <Plus aria-hidden className="size-4" strokeWidth={2.2} />
      New integration
    </Button>
  )

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader
        title="Integrations"
        subtitle="Programs that use your WhatsApp and Telegram, within what you allow."
        actions={
          data?.enabled && (
            <>
              {(list.length > 0 || allPaused) && (
                <Button
                  onClick={() => {
                    if (pauseAll.isPending) return
                    pauseAll.mutate(!allPaused, {
                      onError: () => toast.show(`Could not ${allPaused ? 'resume' : 'pause'} the integrations.`, { tone: 'error' }),
                    })
                  }}
                >
                  {allPaused ? <Play aria-hidden className="size-4" /> : <Pause aria-hidden className="size-4" />}
                  {allPaused ? 'Resume all' : 'Pause all'}
                </Button>
              )}
              {add}
            </>
          )
        }
      />
      {allPaused && <p className="text-[13px] text-accent-ink">All integrations are paused.</p>}
      {data?.enabled && <Approvals watching />}
      {integrations.isPending ? (
        <Skeleton className="h-40" />
      ) : integrations.isError ? (
        <Empty title="Could not load the integrations" action={<Button onClick={() => integrations.refetch()}>Retry</Button>} />
      ) : !data?.enabled ? (
        <Empty title="Integrations are off">Set ASSISTANT_INTEGRATIONS=true in .env and restart Fidus to turn them on.</Empty>
      ) : list.length === 0 ? (
        <Empty title="No integrations yet" action={add}>
          A program that you run, such as a bot, can receive and send messages on your WhatsApp and Telegram with its own key, only in the chats and with the
          permissions you give it. To write one, read docs/integrations.md in Fidus&apos;s repository.
        </Empty>
      ) : (
        <>
          {sources.isError && <p className="text-[13px] text-accent-ink">Could not load the accounts, so what each one may do is not shown.</p>}
          <ul aria-label="Integrations" className="rounded-2xl border border-line bg-[#1A1A1A]">
            {list.map((i) => (
              <IntegrationRow
                key={i.id}
                integration={i}
                waiting={approvals.data?.filter((a) => a.integration_id === i.id).length ?? 0}
                sources={sources.data}
                onOpen={() => setOpenId(i.id)}
                onDelete={() => setDeleting(i)}
              />
            ))}
          </ul>
        </>
      )}

      {creating && <NewIntegrationDialog onClose={() => setCreating(false)} />}

      {opened && (
        <IntegrationSheet
          key={opened.id}
          integration={opened}
          onClose={() => setOpenId(null)}
          onTogglePause={() => togglePause(opened)}
          onDelete={() => {
            setOpenId(null)
            destroy(opened)
          }}
        />
      )}

      {deleting && (
        <Dialog
          open
          onClose={() => setDeleting(null)}
          title={`Delete ${deleting.name}?`}
          description={deleteWarning(deleting)}
          footer={
            <>
              <Button onClick={() => setDeleting(null)}>Cancel</Button>
              <Button
                variant="accent"
                onClick={() => {
                  setDeleting(null)
                  destroy(deleting)
                }}
              >
                Delete integration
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

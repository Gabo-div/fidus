import { useMemo, useState } from 'react'
import type { Source } from '@/api/client'
import { useSetSourceFilter } from '@/api/queries'
import { BrandTile } from '@/components/brand/Brand'
import { sourceItems } from '@/components/tasks/sourceMeta'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { useToast } from '@/components/ui/toast-context'
import { cn } from '@/lib/utils'
import { ChatPicker } from './ChatPicker'
import { useChatListing } from './useChatListing'

type Mode = Source['filter_mode']
const modes = (one: string): { value: Mode; title: string; hint: string }[] => [
  { value: 'all', title: 'All', hint: `Every ${one}, new ones included.` },
  { value: 'allow', title: 'Only these', hint: 'Allow list: everything else is ignored.' },
  { value: 'block', title: 'All but these', hint: 'Block list: reads everything except these.' },
]

export function ChatsDialog({ source, onClose }: { source: Source; onClose: () => void }) {
  const { one, many } = sourceItems(source.kind)
  const listing = useChatListing(source)
  const { chats, waiting } = listing
  const save = useSetSourceFilter()
  const toast = useToast()
  const [mode, setMode] = useState<Mode>(source.filter_mode)
  const [edited, setPicked] = useState<Set<string> | null>(null)
  const chosen = useMemo(() => new Set((chats ?? []).filter((c) => c.selected).map((c) => c.ref)), [chats])
  const picked = edited ?? chosen

  function toggle(ref: string) {
    setPicked((p) => {
      const next = new Set(p ?? chosen)
      if (next.has(ref)) next.delete(ref)
      else next.add(ref)
      return next
    })
  }

  function submit() {
    save.mutate(
      { id: source.id, body: { mode, chats: mode === 'all' ? [] : [...picked] } },
      {
        onSuccess: () => {
          toast.show('Chats saved')
          onClose()
        },
        onError: () => toast.show('Could not save the chats.', { tone: 'error' }),
      },
    )
  }

  return (
    <Dialog
      open
      size="lg"
      onClose={onClose}
      title={`Choose ${many}`}
      description={`Decide which ${many} Fidus may read.`}
      footer={
        <>
          {mode !== 'all' && (
            <span className="mr-auto text-[13.5px] text-ink-3">
              {picked.size} {picked.size === 1 ? one : many} chosen
            </span>
          )}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={submit} disabled={save.isPending || (mode !== 'all' && picked.size === 0 && mode === 'allow')}>
            Save
          </Button>
        </>
      }
    >
      <div className="flex items-center gap-3">
        <BrandTile brand={source.kind} size={40} />
        <span className="flex flex-col">
          <span className="text-[15px] font-semibold">{source.name}</span>
          <span className="text-[12.5px] text-muted">{waiting ? `Looking for ${many}…` : chats ? `${chats.length} ${many} found` : `Loading ${many}…`}</span>
        </span>
      </div>
      <fieldset className="flex min-w-0 flex-col gap-2.5">
        <legend className="pb-2.5 text-[13px] font-medium text-ink-3">Which {many} does Fidus read?</legend>
        <div className="grid gap-2 sm:grid-cols-3">
          {modes(one).map((m) => (
            <label
              key={m.value}
              className={cn(
                'flex cursor-pointer items-start gap-2.5 rounded-[14px] border px-3.5 py-3 has-focus-visible:outline-2 has-focus-visible:outline-ink',
                mode === m.value ? 'border-[1.5px] border-ink bg-raised' : 'border-line-2 bg-surface',
              )}
            >
              <input
                type="radio"
                name="mode"
                value={m.value}
                checked={mode === m.value}
                data-autofocus={m.value === source.filter_mode || undefined}
                onChange={() => setMode(m.value)}
                className="sr-only"
              />
              <span
                aria-hidden
                className={cn(
                  'mt-0.5 size-[18px] shrink-0 rounded-full',
                  mode === m.value ? 'border-[5px] border-ink bg-canvas' : 'border-[1.5px] border-faint',
                )}
              />
              <span className="flex flex-col gap-0.5">
                <span className="text-sm font-medium">{m.title}</span>
                <span className="text-[12.5px] leading-[17px] text-muted">{m.hint}</span>
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      {/* Hidden rather than removed, so the search and filters are still there after a look at All. */}
      <div hidden={mode === 'all'}>
        <div className="flex flex-col gap-2.5">
          <ChatPicker source={source} listing={listing} picked={picked} onToggle={toggle} />
          <span className="text-[12.5px] leading-[17px] text-muted">
            New {many} {mode === 'allow' ? 'are not read until you add them.' : 'are read unless you block them.'}
          </span>
        </div>
      </div>
    </Dialog>
  )
}
